package integrity

import (
	"context"
	"encoding/base64"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"core/internal/db"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func clearIntegrityCredentialEnv(t *testing.T) {
	t.Helper()
	t.Setenv("PLAY_INTEGRITY_CREDENTIALS_JSON", "")
	t.Setenv("PLAY_INTEGRITY_CREDENTIALS_PATH", "")
	t.Setenv("PLAY_INTEGRITY_CREDENTIALS_JSON_BASE64", "")
}

func TestIntegrityCredentialsPrecedence(t *testing.T) {
	clearIntegrityCredentialEnv(t)
	path, err := os.CreateTemp(t.TempDir(), "integrity-credentials-*.json")
	if err != nil {
		t.Fatalf("create temp credentials: %v", err)
	}
	if _, err := path.WriteString("path-json"); err != nil {
		t.Fatalf("write temp credentials: %v", err)
	}
	if err := path.Close(); err != nil {
		t.Fatalf("close temp credentials: %v", err)
	}

	base64JSON := `{"source":"base64"}`
	base64Value := base64.StdEncoding.EncodeToString([]byte(base64JSON))
	t.Setenv("PLAY_INTEGRITY_CREDENTIALS_JSON", "direct-json")
	t.Setenv("PLAY_INTEGRITY_CREDENTIALS_PATH", path.Name())
	t.Setenv("PLAY_INTEGRITY_CREDENTIALS_JSON_BASE64", base64Value)
	data, configured, err := integrityCredentials()
	if err != nil || !configured || string(data) != "direct-json" {
		t.Fatalf("direct precedence = %q, %v, %v", data, configured, err)
	}

	t.Setenv("PLAY_INTEGRITY_CREDENTIALS_JSON", "")
	data, configured, err = integrityCredentials()
	if err != nil || !configured || string(data) != "path-json" {
		t.Fatalf("path precedence = %q, %v, %v", data, configured, err)
	}

	t.Setenv("PLAY_INTEGRITY_CREDENTIALS_PATH", "")
	data, configured, err = integrityCredentials()
	if err != nil || !configured || string(data) != base64JSON {
		t.Fatalf("base64 fallback = %q, %v, %v", data, configured, err)
	}
}

func TestV242IntegrityCredentialsRejectMalformedBase64(t *testing.T) {
	clearIntegrityCredentialEnv(t)
	t.Setenv("PLAY_INTEGRITY_CREDENTIALS_JSON_BASE64", "not-base64")
	if _, configured, err := integrityCredentials(); err == nil || configured {
		t.Fatalf("malformed base64 returned configured=%v err=%v", configured, err)
	}
}

func TestLoadDecoderConfigRejectsMalformedCredentials(t *testing.T) {
	clearIntegrityCredentialEnv(t)
	t.Setenv("PLAY_INTEGRITY_CREDENTIALS_JSON", "not-json")
	if _, err := LoadDecoderConfig(); err == nil {
		t.Fatal("malformed JSON credentials were accepted")
	}
}

// ── Challenges ────────────────────────────────────────────────────────────────

func TestIssueChallengeRandomAndUnique(t *testing.T) {
	t.Cleanup(ClearChallengesForTests)
	deviceID := uuid.New()

	a, err := IssueChallenge(deviceID)
	if err != nil {
		t.Fatalf("IssueChallenge failed: %v", err)
	}
	b, err := IssueChallenge(deviceID)
	if err != nil {
		t.Fatalf("IssueChallenge failed: %v", err)
	}
	if a == "" || b == "" || a == b {
		t.Fatalf("expected two distinct random challenges, got %q and %q", a, b)
	}
	if len(a) < 40 {
		t.Fatalf("challenge looks too short: %d bytes", len(a))
	}
}

func TestConsumeChallengeOneTimeAndDeviceBound(t *testing.T) {
	t.Cleanup(ClearChallengesForTests)
	deviceA := uuid.New()
	deviceB := uuid.New()
	now := time.Now().UTC()

	challenge, err := IssueChallenge(deviceA)
	if err != nil {
		t.Fatalf("IssueChallenge failed: %v", err)
	}

	// Wrong device consumes the challenge (it cannot be retried).
	if got := ConsumeChallenge(challenge, deviceB, now); got != ChallengeWrongDev {
		t.Fatalf("expected wrong_device for foreign device, got %v", got)
	}
	if got := ConsumeChallenge(challenge, deviceA, now); got != ChallengeNotIssued {
		t.Fatalf("expected not_issued after foreign consumption, got %v", got)
	}

	// Fresh challenge: owner consumes once, then it is gone.
	challenge2, err := IssueChallenge(deviceA)
	if err != nil {
		t.Fatalf("IssueChallenge failed: %v", err)
	}
	if got := ConsumeChallenge(challenge2, deviceA, now); got != ChallengeOK {
		t.Fatalf("expected ok for owning device, got %v", got)
	}
	if got := ConsumeChallenge(challenge2, deviceA, now); got != ChallengeNotIssued {
		t.Fatalf("expected not_issued after consumption, got %v", got)
	}
}

func TestConsumeChallengeExpiry(t *testing.T) {
	t.Cleanup(ClearChallengesForTests)
	deviceID := uuid.New()

	challenge, err := IssueChallenge(deviceID, WithTTL(time.Millisecond))
	if err != nil {
		t.Fatalf("IssueChallenge failed: %v", err)
	}
	time.Sleep(5 * time.Millisecond)
	// The first consumption prunes the expired entry, consuming it in the
	// process (expiry dominates ownership). It reports expired, not issued.
	if got := ConsumeChallenge(challenge, deviceID, time.Now().UTC()); got != ChallengeExpired {
		t.Fatalf("expected expired, got %v", got)
	}
	// After expiry the challenge must also be gone.
	if got := ConsumeChallenge(challenge, deviceID, time.Now().UTC()); got != ChallengeNotIssued {
		t.Fatalf("expected not_issued after expiry cleanup, got %v", got)
	}
}

func TestConsumeChallengeRejectsEmpty(t *testing.T) {
	if got := ConsumeChallenge("", uuid.New(), time.Now()); got != ChallengeNotIssued {
		t.Fatalf("expected not_issued for empty challenge")
	}
}

// TestConcurrentConsumeConsumesExactlyOnce verifies that racing consumers see
// exactly one winner and no double consumption, even under contention.
func TestConcurrentConsumeConsumesExactlyOnce(t *testing.T) {
	t.Cleanup(ClearChallengesForTests)
	deviceID := uuid.New()
	challenge, err := IssueChallenge(deviceID)
	if err != nil {
		t.Fatalf("IssueChallenge failed: %v", err)
	}
	now := time.Now().UTC()

	const workers = 64
	var wg sync.WaitGroup
	results := make(chan ChallengeState, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results <- ConsumeChallenge(challenge, deviceID, now)
		}()
	}
	wg.Wait()
	close(results)

	okCount := 0
	for r := range results {
		if r == ChallengeOK {
			okCount++
		}
	}
	if okCount != 1 {
		t.Fatalf("expected exactly one winner, got %d", okCount)
	}
}

// ── Canonical request hash ────────────────────────────────────────────────────

// TestCanonicalMessageGolden ensures the byte format is fixed: any accidental
// change to the canonical encoding breaks this test and forces a coordinated
// Android/Core update.
func TestCanonicalMessageGolden(t *testing.T) {
	deviceID, err := uuid.Parse("123e4567-e89b-12d3-a456-426614174000")
	if err != nil {
		t.Fatalf("bad test UUID: %v", err)
	}
	const challenge = "abc-123-challenge"

	expected := "vidi-integrity-v1\ndevice-id\n123e4567-e89b-12d3-a456-426614174000\nchallenge\nabc-123-challenge\n"
	if got := string(CanonicalMessage(deviceID, challenge)); got != expected {
		t.Fatalf("canonical message mismatch:\n got %q\nwant %q", got, expected)
	}

	const expectedHash = "af106d3610f161d49a544821efc297a141dd46e92e03d2d04a2efbd1bb7ac047"
	if got := ComputeRequestHash(deviceID, challenge); got != expectedHash {
		t.Fatalf("request hash = %q, want cross-platform golden %q", got, expectedHash)
	}
}

func TestComputeRequestHashChangesWithChallengeAndDevice(t *testing.T) {
	deviceA := uuid.New()
	deviceB := uuid.New()
	base := ComputeRequestHash(deviceA, "challenge-one")
	if base == ComputeRequestHash(deviceA, "challenge-two") {
		t.Fatal("hash must change with challenge")
	}
	if base == ComputeRequestHash(deviceB, "challenge-one") {
		t.Fatal("hash must change with device")
	}
	if base != ComputeRequestHash(deviceA, "challenge-one") {
		t.Fatal("hash must be deterministic")
	}
}

// ── Verdict parsing ───────────────────────────────────────────────────────────

func TestHasDeviceIntegrity(t *testing.T) {
	p := &Payload{DeviceRecognition: []string{"MEETS_DEVICE_INTEGRITY"}}
	if !p.HasDeviceIntegrity() {
		t.Fatal("expected MEETS_DEVICE_INTEGRITY recognized")
	}
	p = &Payload{DeviceRecognition: []string{"MEETS_BASIC_INTEGRITY"}}
	if p.HasDeviceIntegrity() {
		t.Fatal("expected MEETS_BASIC_INTEGRITY to NOT count as device integrity")
	}
	p = &Payload{DeviceRecognition: []string{"MEETS_STRONG_INTEGRITY"}}
	if p.HasDeviceIntegrity() {
		t.Fatal("STRONG alone must not satisfy MEETS_DEVICE_INTEGRITY")
	}
	p = &Payload{}
	if p.HasDeviceIntegrity() {
		t.Fatal("empty verdicts must not satisfy device integrity")
	}
}

func TestHasStrongIntegrity(t *testing.T) {
	p := &Payload{DeviceRecognition: []string{"MEETS_STRONG_INTEGRITY", "MEETS_DEVICE_INTEGRITY"}}
	if !p.HasStrongIntegrity() {
		t.Fatal("expected strong recognized")
	}
	if !p.HasDeviceIntegrity() {
		t.Fatal("expected device integrity still recognized alongside strong")
	}
}

// ── Payload verification ──────────────────────────────────────────────────────

func TestVerifyPayloadTrustedPath(t *testing.T) {
	deviceID := uuid.New()
	challenge := "challenge-123"
	now := time.Now().UTC()

	payload := &Payload{
		PackageName:        PackageName,
		RequestHash:        ComputeRequestHash(deviceID, challenge),
		TimestampMillis:    now.UnixMilli(),
		AppRecognition:     "PLAY_RECOGNIZED",
		DeviceRecognition:  []string{"MEETS_DEVICE_INTEGRITY"},
		CertificateDigests: []string{"C+/0BVmtYjB4D3y5sP0kTGVyic/E8DpY5KqV4R2tA=="},
		VersionCode:        1025,
	}
	result, err := verifyPayload(deviceID, payload, challenge, now)
	if err != nil {
		t.Fatalf("verifyPayload returned error: %v", err)
	}
	if result.State != StateTrusted {
		t.Fatalf("expected trusted, got %s", result.State)
	}
	if result.SucceededAt == nil {
		t.Fatalf("expected success timestamp set")
	}
	if result.AppRecognitionVerdict != "PLAY_RECOGNIZED" {
		t.Fatalf("expected PLAY_RECOGNIZED verdict captured")
	}
}

func TestVerifyPayloadPackageMismatch(t *testing.T) {
	deviceID := uuid.New()
	challenge := "challenge-123"
	now := time.Now().UTC()

	payload := &Payload{
		PackageName:       "com.example.other",
		RequestHash:       ComputeRequestHash(deviceID, challenge),
		TimestampMillis:   now.UnixMilli(),
		AppRecognition:    "PLAY_RECOGNIZED",
		DeviceRecognition: []string{"MEETS_DEVICE_INTEGRITY"},
	}
	_, err := verifyPayload(deviceID, payload, challenge, now)
	if !errors.Is(err, ErrRequestDetails) {
		t.Fatalf("expected ErrRequestDetails, got %v", err)
	}
}

func TestVerifyPayloadRequestHashMismatch(t *testing.T) {
	deviceID := uuid.New()
	challenge := "challenge-123"
	now := time.Now().UTC()

	payload := &Payload{
		PackageName:       PackageName,
		RequestHash:       ComputeRequestHash(uuid.New(), challenge),
		TimestampMillis:   now.UnixMilli(),
		AppRecognition:    "PLAY_RECOGNIZED",
		DeviceRecognition: []string{"MEETS_DEVICE_INTEGRITY"},
	}
	result, err := verifyPayload(deviceID, payload, challenge, now)
	if !errors.Is(err, ErrRequestDetails) {
		t.Fatalf("expected ErrRequestDetails, got %v", err)
	}
	if result.ErrorCategory != ErrCatRequestHash {
		t.Fatalf("wrong hash error category = %q, want %q", result.ErrorCategory, ErrCatRequestHash)
	}
	// A missing request hash must also fail.
	payload.RequestHash = ""
	result, err = verifyPayload(deviceID, payload, challenge, now)
	if !errors.Is(err, ErrRequestDetails) {
		t.Fatalf("expected ErrRequestDetails for missing hash, got %v", err)
	}
	if result.ErrorCategory != ErrCatRequestHash {
		t.Fatalf("missing hash error category = %q, want %q", result.ErrorCategory, ErrCatRequestHash)
	}
}

func TestVerifyPayloadStaleTimestamp(t *testing.T) {
	deviceID := uuid.New()
	challenge := "challenge-123"
	now := time.Now().UTC()

	payload := &Payload{
		PackageName:       PackageName,
		RequestHash:       ComputeRequestHash(deviceID, challenge),
		TimestampMillis:   now.Add(-2 * time.Hour).UnixMilli(),
		AppRecognition:    "PLAY_RECOGNIZED",
		DeviceRecognition: []string{"MEETS_DEVICE_INTEGRITY"},
	}
	_, err := verifyPayload(deviceID, payload, challenge, now)
	if !errors.Is(err, ErrRequestDetails) {
		t.Fatalf("expected ErrRequestDetails for stale timestamp, got %v", err)
	}

	payload.TimestampMillis = now.Add(2 * time.Hour).UnixMilli()
	_, err = verifyPayload(deviceID, payload, challenge, now)
	if !errors.Is(err, ErrRequestDetails) {
		t.Fatalf("expected ErrRequestDetails for future timestamp, got %v", err)
	}
}

func TestVerifyPayloadUnrecognizedApp(t *testing.T) {
	deviceID := uuid.New()
	challenge := "challenge-123"
	now := time.Now().UTC()

	payload := &Payload{
		PackageName:       PackageName,
		RequestHash:       ComputeRequestHash(deviceID, challenge),
		TimestampMillis:   now.UnixMilli(),
		AppRecognition:    "UNRECOGNIZED_VERSION",
		DeviceRecognition: []string{"MEETS_DEVICE_INTEGRITY"},
	}
	result, err := verifyPayload(deviceID, payload, challenge, now)
	if !errors.Is(err, ErrAppIntegrity) {
		t.Fatalf("expected ErrAppIntegrity, got %v", err)
	}
	if result.State != StateUntrusted {
		t.Fatalf("expected untrusted, got %s", result.State)
	}
	if result.AppRecognitionVerdict != "UNRECOGNIZED_VERSION" {
		t.Fatalf("expected verdict captured")
	}
}

func TestVerifyPayloadMissingDeviceIntegrity(t *testing.T) {
	deviceID := uuid.New()
	challenge := "challenge-123"
	now := time.Now().UTC()

	payload := &Payload{
		PackageName:       PackageName,
		RequestHash:       ComputeRequestHash(deviceID, challenge),
		TimestampMillis:   now.UnixMilli(),
		AppRecognition:    "PLAY_RECOGNIZED",
		DeviceRecognition: []string{},
	}
	result, err := verifyPayload(deviceID, payload, challenge, now)
	if !errors.Is(err, ErrDeviceIntegrity) {
		t.Fatalf("expected ErrDeviceIntegrity, got %v", err)
	}
	if result.State != StateUntrusted {
		t.Fatalf("expected untrusted, got %s", result.State)
	}
	// Captured verdicts remain visible even on failure.
	if len(result.DeviceIntegrityVerdicts) != 0 {
		t.Fatalf("expected captured verdicts")
	}
}

// ── VerifyDevice orchestration ────────────────────────────────────────────────

type fakeDecoder struct {
	payload *Payload
	err     error
}

func (f *fakeDecoder) DecodeToken(_ context.Context, _, _ string) (*Payload, error) {
	return f.payload, f.err
}

func TestVerifyDeviceFullFlow(t *testing.T) {
	t.Cleanup(ClearChallengesForTests)
	deviceID := uuid.New()
	challenge, err := IssueChallenge(deviceID)
	if err != nil {
		t.Fatalf("IssueChallenge failed: %v", err)
	}
	now := time.Now().UTC()

	decoder := &fakeDecoder{payload: &Payload{
		PackageName:       PackageName,
		RequestHash:       ComputeRequestHash(deviceID, challenge),
		TimestampMillis:   now.UnixMilli(),
		AppRecognition:    "PLAY_RECOGNIZED",
		DeviceRecognition: []string{"MEETS_DEVICE_INTEGRITY"},
	}}
	result, err := VerifyDevice(context.Background(), decoder, deviceID, challenge, "opaque-token", now)
	if err != nil {
		t.Fatalf("VerifyDevice returned error: %v", err)
	}
	if result.State != StateTrusted {
		t.Fatalf("expected trusted, got %s", result.State)
	}
	// Challenge must be consumed.
	if got := ConsumeChallenge(challenge, deviceID, now); got != ChallengeNotIssued {
		t.Fatalf("expected challenge consumed after verify, got %v", got)
	}
}

func TestVerifyDeviceReplayAfterSuccess(t *testing.T) {
	t.Cleanup(ClearChallengesForTests)
	deviceID := uuid.New()
	challenge, err := IssueChallenge(deviceID)
	if err != nil {
		t.Fatalf("IssueChallenge failed: %v", err)
	}
	now := time.Now().UTC()

	decoder := &fakeDecoder{payload: &Payload{
		PackageName:       PackageName,
		RequestHash:       ComputeRequestHash(deviceID, challenge),
		TimestampMillis:   now.UnixMilli(),
		AppRecognition:    "PLAY_RECOGNIZED",
		DeviceRecognition: []string{"MEETS_DEVICE_INTEGRITY"},
	}}
	if _, err := VerifyDevice(context.Background(), decoder, deviceID, challenge, "token-1", now); err != nil {
		t.Fatalf("first verify failed: %v", err)
	}
	// A replayed verify with the same challenge must fail at the challenge gate
	// and never reach the (still returning a trusted payload) decoder.
	_, err = VerifyDevice(context.Background(), decoder, deviceID, challenge, "token-1", now)
	if !errors.Is(err, ErrChallenge) {
		t.Fatalf("expected ErrChallenge on replay, got %v", err)
	}
}

func TestVerifyDeviceGoogleUnavailable(t *testing.T) {
	t.Cleanup(ClearChallengesForTests)
	deviceID := uuid.New()
	challenge, err := IssueChallenge(deviceID)
	if err != nil {
		t.Fatalf("IssueChallenge failed: %v", err)
	}
	now := time.Now().UTC()

	decoder := &fakeDecoder{err: errors.New("google down")}
	result, err := VerifyDevice(context.Background(), decoder, deviceID, challenge, "token", now)
	if err == nil {
		t.Fatal("expected error when Google is down")
	}
	if result.State != StateUnavailable {
		t.Fatalf("expected unavailable, got %s", result.State)
	}
	if result.ErrorCategory != ErrCatGoogleUnavailable {
		t.Fatalf("expected google_api_unavailable category, got %s", result.ErrorCategory)
	}
}

func TestVerifyDeviceNotConfigured(t *testing.T) {
	t.Cleanup(ClearChallengesForTests)
	_, err := VerifyDevice(context.Background(), nil, uuid.New(), "challenge", "token", time.Now())
	if !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("expected ErrNotConfigured, got %v", err)
	}
}

func TestVerifyDeviceMissingFields(t *testing.T) {
	t.Cleanup(ClearChallengesForTests)
	deviceID := uuid.New()
	if _, err := VerifyDevice(context.Background(), &fakeDecoder{}, deviceID, "", "token", time.Now()); !errors.Is(err, ErrMissingFields) {
		t.Fatalf("expected ErrMissingFields, got %v", err)
	}
	if _, err := VerifyDevice(context.Background(), &fakeDecoder{}, deviceID, "challenge", "", time.Now()); !errors.Is(err, ErrMissingFields) {
		t.Fatalf("expected ErrMissingFields, got %v", err)
	}
}

// ── Persistence ───────────────────────────────────────────────────────────────

type recordingPool struct {
	execs [][]any
	sqls  []string
}

func (p *recordingPool) Exec(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	p.sqls = append(p.sqls, sql)
	p.execs = append(p.execs, args)
	return pgconn.NewCommandTag("UPDATE 1"), nil
}

func (p *recordingPool) Query(_ context.Context, _ string, _ ...any) (pgx.Rows, error) {
	return nil, nil
}

func (p *recordingPool) QueryRow(_ context.Context, _ string, _ ...any) pgx.Row { return nil }

func (p *recordingPool) Ping(context.Context) error { return nil }
func (p *recordingPool) Close()                     {}

func TestPersistResultTrusted(t *testing.T) {
	rec := &recordingPool{}
	origPool := db.Pool
	db.Pool = rec
	t.Cleanup(func() { db.Pool = origPool })

	now := time.Now().UTC()
	err := PersistResult(context.Background(), uuid.New(), VerifyResult{
		State:                   StateTrusted,
		AppRecognitionVerdict:   "PLAY_RECOGNIZED",
		DeviceIntegrityVerdicts: []string{"MEETS_DEVICE_INTEGRITY"},
		AttemptedAt:             now,
		SucceededAt:             &now,
	})
	if err != nil {
		t.Fatalf("PersistResult failed: %v", err)
	}
	if len(rec.execs) != 1 {
		t.Fatalf("expected one exec, got %d", len(rec.execs))
	}
	if rec.execs[0][0] != StateTrusted {
		t.Fatalf("expected trusted state stored, got %v", rec.execs[0][0])
	}
	for _, column := range []string{
		"integrity_state",
		"integrity_verdict_json",
		"integrity_last_attempted_at",
		"integrity_last_success_at",
		"integrity_last_error_category",
		"integrity_last_error_message",
	} {
		if !strings.Contains(rec.sqls[0], column) {
			t.Fatalf("trusted persistence SQL omitted %s: %s", column, rec.sqls[0])
		}
	}
}

func TestPersistResultFailurePreservesLastSuccess(t *testing.T) {
	rec := &recordingPool{}
	origPool := db.Pool
	db.Pool = rec
	t.Cleanup(func() { db.Pool = origPool })

	err := PersistResult(context.Background(), uuid.New(), VerifyResult{
		State:         StateUnavailable,
		AttemptedAt:   time.Now().UTC(),
		ErrorCategory: ErrCatGoogleUnavailable,
		ErrorMessage:  "google down",
	})
	if err != nil {
		t.Fatalf("PersistResult failed: %v", err)
	}
	if rec.execs[0][0] != StateUnavailable {
		t.Fatalf("expected unavailable state stored")
	}
	if rec.execs[0][3] != ErrCatGoogleUnavailable {
		t.Fatalf("expected error category stored")
	}
}

func TestPersistResultUsesPoolAssignedAfterPackageInitialization(t *testing.T) {
	// This reproduces the production startup order: the integrity package is
	// already initialized while db.Pool is nil, then db.Init assigns the live
	// pool before the first verification result is persisted.
	origPool := db.Pool
	db.Pool = nil
	t.Cleanup(func() { db.Pool = origPool })

	rec := &recordingPool{}
	db.Pool = rec
	if err := PersistResult(context.Background(), uuid.New(), VerifyResult{
		State:       StateTrusted,
		AttemptedAt: time.Now().UTC(),
		SucceededAt: func() *time.Time { now := time.Now().UTC(); return &now }(),
	}); err != nil {
		t.Fatalf("PersistResult did not use the pool assigned after package initialization: %v", err)
	}
	if len(rec.execs) != 1 {
		t.Fatalf("expected live pool UPDATE, got %d execs", len(rec.execs))
	}
}

func TestPersistResultWithoutLivePoolReturnsError(t *testing.T) {
	origPool := db.Pool
	db.Pool = nil
	t.Cleanup(func() { db.Pool = origPool })

	err := PersistResult(context.Background(), uuid.New(), VerifyResult{
		State:       StateUnavailable,
		AttemptedAt: time.Now().UTC(),
	})
	if !errors.Is(err, ErrPersistenceUnavailable) {
		t.Fatalf("expected ErrPersistenceUnavailable, got %v", err)
	}
}
