package api

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func HandleRetryIOSAppRemoval(w http.ResponseWriter, r *http.Request) {
	device, _, _, ok := ownedIOSDevice(w, r, teacherFromCtx(r.Context()))
	if !ok {
		return
	}
	id, err := uuid.Parse(chi.URLParam(r, "episode"))
	if err != nil {
		http.Error(w, "invalid episode", http.StatusBadRequest)
		return
	}
	accepted := false
	err = complianceTransaction(r.Context(), func(ctx context.Context, tx sqlExecutor) error {
		rem, current, err := lockRemediation(ctx, tx, id)
		if err != nil {
			return err
		}
		if rem.Device != device {
			return pgx.ErrNoRows
		}
		// Revalidate ownership while holding the device lock as ownership may change
		// between the initial API check and the transaction.
		owned, err := deviceOwned(ctx, dbForContext(ctx), device, teacherFromCtx(ctx))
		if err != nil || !owned {
			return pgx.ErrNoRows
		}
		allowed, err := remediationAllowed(ctx, tx, rem, current)
		if err != nil || !allowed {
			return err
		}
		if !rem.Exhausted || !oneOf(rem.State, "exhausted", "failed") || rem.Command != nil {
			return nil
		}
		_, err = tx.Exec(ctx, `UPDATE ios_app_remediations SET state='confirming',manual_attempt=true,confirmation_at=NULL,next_retry_at=NULL,reconcile_at=now(),updated_at=now() WHERE id=$1`, id)
		accepted = err == nil
		if err != nil {
			return err
		}
		return refreshRemediationIncident(ctx, rem)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		http.Error(w, "episode not found", http.StatusNotFound)
		return
	}
	if err != nil {
		http.Error(w, "retry unavailable", http.StatusServiceUnavailable)
		return
	}
	if !accepted {
		http.Error(w, "remediation is not available for retry", http.StatusConflict)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "confirming"})
}

// Both settings endpoints require the real developer actor, never an
// impersonated teacher. Teachers only receive effective read-only status.
func HandleIOSAppRemediationSetting(w http.ResponseWriter, r *http.Request) {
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
			err = dbForContext(r.Context()).QueryRow(r.Context(), `SELECT COALESCE((SELECT value #>> '{}' FROM system_settings WHERE key='ios_app_remediation'),'disabled')`).Scan(&value)
		} else {
			err = dbForContext(r.Context()).QueryRow(r.Context(), `SELECT COALESCE((SELECT runtime_override FROM ios_app_remediation_devices WHERE device_id=$1),'inherit')`, device).Scan(&value)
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
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('ios-app-remediation-runtime',0))`); err != nil {
			return err
		}
		if device == uuid.Nil {
			raw, _ := json.Marshal(request.Value)
			if _, err := tx.Exec(ctx, `INSERT INTO system_settings(key,value) VALUES('ios_app_remediation',$1::json) ON CONFLICT(key) DO UPDATE SET value=EXCLUDED.value`, string(raw)); err != nil {
				return err
			}
		} else {
			if _, err := tx.Exec(ctx, `SELECT id FROM devices WHERE id=$1 FOR UPDATE`, device); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO ios_app_remediation_devices(device_id,runtime_override) VALUES($1,$2) ON CONFLICT(device_id) DO UPDATE SET runtime_override=EXCLUDED.runtime_override`, device, request.Value); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, `INSERT INTO audit_events(actor_id,actor_role,action,target_type,target_id,details,created_at) VALUES($1,'dev','ios_app_remediation_rollout','system_setting',$2,$3,now())`, teacherFromCtx(ctx).ActorID.String(), device.String(), `{"value":"`+request.Value+`"}`)
		return err
	})
	if err != nil {
		http.Error(w, "setting unavailable", http.StatusServiceUnavailable)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"value": request.Value})
}

// Called only by the pinned NanoMDM adapter, immediately before device delivery.
// A 410 retires this UUID remotely; 503 leaves it pending. No payload is returned.
func HandleIOSAppRemediationDelivery(w http.ResponseWriter, r *http.Request) {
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
	if decodeSingleJSON(r, &request) != nil || request.Command == uuid.Nil || request.Enrollment == "" {
		http.Error(w, "invalid command", http.StatusBadRequest)
		return
	}
	status, err := authorizeRemediationDelivery(r.Context(), request.Command, request.Enrollment)
	if err != nil {
		http.Error(w, "authorization unavailable", http.StatusServiceUnavailable)
		return
	}
	w.WriteHeader(status)
}

func authorizeRemediationDelivery(ctx context.Context, command uuid.UUID, enrollment string) (int, error) {
	status := http.StatusGone
	err := complianceTransaction(ctx, func(ctx context.Context, tx sqlExecutor) error {
		var id uuid.UUID
		err := tx.QueryRow(ctx, `SELECT c.episode_id FROM ios_app_remediation_commands c JOIN mdm_commands m ON m.command_uuid=c.command_uuid WHERE c.command_uuid=$1 AND m.enrollment_id=$2 AND m.purpose=$3`, command, enrollment, remediationPurpose).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		rem, current, err := lockRemediation(ctx, tx, id)
		if err != nil {
			return err
		}
		allowed, err := remediationAllowed(ctx, tx, rem, current)
		if err != nil {
			return err
		}
		if !allowed {
			var completed *time.Time
			if err := tx.QueryRow(ctx, `SELECT completed_at FROM ios_app_remediations WHERE id=$1`, rem.ID).Scan(&completed); err != nil {
				return err
			}
			if current && completed == nil {
				status = http.StatusServiceUnavailable
			}
			return nil
		}
		if rem.Command == nil || *rem.Command != command {
			return nil
		}
		var kind string
		var delivered, processed, retired *time.Time
		if err = tx.QueryRow(ctx, `SELECT kind,delivered_at,processed_at,retired_at FROM ios_app_remediation_commands WHERE command_uuid=$1 FOR UPDATE`, command).Scan(&kind, &delivered, &processed, &retired); err != nil {
			return err
		}
		if processed != nil || retired != nil {
			return nil
		}
		if kind == "takeover" || kind == "remove" {
			if kind == "takeover" && rem.State != "management_requested" {
				return nil
			}
			if !remediationFresh(rem.ConfirmationAt, time.Now().UTC()) {
				next := "confirming"
				if delivered != nil {
					next = "awaiting_user"
				}
				if kind == "remove" {
					next = "managed"
					if delivered != nil {
						next = "verifying_removal"
					}
				}
				return retireRemediationCommand(ctx, tx, rem, command, next)
			}
		}
		// A newer filtered compliance observation can invalidate the exact confirmation.
		var disappeared bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM ios_compliance_apps WHERE device_id=$1 AND generation=$2 AND bundle_id=$3 AND observation='absent' AND observed_at>=$4)`, rem.Device, rem.Generation, rem.Bundle, rem.ConfirmationAt).Scan(&disappeared); err != nil {
			return err
		}
		if disappeared && oneOf(kind, "takeover", "remove") {
			if delivered != nil || kind == "remove" {
				// A prior handoff may already have reached Apple. Preserve the
				// episode without creating a new automatic attempt allowance.
				if _, err := tx.Exec(ctx, `UPDATE ios_app_remediations SET reason='app_disappeared_after_handoff' WHERE id=$1`, rem.ID); err != nil {
					return err
				}
				return retireRemediationCommand(ctx, tx, rem, command, "failed")
			}
			return cancelRemediation(ctx, tx, rem, "app_disappeared")
		}
		if kind == "remove" && (rem.State != "removal_requested" || rem.LastManagedState != "Managed") {
			return nil
		}
		if _, err = tx.Exec(ctx, `UPDATE ios_app_remediation_commands SET delivered_at=COALESCE(delivered_at,clock_timestamp()) WHERE command_uuid=$1`, command); err != nil {
			return err
		}
		status = http.StatusNoContent
		return nil
	})
	return status, err
}
