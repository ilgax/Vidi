package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"core/internal/db"
	"core/internal/intel"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type CheckinRequest struct {
	OsVersion              string                   `json:"os_version"`
	Model                  string                   `json:"model"`
	Name                   string                   `json:"name"`
	PushToken              string                   `json:"push_token"`
	ProtectionHealth       *ProtectionHealth        `json:"protection_health"`
	AndroidUserState       *string                  `json:"android_user_state"`
	UserSwitchEvents       []UserSwitchEvent        `json:"user_switch_events"`
	UserSwitchDroppedCount *int64                   `json:"user_switch_dropped_count"`
	AppBlockAttempts       []AppBlockAttempt        `json:"app_block_attempts"`
	LocalLockOverrides     []LocalLockOverrideEvent `json:"local_lock_overrides"`
}

type DesiredLockState struct {
	Revision    int64      `json:"revision"`
	LockedUntil *time.Time `json:"locked_until"`
	Message     *string    `json:"message"`
	ImageURL    *string    `json:"image_url"`
}

func normalizeDesiredLock(
	now time.Time,
	lockedUntil *time.Time,
	message *string,
	imageURL *string,
	revision int64,
) DesiredLockState {
	lock := DesiredLockState{Revision: revision}
	if lockedUntil != nil && lockedUntil.After(now) {
		utcLockedUntil := lockedUntil.UTC()
		lock.LockedUntil = &utcLockedUntil
		lock.Message = message
		lock.ImageURL = imageURL
	}
	return lock
}

func HandleCheckin(w http.ResponseWriter, r *http.Request) {
	// Check-in carries bounded user-switch and app-block queues. Keep the
	// request bounded, but large enough for both queues to batch together.
	limitBody(w, r, 64*1024)

	deviceID, ok := deviceIDFromCheckin(w, r)
	if !ok {
		return
	}

	req, err := decodeCheckinRequest(r)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			http.Error(w, "checkin body too large", http.StatusRequestEntityTooLarge)
		} else {
			http.Error(w, "invalid checkin body", http.StatusBadRequest)
		}
		return
	}
	if err := req.ProtectionHealth.normalize(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	// 1. Resolve device. Explicitly removed devices are treated exactly like
	// unknown devices: the Android heartbeat client maps 404 to server-side
	// removal and clears/resets its enrollment state. This matches DNS
	// authorization (which already rejects removed devices).
	//
	// Distinguish the two failure modes carefully: pgx.ErrNoRows (device
	// missing or removed) is authoritative NOT-FOUND; a real database error
	// is a backend outage and must be reported as 503 so the Android client
	// retries without destroying its local enrollment.
	var studentID uuid.UUID
	err = db.Pool.QueryRow(r.Context(),
		"SELECT student_id FROM devices WHERE id = $1 AND removed_at IS NULL", deviceID,
	).Scan(&studentID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			http.Error(w, "device not found", http.StatusNotFound)
			return
		}
		slog.Error("checkin: device lookup failed", "device_id", deviceID, "err", err)
		http.Error(w, "device lookup unavailable", http.StatusServiceUnavailable)
		return
	}

	now := time.Now()
	clientIP := requestClientIP(r)

	// 2. Update device metadata (including push_token if provided). This is a
	// management/control contact: it refreshes last_management_checkin and
	// recovers an offline device immediately. DNS traffic never writes this
	// timestamp, so a working DNS tunnel cannot fake a heartbeat.
	//
	// The predicate removed_at IS NULL closes the race where the device is
	// removed between step 1 and here: if the update affects zero rows the
	// device became removed (or disappeared), so the request fails closed with
	// the same 404 removal response and none of the side effects below run.
	//
	// All optional side effects (app-block attempts, protection health,
	// user-switch events, offline-alert recovery, IP intelligence)
	// are intentionally ordered AFTER this authoritative "device is still
	// enrolled" guard.
	updateTag, err := db.Pool.Exec(r.Context(),
		"UPDATE devices SET last_management_checkin = $1, last_ip = $2, os_version = COALESCE(NULLIF($3, ''), os_version), model = COALESCE(NULLIF($4, ''), model), name = COALESCE(NULLIF($5, ''), name), push_token = COALESCE(NULLIF($6, ''), push_token) WHERE id = $7 AND removed_at IS NULL",
		now, clientIP, req.OsVersion, req.Model, req.Name, req.PushToken, deviceID,
	)
	if err != nil {
		slog.Error("checkin: device update failed", "device_id", deviceID, "err", err)
		http.Error(w, "device update unavailable", http.StatusServiceUnavailable)
		return
	}
	if updateTag.RowsAffected() != 1 {
		slog.Info("checkin: device disappeared or was removed before heartbeat update", "device_id", deviceID)
		http.Error(w, "device not found", http.StatusNotFound)
		return
	}

	// 3. Optional side effects, only after the removal guard passed.
	localOverrideAck := persistLocalLockOverrides(r.Context(), deviceID, req.LocalLockOverrides)
	var appBlockAck *AppBlockAttemptAck
	if len(req.AppBlockAttempts) > 0 {
		ack, persistErr := persistAppBlockAttempts(r.Context(), deviceID, req.AppBlockAttempts, now.UTC())
		appBlockAck = &ack
		if persistErr != nil {
			slog.Warn("checkin: app block attempt persistence deferred; valid events remain queued", "device_id", deviceID, "err", persistErr)
		}
	}

	ResolveOfflineAlert(r.Context(), deviceID, studentID)
	if req.ProtectionHealth != nil {
		err := persistProtectionHealth(
			r.Context(), deviceID, *req.ProtectionHealth, now,
		)
		if err != nil {
			slog.Error("checkin: protection health update failed", "device_id", deviceID, "err", err)
			http.Error(w, "protection health update unavailable", http.StatusServiceUnavailable)
			return
		}
		if incidentsActive.Load() {
			observeProtectionIncidents(r.Context(), deviceID, studentID, *req.ProtectionHealth)
		}
		broadcastDeviceHealth(r.Context(), studentID, deviceID, *req.ProtectionHealth, now)
		if req.ProtectionHealth.VPNRecovery != nil {
			clearReachedUpdateRestriction(r.Context(), deviceID.String())
		}
	}

	var userSwitchResult *userSwitchPersistenceResult
	if hasUserSwitchPayload(req) {
		result, err := persistUserSwitchData(r.Context(), deviceID, studentID, req, now)
		if err != nil {
			if isUserSwitchValidationError(err) {
				http.Error(w, err.Error(), http.StatusBadRequest)
			} else {
				slog.Error("checkin: user-switch persistence failed", "device_id", deviceID, "err", err)
				http.Error(w, "user-switch persistence unavailable", http.StatusServiceUnavailable)
			}
			return
		}
		userSwitchResult = &result
	}

	// 3. IP telemetry enrichment (Async)
	pool := dbForContext(r.Context())
	SafeGo(func() {
		bgCtx := withDBPool(context.Background(), pool)
		if clientIP != "" && !intel.IsPrivate(clientIP) {
			info, err := intel.Lookup(bgCtx, clientIP)
			if err != nil {
				slog.Error("checkin: IP lookup failed", "ip", clientIP, "err", err)
			}
			if info != nil {
				if _, err := dbForContext(bgCtx).Exec(bgCtx,
					"UPDATE devices SET last_asn = $1, last_ip_type = $2 WHERE id = $3",
					info.ASN, info.IPType, deviceID,
				); err != nil {
					slog.Error("checkin: ASN update failed", "device_id", deviceID, "err", err)
				}
			}
		}
	})

	// 4. Return independently derived device state. Keep the response's
	// historical `status` key as an enrollment-only compatibility alias for
	// older Android clients; it must never expose DNS silence or VPN risk.
	var (
		removedAt        *time.Time
		lastManagement   *time.Time
		lastDNS          *time.Time
		protectionJSON   []byte
		dnsResumedAt     *time.Time
		enrolledAt       time.Time
		vpnSuspected     bool
		lockedUntil      *time.Time
		lockMessage      *string
		lockImageURL     *string
		lockRevision     int64
		devPortalBlocked bool
		mediaGeneration  uuid.UUID
	)
	if err := db.Pool.QueryRow(r.Context(),
		`SELECT removed_at, last_management_checkin, last_dns_at, protection_health,
		        dns_monitoring_resumed_at, enrolled_at,
		        EXISTS (SELECT 1 FROM alerts WHERE alerts.device_id = devices.id
		                AND alerts.type = 'vpn_suspected' AND alerts.resolved_at IS NULL),
		        CASE WHEN platform = 'android' AND locked_until IS NOT NULL
                     THEN '9999-12-31 23:59:59+00'::timestamptz ELSE locked_until END,
                lock_message, lock_image_url, lock_revision, dev_portal_blocked,
                media_enrollment_generation
		 FROM devices WHERE id = $1`,
		deviceID,
	).Scan(
		&removedAt, &lastManagement, &lastDNS, &protectionJSON, &dnsResumedAt,
		&enrolledAt, &vpnSuspected, &lockedUntil, &lockMessage, &lockImageURL,
		&lockRevision, &devPortalBlocked, &mediaGeneration,
	); err != nil {
		// Never answer with zero-value state: the client would persist it (for
		// example dev_portal_blocked=false). A 503 keeps its enrollment and retries.
		slog.Error("checkin: failed to read derived device state", "device_id", deviceID, "err", err)
		http.Error(w, "device state unavailable", http.StatusServiceUnavailable)
		return
	}
	var protection *ProtectionHealth
	if len(protectionJSON) > 0 {
		var decoded ProtectionHealth
		if err := json.Unmarshal(protectionJSON, &decoded); err == nil {
			protection = &decoded
		}
	}
	enrollmentStatus := "enrolled"
	if removedAt != nil {
		enrollmentStatus = "removed"
	}
	derivedManagement := managementStatus(now, lastManagement, enrolledAt)
	derivedDNS := dnsStatus(now, lastDNS, protection, dnsResumedAt)
	branding, brandingErr := teacherBrandingForDevice(r.Context(), deviceID)
	if brandingErr != nil {
		// Branding is cosmetic; the heartbeat continues with the app's defaults.
		slog.Warn("checkin: teacher branding unavailable", "device_id", deviceID, "err", brandingErr)
	}
	lock := normalizeDesiredLock(now, lockedUntil, lockMessage, withDefaultLockImage(lockImageURL, branding), lockRevision)
	pendingScreenTime, pendingErr := PendingScreenTimeRequest(r.Context(), deviceID, now)
	if pendingErr != nil {
		// A heartbeat remains usable for old clients if the optional screen-time
		// tables are temporarily unavailable.
		slog.Warn("checkin: pending screen-time lookup failed", "device_id", deviceID, "err", pendingErr)
	}

	w.Header().Set("Content-Type", "application/json")
	if incidentsActive.Load() {
		vpnSuspected = false
	}
	data := map[string]interface{}{
		"status":             enrollmentStatus,
		"enrollment_status":  enrollmentStatus,
		"management_status":  derivedManagement,
		"dns_status":         derivedDNS,
		"vpn_suspected":      vpnSuspected,
		"lock":               lock,
		"dev_portal_blocked": devPortalBlocked,
		"server_time":        now.UTC().Format(time.RFC3339Nano),
	}
	if brandingErr == nil {
		// Omitted on a failed read so clients keep the branding they last applied.
		data["branding"] = branding
	}
	if len(req.LocalLockOverrides) > 0 {
		data["local_lock_override_ack"] = localOverrideAck
	}
	if mediaGeneration != uuid.Nil {
		if authorization, err := localLockAuthorization(r.Context(), deviceID, mediaGeneration); err == nil {
			data["local_lock_authorization"] = authorization
		} else {
			slog.Warn("checkin: local lock authorization unavailable", "device_id", deviceID)
		}
		// Lets already-enrolled clients learn the server enrollment generation
		// after an upgrade without re-enrolling. Older clients ignore it.
		data["media_enrollment_generation"] = mediaGeneration.String()
	}
	if pendingScreenTime != nil {
		data["screen_time_request"] = pendingScreenTime
	}
	if req.ProtectionHealth != nil && req.ProtectionHealth.VPNRecovery != nil {
		if pending, err := pendingVPNRecovery(r.Context(), deviceID, now); err == nil && pending != nil {
			data["vpn_recovery_request"] = pending
		} else if err != nil {
			slog.Warn("checkin: VPN recovery request unavailable", "device_id", deviceID, "err", err)
		}
	}
	if req.ProtectionHealth != nil {
		// The durable teacher DNS retry travels on the authenticated check-in;
		// old clients ignore the unknown field and simply let it expire.
		if pending, err := pendingDNSRetry(r.Context(), deviceID, now); err == nil && pending != nil {
			data["dns_retry_request"] = pending
		} else if err != nil {
			slog.Warn("checkin: DNS retry request unavailable", "device_id", deviceID, "err", err)
		}
	}
	if policy, policyErr := appBlockPolicyForDevice(r.Context(), deviceID); policyErr == nil {
		data["app_block_policy"] = policy
	} else {
		// The field is optional so an older database rollout never prevents a
		// normal heartbeat or DNS monitoring from continuing.
		slog.Warn("checkin: app block policy unavailable", "device_id", deviceID, "err", policyErr)
	}
	if decisions, err := deviceAccessDecisions(r.Context(), deviceID); err == nil {
		data["app_access_decisions"] = decisions
	}
	response := map[string]interface{}{"data": data}
	if userSwitchResult != nil {
		// The persistence path has already committed before this response is
		// written; the acknowledgement therefore never represents an uncommitted
		// event.
		data["user_switch_ack"] = userSwitchResult.Ack
	}
	if appBlockAck != nil {
		data["app_block_attempt_ack"] = appBlockAck
	}
	_ = json.NewEncoder(w).Encode(response)
}
