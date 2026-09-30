package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"

	"core/internal/fcm"
)

const vpnRequestTTL = 5 * time.Minute

var vpnRecoveryKind = deviceRequestKind{
	table:       "vpn_recovery_requests",
	action:      "teacher.vpn_restart",
	ttl:         vpnRequestTTL,
	cooldown:    time.Minute,
	unavailable: "recovery unavailable",
	inProgress:  []string{"recovering"},
}

type VPNRecoveryReport struct {
	RequestID    uuid.UUID `json:"request_id"`
	Status       string    `json:"status"`
	TunnelActive bool      `json:"tunnel_active"`
}

func vpnReportStatus(s VPNRecoveryRequest, report VPNRecoveryReport, now time.Time) (string, error) {
	status, err := reportStatus(s, report.RequestID, report.Status, now, "received", "recovering", "succeeded",
		"already_running", "consent_required", "background_start_restricted", "monitoring_not_expected", "failed")
	if err == nil && s.CompletedAt == nil && status != "expired" &&
		oneOf(report.Status, "succeeded", "already_running") && !report.TunnelActive {
		return "", errors.New("fresh active tunnel confirmation required")
	}
	return status, err
}

var sendVPNRecoveryNudge = fcm.SendVPNRecoveryNudge

func authorizedVPNDevice(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, ok := deviceIDParam(w, r)
	if !ok || !requireOwnedDevice(w, r, id, teacherFromCtx(r.Context())) {
		return uuid.Nil, false
	}
	return id, true
}

func HandleTeacherCreateVPNRecovery(w http.ResponseWriter, r *http.Request) {
	deviceID, ok := authorizedVPNDevice(w, r)
	if !ok {
		return
	}
	now := time.Now().UTC()
	var request VPNRecoveryRequest
	var token *string
	var notificationVisible bool
	created := false
	responseCode := http.StatusAccepted
	operationID, err := acceptDeviceOperation(r, deviceID, "vpn_recovery", struct{}{}, &responseCode, func(executor sqlExecutor) error {
		// The device lock serializes first requests too, when there is no request row to lock yet.
		var platform string
		var capability int
		if err := executor.QueryRow(r.Context(), `SELECT platform, push_token,
            COALESCE((protection_health->'vpn_recovery'->>'capability_version')::int, 0),
            COALESCE((protection_health->'vpn_recovery'->>'recovery_notifications_enabled')::bool, false)
            FROM devices WHERE id = $1 AND removed_at IS NULL FOR UPDATE`, deviceID).Scan(&platform, &token, &capability, &notificationVisible); err != nil {
			return err
		}
		if platform != "android" || capability < 2 {
			responseCode = http.StatusConflict
			return errors.New("install a VPN recovery v2 Android build and check in first")
		}
		var err error
		created, err = vpnRecoveryKind.create(r, executor, deviceID, now, &request, &responseCode)
		return err
	}, func() uuid.UUID { return request.ID }, func(executor sqlExecutor, source uuid.UUID) error {
		var err error
		request, err = vpnRecoveryKind.replay(r, executor, deviceID, source)
		return err
	})
	// Delivery is best effort; the stored request is never marked successful by push.
	if err == nil && created && token != nil && *token != "" {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		_ = sendVPNRecoveryNudge(ctx, *token, notificationVisible)
		cancel()
	}
	respondCreate(w, err, responseCode, request, operationID, now)
}

func HandleTeacherGetVPNRecovery(w http.ResponseWriter, r *http.Request) {
	vpnRecoveryKind.handleList(w, r)
}

func pendingVPNRecovery(ctx context.Context, deviceID uuid.UUID, now time.Time) (*VPNRecoveryRequest, error) {
	return vpnRecoveryKind.pending(ctx, deviceID, now)
}

// Uses the same signed HMAC device token validation as check-in.
func HandleVPNRecoveryReport(w http.ResponseWriter, r *http.Request) {
	limitBody(w, r, 2048)
	deviceID, err := verifyDeviceHeader(r)
	if err != nil {
		http.Error(w, "invalid device token", http.StatusUnauthorized)
		return
	}
	var report VPNRecoveryReport
	if err := json.NewDecoder(r.Body).Decode(&report); err != nil {
		http.Error(w, "invalid report", http.StatusBadRequest)
		return
	}
	vpnRecoveryKind.applyReport(w, r, deviceID, report.RequestID, func(s deviceRequest, now time.Time) (string, error) {
		return vpnReportStatus(s, report, now)
	})
}
