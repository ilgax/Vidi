package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"core/internal/db"
	"core/internal/security"

	"github.com/google/uuid"
)

func testDeviceToken(deviceUUID, secret string) string {
	return security.GenerateDeviceToken(deviceUUID, secret)
}

func TestHandleDevMode_MissingHeader(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/api/mdm/checkin/devmode", strings.NewReader(`{"dev_mode":true}`))
	w := httptest.NewRecorder()
	HandleDevMode(w, req)
	if w.Code != http.StatusBadRequest {
		t.Errorf("expected 400, got %d", w.Code)
	}
}

func TestHandleDevMode_InvalidToken(t *testing.T) {
	t.Setenv("SECRET_KEY", "test-secret")

	req := httptest.NewRequest(http.MethodPost, "/api/mdm/checkin/devmode", strings.NewReader(`{"dev_mode":true}`))
	req.Header.Set("X-Device-ID", "garbage")
	w := httptest.NewRecorder()
	HandleDevMode(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Errorf("expected 401, got %d", w.Code)
	}
}

func TestHandleDevMode_InvalidUUIDInToken(t *testing.T) {
	t.Setenv("SECRET_KEY", "test-secret")

	// Valid HMAC signature but non-UUID device id
	tok := testDeviceToken("not-a-uuid", "test-secret")
	req := httptest.NewRequest(http.MethodPost, "/api/mdm/checkin/devmode", strings.NewReader(`{"dev_mode":true}`))
	req.Header.Set("X-Device-ID", tok)
	w := httptest.NewRecorder()
	HandleDevMode(w, req)
	if w.Code != http.StatusBadRequest {
		t.Errorf("expected 400 for non-UUID device id, got %d", w.Code)
	}
}

func TestHandleDevMode_BadJSON(t *testing.T) {
	t.Setenv("SECRET_KEY", "test-secret")

	devID := uuid.New().String()
	tok := testDeviceToken(devID, "test-secret")

	oldPool := db.Pool
	db.Pool = &MockDB{
		queryRowScanFn: func(dest ...any) error {
			*(dest[0].(*bool)) = false
			return nil
		},
	}
	defer func() { db.Pool = oldPool }()

	req := httptest.NewRequest(http.MethodPost, "/api/mdm/checkin/devmode", strings.NewReader(`{bad`))
	req.Header.Set("X-Device-ID", tok)
	w := httptest.NewRecorder()
	HandleDevMode(w, req)
	if w.Code != http.StatusBadRequest {
		t.Errorf("expected 400 for bad json, got %d", w.Code)
	}
}

func TestHandleDevMode_EnableAndDisable(t *testing.T) {
	t.Setenv("SECRET_KEY", "test-secret")

	devID := uuid.New()
	tok := testDeviceToken(devID.String(), "test-secret")

	oldPool := db.Pool
	db.Pool = &MockDB{
		queryRowScanFn: func(dest ...any) error {
			*(dest[0].(*bool)) = false
			return nil
		},
	}
	defer func() { db.Pool = oldPool }()

	proof, err := issueDevPortalProof(devID, time.Now())
	if err != nil {
		t.Fatalf("issue proof: %v", err)
	}

	// Enable with a device-bound proof.
	req := httptest.NewRequest(http.MethodPost, "/api/mdm/checkin/devmode", strings.NewReader(`{"dev_mode":true,"proof":"`+proof+`"}`))
	req.Header.Set("X-Device-ID", tok)
	w := httptest.NewRecorder()
	HandleDevMode(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	if !IsDevMode(devID) {
		t.Error("dev mode should be active after enable")
	}

	// Disable
	req2 := httptest.NewRequest(http.MethodPost, "/api/mdm/checkin/devmode", strings.NewReader(`{"dev_mode":false}`))
	req2.Header.Set("X-Device-ID", tok)
	w2 := httptest.NewRecorder()
	HandleDevMode(w2, req2)
	if w2.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w2.Code)
	}
	if IsDevMode(devID) {
		t.Error("dev mode should be inactive after disable")
	}
}

func TestHandleDevMode_EnableRequiresOneTimeProof(t *testing.T) {
	t.Setenv("SECRET_KEY", "test-secret")
	t.Setenv("DEV_PORTAL_PASSPHRASE", "crossroads")
	t.Setenv("DEV_PORTAL_PATTERN", "0-1-2-1-0")

	devID := uuid.New()
	tok := testDeviceToken(devID.String(), "test-secret")

	oldPool := db.Pool
	db.Pool = &MockDB{
		queryRowScanFn: func(dest ...any) error {
			*(dest[0].(*bool)) = false
			return nil
		},
	}
	defer func() { db.Pool = oldPool }()

	withoutProof := httptest.NewRequest(http.MethodPost, "/api/mdm/checkin/devmode", strings.NewReader(`{"dev_mode":true}`))
	withoutProof.Header.Set("X-Device-ID", tok)
	withoutProofResult := httptest.NewRecorder()
	HandleDevMode(withoutProofResult, withoutProof)
	if withoutProofResult.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without proof, got %d", withoutProofResult.Code)
	}

	legacyField := httptest.NewRequest(http.MethodPost, "/api/mdm/devportal/auth", strings.NewReader(`{"passphrase":"crossroads","pin":"0-1-2-1-0"}`))
	legacyField.Header.Set("X-Device-ID", tok)
	legacyFieldResult := httptest.NewRecorder()
	HandleDevPortalAuth(legacyFieldResult, legacyField)
	if legacyFieldResult.Code != http.StatusForbidden {
		t.Fatalf("expected old pin field to be rejected, got %d", legacyFieldResult.Code)
	}

	wrongPassphrase := httptest.NewRequest(http.MethodPost, "/api/mdm/devportal/passphrase", strings.NewReader(`{"passphrase":"wrong"}`))
	wrongPassphrase.Header.Set("X-Device-ID", tok)
	wrongPassphraseResult := httptest.NewRecorder()
	HandleDevPortalPassphrase(wrongPassphraseResult, wrongPassphrase)
	if wrongPassphraseResult.Code != http.StatusForbidden {
		t.Fatalf("expected wrong passphrase 403, got %d", wrongPassphraseResult.Code)
	}

	passphrase := httptest.NewRequest(http.MethodPost, "/api/mdm/devportal/passphrase", strings.NewReader(`{"passphrase":"crossroads"}`))
	passphrase.Header.Set("X-Device-ID", tok)
	passphraseResult := httptest.NewRecorder()
	HandleDevPortalPassphrase(passphraseResult, passphrase)
	if passphraseResult.Code != http.StatusOK {
		t.Fatalf("expected passphrase 200, got %d", passphraseResult.Code)
	}
	var passphraseEnvelope struct {
		Data struct {
			Authorized       bool   `json:"authorized"`
			Challenge        string `json:"challenge"`
			ExpiresInSeconds int    `json:"expires_in_seconds"`
		} `json:"data"`
	}
	if err := json.NewDecoder(passphraseResult.Body).Decode(&passphraseEnvelope); err != nil {
		t.Fatalf("decode passphrase response: %v", err)
	}
	passphraseBody := passphraseEnvelope.Data
	if !passphraseBody.Authorized || passphraseBody.Challenge == "" || passphraseBody.ExpiresInSeconds <= 0 {
		t.Fatalf("invalid passphrase response: %+v", passphraseBody)
	}

	wrongPattern := httptest.NewRequest(http.MethodPost, "/api/mdm/devportal/auth", strings.NewReader(`{"challenge":"`+passphraseBody.Challenge+`","pattern":"wrong"}`))
	wrongPattern.Header.Set("X-Device-ID", tok)
	wrongPatternResult := httptest.NewRecorder()
	HandleDevPortalAuth(wrongPatternResult, wrongPattern)
	if wrongPatternResult.Code != http.StatusForbidden {
		t.Fatalf("expected wrong pattern 403, got %d", wrongPatternResult.Code)
	}

	auth := httptest.NewRequest(http.MethodPost, "/api/mdm/devportal/auth", strings.NewReader(`{"challenge":"`+passphraseBody.Challenge+`","pattern":"0-1-2-1-0"}`))
	auth.Header.Set("X-Device-ID", tok)
	authResult := httptest.NewRecorder()
	HandleDevPortalAuth(authResult, auth)
	if authResult.Code != http.StatusOK {
		t.Fatalf("expected auth 200, got %d", authResult.Code)
	}
	var authEnvelope struct {
		Data struct {
			Authorized       bool   `json:"authorized"`
			Proof            string `json:"proof"`
			ExpiresInSeconds int    `json:"expires_in_seconds"`
		} `json:"data"`
	}
	if err := json.NewDecoder(authResult.Body).Decode(&authEnvelope); err != nil {
		t.Fatalf("decode auth response: %v", err)
	}
	authBody := authEnvelope.Data
	if !authBody.Authorized || authBody.Proof == "" || authBody.ExpiresInSeconds <= 0 {
		t.Fatalf("invalid auth response: %+v", authBody)
	}

	enableBody := `{"dev_mode":true,"proof":"` + authBody.Proof + `"}`
	enable := httptest.NewRequest(http.MethodPost, "/api/mdm/checkin/devmode", strings.NewReader(enableBody))
	enable.Header.Set("X-Device-ID", tok)
	enableResult := httptest.NewRecorder()
	HandleDevMode(enableResult, enable)
	if enableResult.Code != http.StatusOK {
		t.Fatalf("expected first proof use 200, got %d", enableResult.Code)
	}

	replay := httptest.NewRequest(http.MethodPost, "/api/mdm/checkin/devmode", strings.NewReader(enableBody))
	replay.Header.Set("X-Device-ID", tok)
	replayResult := httptest.NewRecorder()
	HandleDevMode(replayResult, replay)
	if replayResult.Code != http.StatusForbidden {
		t.Fatalf("expected replayed proof 403, got %d", replayResult.Code)
	}
}

func TestConsumeDevPortalProof_RejectsWrongDeviceAndExpiry(t *testing.T) {
	now := time.Now()
	owner := uuid.New()
	other := uuid.New()

	wrongDeviceProof, err := issueDevPortalProof(owner, now)
	if err != nil {
		t.Fatalf("issue proof: %v", err)
	}
	if consumeDevPortalProof(wrongDeviceProof, other, now) {
		t.Fatal("proof must be bound to its authenticated device")
	}

	expiredProof, err := issueDevPortalProof(owner, now)
	if err != nil {
		t.Fatalf("issue proof: %v", err)
	}
	if consumeDevPortalProof(expiredProof, owner, now.Add(devPortalProofTTL)) {
		t.Fatal("proof must be rejected at expiry")
	}
}

func TestSetDevMode_DirectToggle(t *testing.T) {
	devID := uuid.New()
	SetDevMode(devID, true)
	if !IsDevMode(devID) {
		t.Error("SetDevMode(true) should make IsDevMode true")
	}
	SetDevMode(devID, false)
	if IsDevMode(devID) {
		t.Error("SetDevMode(false) should make IsDevMode false")
	}
}

func TestCheckDeviceToken_InvalidFormat(t *testing.T) {
	_, err := checkDeviceToken("not-a-token", "secret", "")
	if err == nil {
		t.Error("expected error for invalid token format")
	}
}

func TestCheckDeviceToken_FallbackSecret(t *testing.T) {
	devID := uuid.New().String()
	// Sign with fallback secret
	tok := testDeviceToken(devID, "fallback-secret")
	// Verify with primary=fail, fallback=match
	got, err := checkDeviceToken(tok, "wrong-primary", "fallback-secret")
	if err != nil {
		t.Fatalf("fallback secret should validate: %v", err)
	}
	if got != devID {
		t.Errorf("expected %s, got %s", devID, got)
	}
}

func TestCheckDeviceToken_NoFallback(t *testing.T) {
	devID := uuid.New().String()
	tok := testDeviceToken(devID, "secret")
	_, err := checkDeviceToken(tok, "wrong", "")
	if err == nil {
		t.Error("expected error when no fallback and primary mismatch")
	}
}

func TestDevPortalBlockedEndpointsReject(t *testing.T) {
	t.Setenv("SECRET_KEY", "test-secret")
	t.Setenv("DEV_PORTAL_PASSPHRASE", "crossroads")
	t.Setenv("DEV_PORTAL_PATTERN", "0-1-2-1-0")

	devID := uuid.New()
	tok := testDeviceToken(devID.String(), "test-secret")
	oldPool := db.Pool
	defer func() { db.Pool = oldPool }()

	// Blocked device: dev_portal_blocked = true from the DB.
	db.Pool = &MockDB{
		queryRowScanFn: func(dest ...any) error {
			*(dest[0].(*bool)) = true
			return nil
		},
	}

	// Passphrase step must be denied.
	req := httptest.NewRequest(http.MethodPost, "/api/mdm/devportal/passphrase", strings.NewReader(`{"passphrase":"crossroads"}`))
	req.Header.Set("X-Device-ID", tok)
	rec := httptest.NewRecorder()
	HandleDevPortalPassphrase(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on blocked passphrase, got %d", rec.Code)
	}

	// Issue a challenge as if not blocked, then re-block and deny the auth step.
	db.Pool = &MockDB{
		queryRowScanFn: func(dest ...any) error {
			*(dest[0].(*bool)) = false
			return nil
		},
	}
	challengeReq := httptest.NewRequest(http.MethodPost, "/api/mdm/devportal/passphrase", strings.NewReader(`{"passphrase":"crossroads"}`))
	challengeReq.Header.Set("X-Device-ID", tok)
	challengeRec := httptest.NewRecorder()
	HandleDevPortalPassphrase(challengeRec, challengeReq)
	if challengeRec.Code != http.StatusOK {
		t.Fatalf("expected 200 for unblocked challenge, got %d", challengeRec.Code)
	}
	var challengeBody struct {
		Challenge string `json:"challenge"`
	}
	if err := json.Unmarshal(challengeRec.Body.Bytes(), &challengeBody); err != nil {
		t.Fatalf("decode challenge: %v", err)
	}

	db.Pool = &MockDB{
		queryRowScanFn: func(dest ...any) error {
			*(dest[0].(*bool)) = true
			return nil
		},
	}
	authReq := httptest.NewRequest(http.MethodPost, "/api/mdm/devportal/auth", strings.NewReader(`{"challenge":"`+challengeBody.Challenge+`","pattern":"0-1-2-1-0"}`))
	authReq.Header.Set("X-Device-ID", tok)
	authRec := httptest.NewRecorder()
	HandleDevPortalAuth(authRec, authReq)
	if authRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on blocked auth, got %d", authRec.Code)
	}

	// Dev-mode enable must be denied even with a valid proof.
	proof, err := issueDevPortalProof(devID, time.Now())
	if err != nil {
		t.Fatalf("issue proof: %v", err)
	}
	devReq := httptest.NewRequest(http.MethodPost, "/api/mdm/checkin/devmode", strings.NewReader(`{"dev_mode":true,"proof":"`+proof+`"}`))
	devReq.Header.Set("X-Device-ID", tok)
	devRec := httptest.NewRecorder()
	HandleDevMode(devRec, devReq)
	if devRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on blocked dev mode, got %d", devRec.Code)
	}
	if IsDevMode(devID) {
		t.Fatal("dev mode must not be enabled on a blocked device")
	}
}
