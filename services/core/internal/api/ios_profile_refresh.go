package api

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
)

type profilePeriodicKey struct{}

// Fleet scanning is bounded; the command ledger is the durable schedule. Failed
// APNs/enqueues consume a slot, preventing an offline retry storm after restart.
func refreshProfileIntegrity(ctx context.Context) error {
	rows, err := dbForContext(ctx).Query(ctx, `SELECT d.id, d.udid FROM devices d JOIN users u ON u.id=d.student_id
 WHERE d.platform='ios' AND d.removed_at IS NULL AND d.management_ready_at IS NOT NULL AND u.is_active
 AND NOT EXISTS(SELECT 1 FROM mdm_commands c WHERE c.device_id=d.id AND c.request_type='ProfileList' AND (c.state IN ('queued','pending','not_now') OR c.created_at>now()-make_interval(secs=>1500+mod(abs(hashtextextended(d.id::text,17)%600),600)::int)))
 ORDER BY (SELECT max(created_at) FROM mdm_commands c WHERE c.device_id=d.id AND c.request_type='ProfileList') NULLS FIRST,d.id LIMIT 100`)
	if err != nil {
		return err
	}
	type device struct {
		id         uuid.UUID
		enrollment string
	}
	var devices []device
	for rows.Next() {
		var d device
		if err = rows.Scan(&d.id, &d.enrollment); err != nil {
			rows.Close()
			return err
		}
		devices = append(devices, d)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, d := range devices {
		if _, err = ensureBootstrapExpectation(ctx, d.id); err != nil {
			return err
		}
		_, err = enqueueCommand(context.WithValue(ctx, profilePeriodicKey{}, true), d.id, d.enrollment, ProfileListCommandPlist(), CommandPurposeProfileList, "")
		if err != nil && !errors.Is(err, errCommandDuplicatePending) {
			return err
		}
	}
	return nil
}
func StartProfileIntegrityRefresh(ctx context.Context) {
	startIOSLockEnforcement(ctx)
	SafeGo(func() {
		timer := time.NewTicker(time.Minute)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
				attempt, cancel := context.WithTimeout(ctx, 50*time.Second)
				_ = reconcileTrackedReadCommands(attempt)
				_ = refreshProfileIntegrity(attempt)
				cancel()
			}
		}
	})
}
