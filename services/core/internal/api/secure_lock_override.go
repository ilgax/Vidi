package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
)

// A cached authorization snapshot. Omission on service failure preserves the
// last offline verifier; an explicit null verifier authoritatively revokes it.
func localLockAuthorization(ctx context.Context, deviceID uuid.UUID, generation uuid.UUID) (map[string]any, error) {
	// Optional verifier synchronization must not hold up teacher lock delivery
	// for the longer timeout used by interactive developer authentication.
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	raw, err := devPasskeyCall(ctx, "local-verifier", struct{}{})
	if err != nil {
		return nil, err
	}
	var snapshot map[string]any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&snapshot); err != nil {
		return nil, err
	}
	if snapshot == nil || snapshot["version"] == nil {
		return nil, errors.New("invalid local verifier snapshot")
	}
	snapshot["device_id"] = deviceID.String()
	snapshot["enrollment_generation"] = generation.String()
	return snapshot, nil
}

type LocalLockOverrideEvent struct {
	ClientEventID        uuid.UUID `json:"client_event_id"`
	EnrollmentGeneration uuid.UUID `json:"enrollment_generation"`
	LockRevision         int64     `json:"lock_revision"`
	CredentialReference  uuid.UUID `json:"credential_reference"`
	AuthorizationVersion int64     `json:"authorization_version"`
	OccurredAt           time.Time `json:"occurred_at"`
}

// Offline successes are device-reported audit facts, never a teacher unlock or
// proof for a developer session. Duplicate uploads are idempotent. Old
// enrollment events cannot be uploaded using a reactivated device's identity.
func persistLocalLockOverrides(ctx context.Context, deviceID uuid.UUID, events []LocalLockOverrideEvent) []uuid.UUID {
	committed := []uuid.UUID{}
	if len(events) > 10 {
		return committed
	}
	for _, event := range events {
		if event.ClientEventID == uuid.Nil || event.EnrollmentGeneration == uuid.Nil ||
			event.CredentialReference == uuid.Nil || event.LockRevision < 0 ||
			event.AuthorizationVersion < 0 || event.OccurredAt.IsZero() {
			continue
		}
		var id uuid.UUID
		err := dbForContext(ctx).QueryRow(ctx, `INSERT INTO secure_lock_override_events
            (device_id,enrollment_generation,client_event_id,lock_revision,credential_reference,authorization_version,occurred_at)
            SELECT id,$2,$3,$4,$5,$6,$7 FROM devices
            WHERE id=$1 AND removed_at IS NULL AND media_enrollment_generation=$2
            ON CONFLICT(device_id,enrollment_generation,client_event_id)
            DO UPDATE SET client_event_id=EXCLUDED.client_event_id RETURNING client_event_id`,
			deviceID, event.EnrollmentGeneration, event.ClientEventID, event.LockRevision,
			event.CredentialReference, event.AuthorizationVersion, event.OccurredAt.UTC()).Scan(&id)
		if err == nil {
			committed = append(committed, id)
		}
	}
	return committed
}
