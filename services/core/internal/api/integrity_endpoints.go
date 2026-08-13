package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"sync"
	"time"

	"core/internal/integrity"

	"github.com/google/uuid"
)

// ── Global decoder ────────────────────────────────────────────────────────────

// integrityDecoder is the server-side Play Integrity decoder. It is nil when
// the deployment has not configured credentials, in which case both integrity
// endpoints degrade to unavailable states instead of crashing the process.
var (
	integrityDecoderMu sync.RWMutex
	integrityDecoder   integrity.Decoder
)

func ensureIntegrityDecoder() integrity.Decoder {
	integrityDecoderMu.RLock()
	d := integrityDecoder
	integrityDecoderMu.RUnlock()
	if d != nil {
		return d
	}
	integrityDecoderMu.Lock()
	defer integrityDecoderMu.Unlock()
	if integrityDecoder == nil {
		integrityDecoder = integrity.DefaultDecoderConfig()
	}
	return integrityDecoder
}

// InitializeIntegrityDecoder validates the configured credential source and
// installs one decoder for the process. Required deployments fail closed before
// HTTP startup; optional deployments retain unavailable telemetry behavior.
func InitializeIntegrityDecoder(required bool) error {
	decoder, err := integrity.LoadDecoderConfig()
	if err != nil {
		integrityDecoderMu.Lock()
		integrityDecoder = nil
		integrityDecoderMu.Unlock()
		if required {
			return fmt.Errorf("play Integrity is required but unavailable: %w", err)
		}
		if !errors.Is(err, integrity.ErrNotConfigured) {
			slog.Warn("integrity: optional configuration is invalid; continuing as unavailable", "err", err)
		}
		return nil
	}

	integrityDecoderMu.Lock()
	integrityDecoder = decoder
	integrityDecoderMu.Unlock()
	return nil
}

// ── Endpoints ─────────────────────────────────────────────────────────────────

// integrityChallengeResponse is the wire shape returned to Android.
type integrityChallengeResponse struct {
	Challenge        string `json:"challenge"`
	ExpiresInSeconds int    `json:"expires_in_seconds"`
	// DeviceID is the canonical UUID extracted from the authenticated signed
	// X-Device-ID credential. Android uses it only to bind the request hash;
	// it must never be supplied by the client.
	DeviceID string `json:"device_id"`
}

// HandleIntegrityChallenge issues a fresh one-time challenge for the
// authenticated device.
//
//	POST /api/mdm/integrity/challenge
//	Header: X-Device-ID: v1.<uuid>.<hmac>
//
// No device ID from the JSON body is ever trusted for ownership: the binding
// comes from the authenticated X-Device-ID header only.
func HandleIntegrityChallenge(w http.ResponseWriter, r *http.Request) {
	deviceID, status, message := authenticatedDeviceToken(r)
	if status != 0 {
		http.Error(w, message, status)
		return
	}

	challenge, err := integrity.IssueChallenge(deviceID)
	if err != nil {
		slog.Error("integrity: challenge issuance failed", "device_id", deviceID, "err", err)
		http.Error(w, "failed to issue integrity challenge", http.StatusInternalServerError)
		return
	}

	writeJSON(w, http.StatusOK, integrityChallengeResponse{
		Challenge:        challenge,
		ExpiresInSeconds: int(integrity.DefaultChallengeTTL().Seconds()),
		DeviceID:         deviceID.String(),
	})
}

// integrityVerifyRequest is the minimal body Android sends to the verify
// endpoint. It carries ONLY the opaque token and the challenge; no verdict
// fields from the client are accepted or trusted.
type integrityVerifyRequest struct {
	Challenge      string `json:"challenge"`
	IntegrityToken string `json:"integrity_token"`
}

// integrityVerifyResponse is the minimal confirmation returned to the device.
type integrityVerifyResponse struct {
	State string `json:"state"`
}

// HandleIntegrityVerify validates the challenge, decodes the opaque token via
// Google, independently recomputes the request hash, derives the server-side
// verdict, consumes the challenge exactly once, and persists the result.
//
//	POST /api/mdm/integrity/verify
//	Header: X-Device-ID: v1.<uuid>.<hmac>
//	Body:   {"challenge": "...", "integrity_token": "..."}
func HandleIntegrityVerify(w http.ResponseWriter, r *http.Request) {
	limitBody(w, r, 16*1024)

	deviceID, status, message := authenticatedDeviceToken(r)
	if status != 0 {
		http.Error(w, message, status)
		return
	}

	var body integrityVerifyRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	if body.Challenge == "" || body.IntegrityToken == "" {
		http.Error(w, "challenge and integrity_token are required", http.StatusBadRequest)
		return
	}

	decoder := ensureIntegrityDecoder()
	if decoder == nil {
		// Not configured: the device may still operate normally; record the
		// state so dashboards show why integrity is unavailable.
		result := integrity.VerifyResult{
			State:         integrity.StateUnavailable,
			AttemptedAt:   time.Now().UTC(),
			ErrorCategory: integrity.ErrCatGoogleUnavailable,
			ErrorMessage:  "play integrity is not configured on the server",
		}
		if persistErr := integrity.PersistResult(r.Context(), deviceID, result); persistErr != nil {
			slog.Error("integrity: persist unavailable result failed", "device_id", deviceID, "err", persistErr)
		}
		writeJSON(w, http.StatusServiceUnavailable, integrityVerifyResponse{State: result.State})
		slog.Warn("integrity: verification requested but server is not configured", "device_id", deviceID)
		return
	}

	result, err := integrity.VerifyDevice(
		r.Context(), decoder, deviceID, body.Challenge, body.IntegrityToken, time.Now().UTC(),
	)
	// Persist regardless of the error so the dashboard always reflects the
	// latest attempt. A Google/network failure becomes state=unavailable; a
	// verdict-level failure becomes state=untrusted.
	persistErr := integrity.PersistResult(r.Context(), deviceID, result)
	if persistErr != nil {
		slog.Error("integrity: persist failed", "device_id", deviceID, "err", persistErr)
		http.Error(w, "integrity verification persistence unavailable", http.StatusServiceUnavailable)
		return
	}

	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, integrityVerifyResponse{State: result.State})
	case errors.Is(err, integrity.ErrChallenge):
		// Replay/expired/foreign challenge: 409 conflicts with the prior use.
		http.Error(w, "invalid or expired integrity challenge", http.StatusConflict)
	case errors.Is(err, integrity.ErrNotConfigured):
		writeJSON(w, http.StatusServiceUnavailable, integrityVerifyResponse{State: result.State})
	default:
		// Verdict-level failures (untrusted app/device, stale token, package
		// mismatch) all return 200 with the derived state: the observation is
		// valid and the device must learn the outcome, not retry with a new
		// token immediately.
		writeJSON(w, http.StatusOK, integrityVerifyResponse{State: result.State})
	}
}

// authenticatedDeviceToken parses the HMAC-signed X-Device-ID header and
// returns the canonical device UUID. It mirrors authenticatedDevPortalDevice
// without the dev-portal gating so the integrity endpoints share the exact
// existing device-authentication path.
func authenticatedDeviceToken(r *http.Request) (uuid.UUID, int, string) {
	rawHeader := r.Header.Get("X-Device-ID")
	if rawHeader == "" {
		return uuid.Nil, http.StatusBadRequest, "missing X-Device-ID"
	}
	deviceIDStr, err := checkDeviceToken(rawHeader, os.Getenv("SECRET_KEY"), os.Getenv("SECRET_KEY_K1"))
	if err != nil {
		return uuid.Nil, http.StatusUnauthorized, "invalid or unauthorized device token"
	}
	deviceID, err := uuid.Parse(deviceIDStr)
	if err != nil {
		return uuid.Nil, http.StatusBadRequest, "invalid device id"
	}
	return deviceID, 0, ""
}

// StartIntegrityCleanup periodically prunes expired integrity challenges so
// the in-memory store cannot grow without bound.
func StartIntegrityCleanup(stop <-chan struct{}) {
	apiSafeGoLoop(stop, 10*time.Minute, func() {
		integrity.PruneExpiredChallenges(time.Now().UTC())
	})
}

// apiSafeGoLoop is a small ticker loop that logs rather than panics; it is
// intentionally separate from SafeGo because it needs a blocking ticker.
func apiSafeGoLoop(stop <-chan struct{}, interval time.Duration, fn func()) {
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				fn()
			case <-stop:
				return
			}
		}
	}()
}
