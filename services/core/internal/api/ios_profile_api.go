package api

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"

	"core/internal/relayconfig"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func HandleIOSProfileRepairSetting(w http.ResponseWriter, r *http.Request) {
	if !complianceDeveloper(r) {
		http.Error(w, "non-impersonated developer required", http.StatusForbidden)
		return
	}
	var device uuid.UUID
	if chi.URLParam(r, "id") != "" {
		var ok bool
		device, _, _, ok = ownedIOSDevice(w, r, teacherFromCtx(r.Context()))
		if !ok {
			return
		}
	}
	if r.Method == http.MethodGet {
		var value string
		var err error
		if device == uuid.Nil {
			err = dbForContext(r.Context()).QueryRow(r.Context(), `SELECT COALESCE((SELECT value #>> '{}' FROM system_settings WHERE key='ios_profile_repair'),'disabled')`).Scan(&value)
		} else {
			err = dbForContext(r.Context()).QueryRow(r.Context(), `SELECT COALESCE((SELECT runtime_override FROM ios_profile_repair_devices WHERE device_id=$1),'inherit')`, device).Scan(&value)
		}
		if err != nil {
			http.Error(w, "setting unavailable", http.StatusServiceUnavailable)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"value": value})
		return
	}
	var request struct {
		Value string `json:"value"`
	}
	limitBody(w, r, 1024)
	if decodeSingleJSON(r, &request) != nil || (!oneOf(request.Value, "enabled", "disabled") && (device == uuid.Nil || request.Value != "inherit")) {
		http.Error(w, "invalid setting", http.StatusBadRequest)
		return
	}
	err := complianceTransaction(r.Context(), func(ctx context.Context, tx sqlExecutor) error {
		// Global gate first, then device/episode: the same order as delivery.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('ios-profile-repair-runtime',0))`); err != nil {
			return err
		}
		if device == uuid.Nil {
			raw, _ := json.Marshal(request.Value)
			if _, err := tx.Exec(ctx, `INSERT INTO system_settings(key,value) VALUES('ios_profile_repair',$1::json) ON CONFLICT(key) DO UPDATE SET value=EXCLUDED.value`, string(raw)); err != nil {
				return err
			}
		} else {
			if _, err := tx.Exec(ctx, `SELECT id FROM devices WHERE id=$1 FOR UPDATE`, device); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO ios_profile_repair_devices(device_id,runtime_override) VALUES($1,$2) ON CONFLICT(device_id) DO UPDATE SET runtime_override=EXCLUDED.runtime_override`, device, request.Value); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, `INSERT INTO audit_events(actor_id,actor_role,action,target_type,target_id,details,created_at) VALUES($1,'dev','ios_profile_repair_rollout','system_setting',$2,$3,now())`, teacherFromCtx(ctx).ActorID.String(), device.String(), `{"value":"`+request.Value+`"}`)
		return err
	})
	if err != nil {
		http.Error(w, "setting unavailable", http.StatusServiceUnavailable)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"value": request.Value})
}

func HandleIOSProfileIntegrity(w http.ResponseWriter, r *http.Request) {
	id, _, _, ok := ownedIOSDevice(w, r, teacherFromCtx(r.Context()))
	if !ok {
		return
	}
	profiles, err := collectProfileSummaries(r.Context(), id)
	if err != nil {
		http.Error(w, "integrity unavailable", http.StatusServiceUnavailable)
		return
	}
	enabled, err := profileRepairRuntime(r.Context(), dbForContext(r.Context()), id)
	if err != nil {
		http.Error(w, "rollout unavailable", http.StatusServiceUnavailable)
		return
	}
	writeJSON(w, 200, map[string]any{"profiles": profiles, "repair_enabled": enabled})
}
func HandleIOSProfileRepair(w http.ResponseWriter, r *http.Request) {
	id, _, _, ok := ownedIOSDevice(w, r, teacherFromCtx(r.Context()))
	if !ok {
		return
	}
	// There is exactly one repairable trusted entry today. No profile bytes or
	// identifiers are accepted from the caller.

	code := http.StatusOK
	command := uuid.Nil
	replayed := false
	operationID, err := acceptDeviceOperation(r, id, "ios_profile_repair", struct{}{}, &code, func(tx sqlExecutor) error {
		nested := withDBPool(r.Context(), incidentTxDB{tx})
		nested = context.WithValue(nested, operationAcceptanceKey{}, true)
		nested = context.WithValue(nested, profileRepairTeacherKey{}, teacherFromCtx(r.Context()))
		if err := requireProfileRepair(nested, id); err != nil {
			return err
		}
		// A permitted request can still be deferred by Relay's fresher evidence
		// gate. Never present an old failed/verified command as a new acceptance.
		err := tx.QueryRow(nested, `SELECT c.command_uuid FROM ios_profile_integrity p
 JOIN devices d ON d.id=p.device_id AND d.ios_enrollment_generation=p.generation
 JOIN mdm_commands c ON c.command_uuid=p.repair_command_uuid AND c.enrollment_id=d.udid
 WHERE p.device_id=$1 AND p.identifier='com.vidi.ios.relay' AND c.request_type='InstallProfile'
 AND (c.state IN ('queued','pending','not_now') OR (c.state='acknowledged' AND p.observed_at<=c.acknowledged_at))`, id).Scan(&command)
		if isNoRows(err) {
			// Preserve the existing successful no-op response; the receipt can
			// confirm this intent without inventing an accepted command.
			return nil
		}
		return err
	}, func() uuid.UUID { return command }, func(_ sqlExecutor, source uuid.UUID) error { command = source; replayed = true; return nil })
	if err != nil {
		code = http.StatusConflict
		if errors.Is(err, errOperationKeyInvalid) {
			code = http.StatusBadRequest
		}
		http.Error(w, "profile repair is not currently available", code)
		return
	}
	if !replayed {
		_ = reconcileRelayDevice(r.Context(), id)
	}
	profiles, err := collectProfileSummaries(r.Context(), id)
	if err != nil {
		http.Error(w, "integrity unavailable", http.StatusServiceUnavailable)
		return
	}
	enabled, err := profileRepairRuntime(r.Context(), dbForContext(r.Context()), id)
	if err != nil {
		http.Error(w, "rollout unavailable", http.StatusServiceUnavailable)
		return
	}
	writeJSONMeta(w, http.StatusOK, map[string]any{"profiles": profiles, "repair_enabled": enabled}, operationMetadata(operationID))
}

// NanoMDM checks the exact tracked Relay command immediately before handoff.
func HandleIOSProfileRepairDelivery(w http.ResponseWriter, r *http.Request) {
	user, key, ok := r.BasicAuth()
	if !ok || user != "nanomdm" || nanomdmWebhookKey == "" || subtle.ConstantTimeCompare([]byte(key), []byte(nanomdmWebhookKey)) != 1 {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	var request struct {
		Command    uuid.UUID `json:"command_uuid"`
		Enrollment string    `json:"enrollment_id"`
	}
	limitBody(w, r, 2048)
	if decodeSingleJSON(r, &request) != nil || request.Command == uuid.Nil {
		http.Error(w, "invalid command", http.StatusBadRequest)
		return
	}
	status, err := authorizeProfileRepairDelivery(r.Context(), request.Command, request.Enrollment)
	if err != nil {
		http.Error(w, "authorization unavailable", http.StatusServiceUnavailable)
		return
	}
	w.WriteHeader(status)
}

// authorizeProfileRepairDelivery authorizes the exact tracked Relay command
// immediately before NanoMDM handoff. Relay desired-state reconciliation does
// not depend on the Profile Repair rollout: any pending sealed Relay install is
// delivered while its device is active and its desired hash is current. A stale
// hash (runtime/device/OS/identity change) returns 410 and fences the command.
func authorizeProfileRepairDelivery(ctx context.Context, command uuid.UUID, enrollment string) (int, error) {
	status := http.StatusGone
	err := withDBTransaction(ctx, func(tx sqlExecutor) error {
		var id uuid.UUID
		err := tx.QueryRow(ctx, `SELECT c.device_id FROM mdm_commands c JOIN devices d ON d.id=c.device_id AND d.ios_enrollment_generation=c.profile_generation JOIN users u ON u.id=d.student_id
   WHERE c.command_uuid=$1 AND c.enrollment_id=$2 AND d.udid=$2 AND c.profile_identifier='com.vidi.ios.relay' AND c.request_type='InstallProfile' AND c.state IN ('queued','pending','not_now') AND d.removed_at IS NULL AND d.management_ready_at IS NOT NULL AND u.is_active`, command, enrollment).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		s, err := loadRelayStatus(ctx, tx, id)
		if err != nil {
			return err
		}
		var hash string
		if err = tx.QueryRow(ctx, `SELECT relay_desired_hash FROM mdm_commands WHERE command_uuid=$1`, command).Scan(&hash); err != nil {
			return err
		}
		if relayInfrastructureReady() && hash == s.Revision && (s.Desired.Mode == relayconfig.Strict || s.Desired.Mode == relayconfig.Weaker) {
			status = http.StatusNoContent
		}
		return nil
	})
	return status, err
}
