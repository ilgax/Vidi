package integrity

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync"
	"time"

	"core/internal/db"

	"github.com/google/uuid"
)

// ── Configuration ─────────────────────────────────────────────────────────────

const (
	// PackageName is the only app package accepted by Vidi's integrity
	// verification. Verdicts that name any other package are rejected.
	PackageName = "dev.ilgax.vidi"

	// ChallengeTTL is how long a challenge stays valid. It is intentionally
	// short so a stolen challenge cannot be replayed across a long window.
	ChallengeTTL = 2 * time.Minute

	// MaxTimestampSkew bounds how far in the future (or past) the token
	// request time may be, protecting against clock rollback on clients.
	MaxTimestampSkew = 5 * time.Minute
)

const (
	// StateTrusted marks a device whose latest server-verified verdict was
	// authoritative and positive.
	StateTrusted = "trusted"
	// StateUntrusted marks a device whose latest server-verified verdict was
	// authoritative and negative (app or device integrity failed).
	StateUntrusted = "untrusted"
	// StateUnavailable marks a device on which verification could not be
	// completed, e.g. Google's API was down or Play Integrity is unsupported.
	StateUnavailable = "unavailable"
	// StateUnknown marks a device that has never been verified.
	StateUnknown = "unknown"
)

// Error categories stored with each failure so operators can distinguish a
// genuine negative verdict from a transient Google/network failure.
const (
	ErrCatGoogleUnavailable = "google_api_unavailable"
	ErrCatChallengeExpired  = "challenge_expired"
	ErrCatChallengeUsed     = "challenge_already_used"
	ErrCatChallengeInvalid  = "challenge_invalid"
	ErrCatRequestHash       = "request_hash_mismatch"
	ErrCatPackageMismatch   = "package_mismatch"
	ErrCatTimestamp         = "stale_token"
	ErrCatAppRecognition    = "app_unrecognized"
	ErrCatDeviceIntegrity   = "device_integrity_failed"
	ErrCatTokenOnly         = "token_or_package_missing"
)

// ── Challenge storage ─────────────────────────────────────────────────────────

// Challenge is a one-time, device-bound attestation challenge.
type Challenge struct {
	DeviceID  uuid.UUID
	ExpiresAt time.Time
}

var challenges sync.Map // challenge string -> Challenge

// DefaultChallengeTTL is the TTL used by IssueChallenge.
func DefaultChallengeTTL() time.Duration { return ChallengeTTL }

// IssueChallenge creates a new cryptographically random, short-lived,
// device-bound challenge. Only the authenticated device identity may consume
// it, so a challenge minted for device A can never satisfy device B.
func IssueChallenge(deviceID uuid.UUID, opts ...Option) (string, error) {
	ttl := ChallengeTTL
	for _, opt := range opts {
		opt(&ttl)
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("generate challenge: %w", err)
	}
	challenge := base64.RawURLEncoding.EncodeToString(raw)
	now := time.Now().UTC()
	challenges.Store(challenge, Challenge{
		DeviceID:  deviceID,
		ExpiresAt: now.Add(ttl),
	})
	return challenge, nil
}

// Option mutates challenge issuance for tests.
type Option func(*time.Duration)

// WithTTL overrides the default TTL.
func WithTTL(d time.Duration) Option {
	return func(current *time.Duration) { *current = d }
}

// ChallengeState captures the outcome of a consumption attempt.
type ChallengeState string

const (
	ChallengeOK        ChallengeState = "ok"
	ChallengeExpired   ChallengeState = "expired"
	ChallengeUsed      ChallengeState = "already_used"
	ChallengeNotIssued ChallengeState = "not_issued"
	ChallengeWrongDev  ChallengeState = "wrong_device"
)

// ConsumeChallenge atomically validates and removes a challenge for the given
// device. It returns the state so the caller can persist an accurate error
// category. Consumption is mutually exclusive across concurrent goroutines
// because the sync.Map delete is atomic; the device ownership check happens
// inside the same critical section that removes the entry.
func ConsumeChallenge(challenge string, deviceID uuid.UUID, now time.Time) ChallengeState {
	if challenge == "" {
		return ChallengeNotIssued
	}
	value, ok := challenges.Load(challenge)
	if !ok {
		// Prune lazily so unused challenges do not grow the map forever.
		pruneExpiredChallenges(now)
		return ChallengeNotIssued
	}
	issued, ok := value.(Challenge)
	if !ok {
		challenges.Delete(challenge)
		return ChallengeNotIssued
	}
	// LoadAndDelete consumes the challenge atomically; exactly one goroutine
	// wins, so replay attempts fail with ChallengeUsed.
	_, consumed := challenges.LoadAndDelete(challenge)
	if !consumed {
		return ChallengeUsed
	}
	if !now.Before(issued.ExpiresAt) {
		return ChallengeExpired
	}
	if issued.DeviceID != deviceID {
		return ChallengeWrongDev
	}
	return ChallengeOK
}

// PruneExpiredChallenges removes all expired challenges. Run periodically so
// unused one-time challenges cannot accumulate in memory.
func PruneExpiredChallenges(now time.Time) {
	pruneExpiredChallenges(now)
}

func pruneExpiredChallenges(now time.Time) {
	challenges.Range(func(key, value any) bool {
		issued, ok := value.(Challenge)
		if !ok || !now.Before(issued.ExpiresAt) {
			challenges.Delete(key)
		}
		return true
	})
}

// ClearChallengesForTests empties the store; used by tests only.
func ClearChallengesForTests() {
	challenges.Range(func(key, _ any) bool {
		challenges.Delete(key)
		return true
	})
}

// ── Canonical request hash ────────────────────────────────────────────────────

// CanonicalMessage renders the exact byte sequence both Android and Core hash
// when binding an integrity token to a request. The format is deterministic
// and unambiguous:
//
//	"vidi-integrity-v1\n" +
//	"device-id\n" + lowercased canonical device UUID + "\n" +
//	"challenge\n" + challenge + "\n"
//
// Each field is preceded by a static label line and followed by a newline, so
// the concatenation can never be ambiguous (no bare field concatenation). The
// device identifier is normalized to lowercase canonical UUID form on both
// platforms. Every byte matters — changing this function requires changing
// Android's PlayIntegrityRequestHash.canonicalMessage.
func CanonicalMessage(deviceID uuid.UUID, challenge string) []byte {
	var b []byte
	b = append(b, "vidi-integrity-v1\n"...)
	b = append(b, "device-id\n"...)
	b = append(b, deviceID.String()...)
	b = append(b, '\n')
	b = append(b, "challenge\n"...)
	b = append(b, challenge...)
	b = append(b, '\n')
	return b
}

// ComputeRequestHash returns the hex-encoded SHA-256 of the canonical message.
// Android passes the same digest (as a hex string) to requestHash; Core returns
// the same value via the Payload.RequestHash field.
func ComputeRequestHash(deviceID uuid.UUID, challenge string) string {
	sum := sha256.Sum256(CanonicalMessage(deviceID, challenge))
	return hex.EncodeToString(sum[:])
}

// ── Decoder abstraction ───────────────────────────────────────────────────────

// Decoder decodes an opaque Play Integrity token server-side. The live
// implementation contacts Google's Play Integrity API; tests inject a
// deterministic fake. The decoded payload carries only normalized verdict
// data, never raw token bytes.
type Decoder interface {
	// DecodeToken verifies and decodes the token for the given package,
	// returning a normalized payload.
	DecodeToken(ctx context.Context, token, packageName string) (*Payload, error)
}

// Payload is the normalized verdict surface used by verification.
type Payload struct {
	PackageName        string   // attested package name
	RequestHash        string   // requestHash echoed by Google
	TimestampMillis    int64    // request timestamp on device
	AppRecognition     string   // PLAY_RECOGNIZED | UNRECOGNIZED_VERSION | UNKNOWN | UNEVALUATED | ""
	DeviceRecognition  []string // e.g. MEETS_DEVICE_INTEGRITY
	CertificateDigests []string // base64-encoded SHA-256 digests, when present
	VersionCode        int64    // app version code, when present
}

// HasDeviceIntegrity reports whether the payload carries MEETS_DEVICE_INTEGRITY.
func (p *Payload) HasDeviceIntegrity() bool {
	for _, v := range p.DeviceRecognition {
		if v == "MEETS_DEVICE_INTEGRITY" {
			return true
		}
	}
	return false
}

// HasStrongIntegrity reports whether MEETS_STRONG_INTEGRITY is present. Vidi
// deliberately does NOT require this verdict.
func (p *Payload) HasStrongIntegrity() bool {
	for _, v := range p.DeviceRecognition {
		if v == "MEETS_STRONG_INTEGRITY" {
			return true
		}
	}
	return false
}

// ── Store ─────────────────────────────────────────────────────────────────────

// ErrPersistenceUnavailable means Core has not initialized its application
// database pool yet. Integrity verification is informational, but silently
// dropping a verified observation makes the dashboard permanently stale and
// prevents the client from retrying persistence.
var ErrPersistenceUnavailable = errors.New("integrity persistence database unavailable")

// VerifyResult is the server-derived integrity state for one device.
type VerifyResult struct {
	State                   string
	AppRecognitionVerdict   string
	DeviceIntegrityVerdicts []string
	CertificateDigests      []string
	VersionCode             int64
	AttemptedAt             time.Time
	SucceededAt             *time.Time
	ErrorCategory           string
	ErrorMessage            string
}

// PersistResult stores a server-derived integrity outcome on the device row.
// It records both the attempt and error so the dashboard can show why the
// last verification failed while still keeping the last successful state
// visible through the dedicated last_success columns.
func PersistResult(ctx context.Context, deviceID uuid.UUID, r VerifyResult) error {
	// Resolve db.Pool at call time. db.Init assigns it after package
	// initialization, so caching it in a package variable would permanently
	// retain the nil startup value.
	livePool := db.Pool
	if livePool == nil {
		return ErrPersistenceUnavailable
	}
	payload, err := json.Marshal(struct {
		AppRecognition          string   `json:"app_recognition_verdict,omitempty"`
		DeviceRecognition       []string `json:"device_integrity_verdicts,omitempty"`
		CertificateSha256Base64 []string `json:"certificate_sha256_base64,omitempty"`
		VersionCode             int64    `json:"version_code,omitempty"`
		ErrorCategory           string   `json:"error_category,omitempty"`
		ErrorMessage            string   `json:"error_message,omitempty"`
	}{
		AppRecognition:          r.AppRecognitionVerdict,
		DeviceRecognition:       r.DeviceIntegrityVerdicts,
		CertificateSha256Base64: r.CertificateDigests,
		VersionCode:             r.VersionCode,
		ErrorCategory:           r.ErrorCategory,
		ErrorMessage:            r.ErrorMessage,
	})
	if err != nil {
		return err
	}

	if r.SucceededAt != nil {
		commandTag, err := livePool.Exec(ctx,
			`UPDATE devices
			 SET integrity_state = $1,
			     integrity_verdict_json = $2,
			     integrity_last_attempted_at = $3,
			     integrity_last_success_at = $4,
			     integrity_last_error_category = NULL,
			     integrity_last_error_message = NULL
			 WHERE id = $5`,
			r.State, payload, r.AttemptedAt, r.SucceededAt, deviceID,
		)
		if err != nil {
			return err
		}
		if rows := commandTag.RowsAffected(); rows != 1 {
			return fmt.Errorf("persist integrity result for device %s: update affected %d rows", deviceID, rows)
		}
		return nil
	}

	commandTag, err := livePool.Exec(ctx,
		`UPDATE devices
		 SET integrity_state = $1,
		     integrity_verdict_json = $2,
		     integrity_last_attempted_at = $3,
		     integrity_last_error_category = $4,
		     integrity_last_error_message = $5
		 WHERE id = $6`,
		r.State, payload, r.AttemptedAt, r.ErrorCategory, r.ErrorMessage, deviceID,
	)
	if err != nil {
		return err
	}
	if rows := commandTag.RowsAffected(); rows != 1 {
		return fmt.Errorf("persist integrity result for device %s: update affected %d rows", deviceID, rows)
	}
	return nil
}

// ── Live Google decoder ───────────────────────────────────────────────────────

// googleDecoder implements Decoder by calling Google's Play Integrity API.
type googleDecoder struct {
	svc playintegrityService
}

// DecodeToken implements Decoder.
func (g *googleDecoder) DecodeToken(ctx context.Context, token, packageName string) (*Payload, error) {
	return g.svc.decode(ctx, packageName, token)
}

// DefaultDecoderConfig reads the environment to build the live decoder. It
// returns nil when Play Integrity verification is not configured or malformed,
// preserving the existing informational/graceful behavior for local/dev use.
func DefaultDecoderConfig() Decoder {
	decoder, err := LoadDecoderConfig()
	if err != nil {
		if !errors.Is(err, ErrNotConfigured) {
			slog.Error("integrity: failed to create Play Integrity client", "err", err)
		}
		return nil
	}
	return decoder
}

// LoadDecoderConfig validates the selected credential source and constructs the
// local Google client without making a network request. Callers that make Play
// Integrity required can fail startup on the returned error.
func LoadDecoderConfig() (Decoder, error) {
	jsonData, configured, err := integrityCredentials()
	if err != nil {
		return nil, err
	}
	if !configured {
		return nil, ErrNotConfigured
	}
	svc, err := newPlayIntegrityService(jsonData)
	if err != nil {
		return nil, fmt.Errorf("invalid Play Integrity credentials: %w", err)
	}
	return &googleDecoder{svc: svc}, nil
}

// integrityCredentials applies the documented precedence: direct JSON, file
// path, then Base64 JSON. A selected but malformed higher-priority source does
// not silently fall through to another credential.
func integrityCredentials() ([]byte, bool, error) {
	if jsonStr := strings.TrimSpace(os.Getenv("PLAY_INTEGRITY_CREDENTIALS_JSON")); jsonStr != "" {
		return []byte(jsonStr), true, nil
	}
	if path := strings.TrimSpace(os.Getenv("PLAY_INTEGRITY_CREDENTIALS_PATH")); path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, false, fmt.Errorf("read Play Integrity credentials path: %w", err)
		}
		if len(strings.TrimSpace(string(data))) == 0 {
			return nil, false, fmt.Errorf("play Integrity credentials path is empty")
		}
		return data, true, nil
	}
	if encoded := strings.TrimSpace(os.Getenv("PLAY_INTEGRITY_CREDENTIALS_JSON_BASE64")); encoded != "" {
		compact := strings.Join(strings.Fields(encoded), "")
		for _, decoder := range []*base64.Encoding{
			base64.StdEncoding,
			base64.RawStdEncoding,
			base64.URLEncoding,
			base64.RawURLEncoding,
		} {
			data, err := decoder.DecodeString(compact)
			if err == nil && len(strings.TrimSpace(string(data))) > 0 && json.Valid(data) {
				return data, true, nil
			}
		}
		return nil, false, fmt.Errorf("PLAY_INTEGRITY_CREDENTIALS_JSON_BASE64 is malformed")
	}
	return nil, false, nil
}

// ── Verification orchestration ────────────────────────────────────────────────

// VerifyDevice executes the full server-side integrity verification flow:
// validate the challenge, decode with Google, compare request details,
// derive app/device state, persist, and consume the challenge — with the
// challenge consumed exactly once under concurrency.
//
// It returns the derived result plus a wire-type status for the API layer.
func VerifyDevice(
	ctx context.Context,
	decoder Decoder,
	deviceID uuid.UUID,
	challenge, token string,
	now time.Time,
) (VerifyResult, error) {
	if decoder == nil {
		return VerifyResult{}, ErrNotConfigured
	}
	if challenge == "" || token == "" {
		return VerifyResult{}, ErrMissingFields
	}

	// Challenge is validated and consumed before the Google round-trip so a
	// token that never completes cannot be replayed either. Consumption is
	// atomic; only one concurrent verify can succeed per challenge.
	state := ConsumeChallenge(challenge, deviceID, now)
	switch state {
	case ChallengeOK:
	case ChallengeExpired:
		return VerifyResult{State: StateUnknown, AttemptedAt: now, ErrorCategory: ErrCatChallengeExpired, ErrorMessage: "challenge expired"}, ErrChallenge
	case ChallengeUsed:
		return VerifyResult{State: StateUnknown, AttemptedAt: now, ErrorCategory: ErrCatChallengeUsed, ErrorMessage: "challenge already used"}, ErrChallenge
	case ChallengeWrongDev:
		return VerifyResult{State: StateUnknown, AttemptedAt: now, ErrorCategory: ErrCatChallengeInvalid, ErrorMessage: "challenge not issued for device"}, ErrChallenge
	default:
		return VerifyResult{State: StateUnknown, AttemptedAt: now, ErrorCategory: ErrCatChallengeInvalid, ErrorMessage: "challenge invalid"}, ErrChallenge
	}

	payload, err := decoder.DecodeToken(ctx, token, PackageName)
	if err != nil {
		// Google API failure is not a verdict: record unavailable so the
		// dashboard never mislabels a transient outage as a negative verdict.
		return VerifyResult{State: StateUnavailable, AttemptedAt: now, ErrorCategory: ErrCatGoogleUnavailable, ErrorMessage: err.Error()}, err
	}

	return verifyPayload(deviceID, payload, challenge, now)
}

// verifyPayload validates a decoded payload against the device and challenge
// and derives the server-side verdict. The challenge was already consumed.
func verifyPayload(deviceID uuid.UUID, payload *Payload, challenge string, now time.Time) (VerifyResult, error) {
	if payload.PackageName != PackageName {
		return VerifyResult{
			State:         StateUntrusted,
			AttemptedAt:   now,
			ErrorCategory: ErrCatPackageMismatch,
			ErrorMessage:  "package name mismatch",
		}, ErrRequestDetails
	}
	expected := ComputeRequestHash(deviceID, challenge)
	if payload.RequestHash == "" || payload.RequestHash != expected {
		return VerifyResult{
			State:         StateUntrusted,
			AttemptedAt:   now,
			ErrorCategory: ErrCatRequestHash,
			ErrorMessage:  "request hash mismatch",
		}, ErrRequestDetails
	}
	// The token was minted following the challenge request. Google timestamps
	// the request; a token older than the challenge or far in the future is
	// not trustworthy.
	requestTime := time.UnixMilli(payload.TimestampMillis).UTC()
	if payload.TimestampMillis <= 0 || requestTime.Before(now.Add(-MaxTimestampSkew)) || requestTime.After(now.Add(MaxTimestampSkew)) {
		return VerifyResult{
			State:         StateUntrusted,
			AttemptedAt:   now,
			ErrorCategory: ErrCatTimestamp,
			ErrorMessage:  "token timestamp out of range",
		}, ErrRequestDetails
	}

	// App integrity: a Play-recognized production install must report
	// PLAY_RECOGNIZED. UNRECOGNIZED_VERSION/UNKNOWN/UNEVALUATED never counts
	// as trusted.
	if payload.AppRecognition != "PLAY_RECOGNIZED" {
		return VerifyResult{
			State:                   StateUntrusted,
			AttemptedAt:             now,
			AppRecognitionVerdict:   payload.AppRecognition,
			DeviceIntegrityVerdicts: payload.DeviceRecognition,
			ErrorCategory:           ErrCatAppRecognition,
			ErrorMessage:            "app not Play-recognized",
		}, ErrAppIntegrity
	}

	// Device integrity: capture the full verdict list; require
	// MEETS_DEVICE_INTEGRITY. MEETS_STRONG_INTEGRITY is optional for Vidi.
	if !payload.HasDeviceIntegrity() {
		return VerifyResult{
			State:                   StateUntrusted,
			AttemptedAt:             now,
			AppRecognitionVerdict:   payload.AppRecognition,
			DeviceIntegrityVerdicts: payload.DeviceRecognition,
			ErrorCategory:           ErrCatDeviceIntegrity,
			ErrorMessage:            "device integrity not met",
		}, ErrDeviceIntegrity
	}

	nowPtr := now
	return VerifyResult{
		State:                   StateTrusted,
		AppRecognitionVerdict:   payload.AppRecognition,
		DeviceIntegrityVerdicts: payload.DeviceRecognition,
		CertificateDigests:      payload.CertificateDigests,
		VersionCode:             payload.VersionCode,
		AttemptedAt:             now,
		SucceededAt:             &nowPtr,
	}, nil
}

// ── Errors ────────────────────────────────────────────────────────────────────

var (
	ErrNotConfigured   = errors.New("play integrity is not configured")
	ErrMissingFields   = errors.New("challenge and token are required")
	ErrChallenge       = errors.New("challenge validation failed")
	ErrRequestDetails  = errors.New("request details did not match")
	ErrAppIntegrity    = errors.New("app integrity not met")
	ErrDeviceIntegrity = errors.New("device integrity not met")
)
