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

const dnsRetryTTL = 5 * time.Minute

var dnsRetryKind = deviceRequestKind{
	table:       "dns_retry_requests",
	action:      "teacher.dns_retry",
	ttl:         dnsRetryTTL,
	cooldown:    time.Minute,
	unavailable: "DNS retry unavailable",
	inProgress:  []string{"checking"},
}

type DNSRetryReport struct {
	RequestID uuid.UUID `json:"request_id"`
	Status    string    `json:"status"`
}

func dnsRetryReportStatus(s DNSRetryRequest, report DNSRetryReport, now time.Time) (string, error) {
	return reportStatus(s, report.RequestID, report.Status, now, "received", "checking", "recovered", "still_degraded", "check_failed")
}

var sendDNSRetryNudge = fcm.SendDNSRetryNudge

// HandleTeacherCreateDNSRetry is the durable teacher-side "Retry DNS check"
// request. It only exists while the device reports degraded DNS protection on
// a validated non-VPN Internet connection (server-derived dns_status).
func HandleTeacherCreateDNSRetry(w http.ResponseWriter, r *http.Request) {
	deviceID, ok := authorizedVPNDevice(w, r)
	if !ok {
		return
	}
	now := time.Now().UTC()
	var request DNSRetryRequest
	var token *string
	created := false
	responseCode := http.StatusAccepted
	operationID, err := acceptDeviceOperation(r, deviceID, "dns_retry", struct{}{}, &responseCode, func(executor sqlExecutor) error {
		var platform string
		var protectionJSON []byte
		var lastDNS *time.Time
		var resumedAt *time.Time
		if err := executor.QueryRow(r.Context(), `SELECT platform, push_token, protection_health,
            last_dns_at, dns_monitoring_resumed_at
            FROM devices WHERE id = $1 AND removed_at IS NULL FOR UPDATE`,
			deviceID,
		).Scan(&platform, &token, &protectionJSON, &lastDNS, &resumedAt); err != nil {
			return err
		}
		if platform != "android" {
			responseCode = http.StatusConflict
			return errors.New("android device required")
		}
		var protection *ProtectionHealth
		if len(protectionJSON) > 0 {
			var decoded ProtectionHealth
			if err := json.Unmarshal(protectionJSON, &decoded); err == nil {
				protection = &decoded
			}
		}
		if dnsStatus(now, lastDNS, protection, resumedAt) != dnsStatusDegraded {
			responseCode = http.StatusConflict
			return errors.New("DNS protection is not degraded")
		}
		var err error
		created, err = dnsRetryKind.create(r, executor, deviceID, now, &request, &responseCode)
		return err
	}, func() uuid.UUID { return request.ID }, func(executor sqlExecutor, source uuid.UUID) error {
		var err error
		request, err = dnsRetryKind.replay(r, executor, deviceID, source)
		return err
	})
	// Delivery is best effort; the stored request is never marked successful by push.
	if err == nil && created && token != nil && *token != "" {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		_ = sendDNSRetryNudge(ctx, *token)
		cancel()
	}
	respondCreate(w, err, responseCode, request, operationID, now)
}

func HandleTeacherGetDNSRetry(w http.ResponseWriter, r *http.Request) {
	dnsRetryKind.handleList(w, r)
}

func pendingDNSRetry(ctx context.Context, deviceID uuid.UUID, now time.Time) (*DNSRetryRequest, error) {
	return dnsRetryKind.pending(ctx, deviceID, now)
}

// Uses the same signed HMAC device token validation as check-in.
func HandleDNSRetryReport(w http.ResponseWriter, r *http.Request) {
	limitBody(w, r, 2048)
	deviceID, err := verifyDeviceHeader(r)
	if err != nil {
		http.Error(w, "invalid device token", http.StatusUnauthorized)
		return
	}
	var report DNSRetryReport
	if err := json.NewDecoder(r.Body).Decode(&report); err != nil {
		http.Error(w, "invalid report", http.StatusBadRequest)
		return
	}
	dnsRetryKind.applyReport(w, r, deviceID, report.RequestID, func(s deviceRequest, now time.Time) (string, error) {
		return dnsRetryReportStatus(s, report, now)
	})
}
