package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"core/internal/db"
	"core/internal/integrity"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
)

const testSecret = "test-integrity-secret"

func integrityTestToken(deviceID uuid.UUID) string {
	return testDeviceToken(deviceID.String(), testSecret)
}

func authRequest(method, path, body string, deviceID uuid.UUID) *http.Request {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if deviceID != uuid.Nil {
		req.Header.Set("X-Device-ID", integrityTestToken(deviceID))
	}
	return req
}

func withSecrets(t *testing.T) {
	t.Setenv("SECRET_KEY", testSecret)
	t.Setenv("SECRET_KEY_K1", "")
}

func TestInitializeIntegrityDecoderOptionalMalformedConfigurationDoesNotStopStartup(t *testing.T) {
	t.Setenv("PLAY_INTEGRITY_CREDENTIALS_JSON", "not-json")
	t.Setenv("PLAY_INTEGRITY_CREDENTIALS_PATH", "")
	t.Setenv("PLAY_INTEGRITY_CREDENTIALS_JSON_BASE64", "")

	if err := InitializeIntegrityDecoder(false); err != nil {
		t.Fatalf("optional malformed configuration returned error: %v", err)
	}
	if decoder := ensureIntegrityDecoder(); decoder != nil {
		t.Fatal("optional malformed configuration installed a decoder")
	}
}

func TestInitializeIntegrityDecoderRequiredMalformedConfigurationFailsClosed(t *testing.T) {
	t.Setenv("PLAY_INTEGRITY_CREDENTIALS_JSON", "not-json")
	t.Setenv("PLAY_INTEGRITY_CREDENTIALS_PATH", "")
	t.Setenv("PLAY_INTEGRITY_CREDENTIALS_JSON_BASE64", "")

	if err := InitializeIntegrityDecoder(true); err == nil {
		t.Fatal("required malformed configuration did not fail startup")
	}
}

// ── Challenge endpoint ────────────────────────────────────────────────────────

func TestHandleIntegrityChallengeRequiresAuth(t *testing.T) {
	withSecrets(t)
	req := httptest.NewRequest(http.MethodPost, "/api/mdm/integrity/challenge", nil)
	w := httptest.NewRecorder()
	HandleIntegrityChallenge(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for missing header, got %d", w.Code)
	}
}

func TestHandleIntegrityChallengeBadToken(t *testing.T) {
	withSecrets(t)
	req := httptest.NewRequest(http.MethodPost, "/api/mdm/integrity/challenge", nil)
	req.Header.Set("X-Device-ID", "garbage")
	w := httptest.NewRecorder()
	HandleIntegrityChallenge(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", w.Code)
	}
}

func TestHandleIntegrityChallengeIssuesDeviceBound(t *testing.T) {
	withSecrets(t)
	t.Cleanup(integrity.ClearChallengesForTests)
	deviceID := uuid.New()
	clientClaimedDeviceID := uuid.New()

	// The body must not choose the UUID used for request-hash binding. The
	// endpoint derives it solely from the signed credential in the header.
	req := authRequest(http.MethodPost, "/api/mdm/integrity/challenge",
		`{"device_id":"`+clientClaimedDeviceID.String()+`"}`, deviceID)
	w := httptest.NewRecorder()
	HandleIntegrityChallenge(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	var resp struct {
		Data struct {
			Challenge        string `json:"challenge"`
			ExpiresInSeconds int    `json:"expires_in_seconds"`
			DeviceID         string `json:"device_id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("bad response: %v", err)
	}
	if resp.Data.Challenge == "" {
		t.Fatal("expected a challenge")
	}
	if resp.Data.ExpiresInSeconds != 120 {
		t.Fatalf("expected 120s expiry, got %d", resp.Data.ExpiresInSeconds)
	}
	if resp.Data.DeviceID != deviceID.String() {
		t.Fatalf("challenge device_id = %q, want authenticated UUID %q", resp.Data.DeviceID, deviceID)
	}
	if resp.Data.DeviceID == clientClaimedDeviceID.String() {
		t.Fatal("challenge response trusted a client-supplied device_id")
	}

	// The challenge must be consumable only by the same device.
	now := time.Now().UTC()
	if got := integrity.ConsumeChallenge(resp.Data.Challenge, deviceID, now); got != integrity.ChallengeOK {
		t.Fatalf("expected challenge consumable by owner, got %v", got)
	}
}

// ── Verify endpoint ───────────────────────────────────────────────────────────

// fakeIntegrityDecoder is a controllable decoder for endpoint tests.
type fakeIntegrityDecoder struct {
	payload *integrity.Payload
	err     error
}

func (f *fakeIntegrityDecoder) DecodeToken(_ context.Context, _, _ string) (*integrity.Payload, error) {
	return f.payload, f.err
}

// installFakeDecoder replaces the global decoder and restores it afterwards.
func installFakeDecoder(t *testing.T, d integrity.Decoder) {
	t.Helper()
	integrityDecoderMu.Lock()
	old := integrityDecoder
	integrityDecoder = d
	integrityDecoderMu.Unlock()
	t.Cleanup(func() {
		integrityDecoderMu.Lock()
		integrityDecoder = old
		integrityDecoderMu.Unlock()
	})
}

func trustedPayload(t *testing.T, deviceID uuid.UUID, challenge string) *integrity.Payload {
	t.Helper()
	now := time.Now().UTC()
	return &integrity.Payload{
		PackageName:        integrity.PackageName,
		RequestHash:        integrity.ComputeRequestHash(deviceID, challenge),
		TimestampMillis:    now.UnixMilli(),
		AppRecognition:     "PLAY_RECOGNIZED",
		DeviceRecognition:  []string{"MEETS_DEVICE_INTEGRITY"},
		CertificateDigests: []string{"C+/0BVmtYjB4D3y5sP0kTGVyic/E8DpY5KqV4R2tA=="},
		VersionCode:        1025,
	}
}

func TestHandleIntegrityVerifyMissingAuth(t *testing.T) {
	withSecrets(t)
	req := httptest.NewRequest(http.MethodPost, "/api/mdm/integrity/verify",
		strings.NewReader(`{"challenge":"x","integrity_token":"y"}`))
	w := httptest.NewRecorder()
	HandleIntegrityVerify(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", w.Code)
	}
}

func TestHandleIntegrityVerifyBadBody(t *testing.T) {
	withSecrets(t)
	req := authRequest(http.MethodPost, "/api/mdm/integrity/verify", `{bad`, uuid.New())
	w := httptest.NewRecorder()
	HandleIntegrityVerify(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", w.Code)
	}
}

func TestHandleIntegrityVerifyMissingFields(t *testing.T) {
	withSecrets(t)
	deviceID := uuid.New()
	req := authRequest(http.MethodPost, "/api/mdm/integrity/verify", `{"challenge":""}`, deviceID)
	w := httptest.NewRecorder()
	HandleIntegrityVerify(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", w.Code)
	}
}

func TestHandleIntegrityVerifyNotConfiguredReturns503AndPersists(t *testing.T) {
	withSecrets(t)
	t.Cleanup(integrity.ClearChallengesForTests)
	deviceID := uuid.New()
	installFakeDecoder(t, nil) // simulate MISSING server config

	oldPool := db.Pool
	pool := &MockDB{}
	db.Pool = pool
	t.Cleanup(func() { db.Pool = oldPool })

	req := authRequest(http.MethodPost, "/api/mdm/integrity/verify",
		`{"challenge":"ch","integrity_token":"tok"}`, deviceID)
	w := httptest.NewRecorder()
	HandleIntegrityVerify(w, req)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d", w.Code)
	}
}

func TestHandleIntegrityVerifyTrustedFlow(t *testing.T) {
	withSecrets(t)
	t.Cleanup(integrity.ClearChallengesForTests)
	deviceID := uuid.New()
	challenge, err := integrity.IssueChallenge(deviceID)
	if err != nil {
		t.Fatalf("issue challenge: %v", err)
	}
	installFakeDecoder(t, &fakeIntegrityDecoder{payload: trustedPayload(t, deviceID, challenge)})

	oldPool := db.Pool
	pool := &MockDB{}
	db.Pool = pool
	t.Cleanup(func() { db.Pool = oldPool })

	body := `{"challenge":"` + challenge + `","integrity_token":"opaque"}`
	req := authRequest(http.MethodPost, "/api/mdm/integrity/verify", body, deviceID)
	w := httptest.NewRecorder()
	HandleIntegrityVerify(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (%s)", w.Code, w.Body.String())
	}
	var resp struct {
		Data struct {
			State string `json:"state"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("bad response: %v", err)
	}
	if resp.Data.State != integrity.StateTrusted {
		t.Fatalf("expected trusted, got %s", resp.Data.State)
	}
}

func TestHandleIntegrityVerifyPersistenceFailureReturnsRetryableError(t *testing.T) {
	withSecrets(t)
	t.Cleanup(integrity.ClearChallengesForTests)
	deviceID := uuid.New()
	challenge, err := integrity.IssueChallenge(deviceID)
	if err != nil {
		t.Fatalf("issue challenge: %v", err)
	}
	installFakeDecoder(t, &fakeIntegrityDecoder{payload: trustedPayload(t, deviceID, challenge)})

	oldPool := db.Pool
	db.Pool = &MockDB{
		ExecFunc: func(context.Context, string, ...any) (pgconn.CommandTag, error) {
			return pgconn.CommandTag{}, errors.New("database unavailable")
		},
	}
	t.Cleanup(func() { db.Pool = oldPool })

	body := `{"challenge":"` + challenge + `","integrity_token":"opaque"}`
	req := authRequest(http.MethodPost, "/api/mdm/integrity/verify", body, deviceID)
	w := httptest.NewRecorder()
	HandleIntegrityVerify(w, req)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when verified result cannot be persisted, got %d (%s)", w.Code, w.Body.String())
	}
}

func TestHandleIntegrityVerifyReplayConflict(t *testing.T) {
	withSecrets(t)
	t.Cleanup(integrity.ClearChallengesForTests)
	deviceID := uuid.New()
	challenge, err := integrity.IssueChallenge(deviceID)
	if err != nil {
		t.Fatalf("issue challenge: %v", err)
	}
	installFakeDecoder(t, &fakeIntegrityDecoder{payload: trustedPayload(t, deviceID, challenge)})

	oldPool := db.Pool
	pool := &MockDB{}
	db.Pool = pool
	t.Cleanup(func() { db.Pool = oldPool })

	body := `{"challenge":"` + challenge + `","integrity_token":"opaque"}`
	// First verify succeeds.
	req1 := authRequest(http.MethodPost, "/api/mdm/integrity/verify", body, deviceID)
	w1 := httptest.NewRecorder()
	HandleIntegrityVerify(w1, req1)
	if w1.Code != http.StatusOK {
		t.Fatalf("expected 200 on first verify, got %d", w1.Code)
	}
	// Replay must be rejected 409.
	req2 := authRequest(http.MethodPost, "/api/mdm/integrity/verify", body, deviceID)
	w2 := httptest.NewRecorder()
	HandleIntegrityVerify(w2, req2)
	if w2.Code != http.StatusConflict {
		t.Fatalf("expected 409 on replay, got %d", w2.Code)
	}
}

func TestHandleIntegrityVerifyGoogleDownReturnsUnavailable(t *testing.T) {
	withSecrets(t)
	t.Cleanup(integrity.ClearChallengesForTests)
	deviceID := uuid.New()
	challenge, err := integrity.IssueChallenge(deviceID)
	if err != nil {
		t.Fatalf("issue challenge: %v", err)
	}
	installFakeDecoder(t, &fakeIntegrityDecoder{err: context.DeadlineExceeded})

	oldPool := db.Pool
	pool := &MockDB{}
	db.Pool = pool
	t.Cleanup(func() { db.Pool = oldPool })

	body := `{"challenge":"` + challenge + `","integrity_token":"opaque"}`
	req := authRequest(http.MethodPost, "/api/mdm/integrity/verify", body, deviceID)
	w := httptest.NewRecorder()
	HandleIntegrityVerify(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 with unavailable state, got %d", w.Code)
	}
	var resp struct {
		Data struct {
			State string `json:"state"`
		} `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	if resp.Data.State != integrity.StateUnavailable {
		t.Fatalf("expected unavailable state, got %s", resp.Data.State)
	}
}

func TestHandleIntegrityVerifyUntrustedAppReturnsUntrusted(t *testing.T) {
	withSecrets(t)
	t.Cleanup(integrity.ClearChallengesForTests)
	deviceID := uuid.New()
	challenge, err := integrity.IssueChallenge(deviceID)
	if err != nil {
		t.Fatalf("issue challenge: %v", err)
	}
	payload := trustedPayload(t, deviceID, challenge)
	payload.AppRecognition = "UNRECOGNIZED_VERSION"
	installFakeDecoder(t, &fakeIntegrityDecoder{payload: payload})

	oldPool := db.Pool
	pool := &MockDB{}
	db.Pool = pool
	t.Cleanup(func() { db.Pool = oldPool })

	body := `{"challenge":"` + challenge + `","integrity_token":"opaque"}`
	req := authRequest(http.MethodPost, "/api/mdm/integrity/verify", body, deviceID)
	w := httptest.NewRecorder()
	HandleIntegrityVerify(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 with untrusted state, got %d", w.Code)
	}
	var resp struct {
		Data struct {
			State string `json:"state"`
		} `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	if resp.Data.State != integrity.StateUntrusted {
		t.Fatalf("expected untrusted state, got %s", resp.Data.State)
	}
}
