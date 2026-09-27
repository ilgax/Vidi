package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/getsentry/sentry-go"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"core/internal/db"
)

type devError struct {
	Code   string
	Status int
}

func (e *devError) Error() string           { return e.Code }
func devFail(code string, status int) error { return &devError{code, status} }
func devErrorResponse(w http.ResponseWriter, err error) {
	var typed *devError
	if !errors.As(err, &typed) {
		typed = &devError{"developer_service_unavailable", 503}
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(typed.Status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": typed.Code})
}
func devDecode(w http.ResponseWriter, r *http.Request, body any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 32768)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(body); err != nil {
		return devFail("invalid_request", 400)
	}
	if decoder.Decode(&struct{}{}) != io.EOF {
		return devFail("invalid_request", 400)
	}
	return nil
}
func devOpaque() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}
func devHash(raw string) string { sum := sha256.Sum256([]byte(raw)); return hex.EncodeToString(sum[:]) }
func devBegin(ctx context.Context) (pgx.Tx, error) {
	starter, ok := db.Pool.(interface {
		Begin(context.Context) (pgx.Tx, error)
	})
	if !ok {
		return nil, errors.New("transactions unavailable")
	}
	return starter.Begin(ctx)
}
func devActor(r *http.Request) (uuid.UUID, error) {
	actor := teacherFromCtx(r.Context())
	if actor.Role != "dev" || r.Header.Get("X-Impersonate") != "" {
		return uuid.Nil, devFail("developer_required", 403)
	}
	return actor.ID, nil
}

func devLockActor(ctx context.Context, tx pgx.Tx, actor uuid.UUID) error {
	var active bool
	err := tx.QueryRow(ctx, `SELECT is_active AND role='dev' FROM users WHERE id=$1 FOR SHARE`, actor).Scan(&active)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !active) {
		return devFail("user_no_longer_dev", 403)
	}
	return err
}

// Lock the existing device row before every auth/mutation. Blocking and removal
// serialize on this same row; no second block flag or cached authorization exists.
func devDevice(ctx context.Context, tx pgx.Tx, id uuid.UUID, gate bool) error {
	var blocked bool
	var eligible bool
	err := tx.QueryRow(ctx, `SELECT dev_portal_blocked, platform='android' AND removed_at IS NULL
 FROM devices WHERE id=$1 FOR UPDATE`, id).Scan(&blocked, &eligible)
	if errors.Is(err, pgx.ErrNoRows) {
		return devFail("device_unavailable", 404)
	}
	if err != nil {
		return err
	}
	if !eligible {
		return devFail("device_unavailable", 409)
	}
	if gate && blocked {
		return devFail("dev_access_blocked", 403)
	}
	return nil
}
func devDeviceIdentity(r *http.Request) (uuid.UUID, error) {
	id, status, _ := authenticatedDevPortalDevice(r)
	if status != 0 {
		return uuid.Nil, devFail("device_authentication_required", status)
	}
	return id, nil
}

type devFactorMetadata struct {
	ID     string `json:"id"`
	Legacy bool   `json:"legacy"`
}
type devFactorInput struct {
	Value      string          `json:"value"`
	Credential json.RawMessage `json:"credential"`
}
type devAuthFactor interface {
	Metadata() devFactorMetadata
	Begin(context.Context, string) (any, error)
	Verify(context.Context, string, devFactorInput) (*uuid.UUID, error)
}
type devPassphraseFactor struct{}

func (devPassphraseFactor) Metadata() devFactorMetadata { return devFactorMetadata{"passphrase", true} }
func (devPassphraseFactor) Begin(context.Context, string) (any, error) {
	if os.Getenv("DEV_PORTAL_PASSPHRASE") == "" {
		return nil, devFail("factor_not_configured", 503)
	}
	return nil, nil
}
func (devPassphraseFactor) Verify(_ context.Context, _ string, in devFactorInput) (*uuid.UUID, error) {
	expected := os.Getenv("DEV_PORTAL_PASSPHRASE")
	if expected == "" {
		return nil, devFail("factor_not_configured", 503)
	}
	// Compare fixed-length digests so comparison timing does not reveal the
	// configured secret's length. Neither value is logged or returned.
	want := sha256.Sum256([]byte(expected))
	got := sha256.Sum256([]byte(in.Value))
	if subtle.ConstantTimeCompare(got[:], want[:]) != 1 {
		return nil, devFail("invalid_passphrase", 403)
	}
	return nil, nil
}

type devRingFactor struct{}

func (devRingFactor) Metadata() devFactorMetadata { return devFactorMetadata{"ring", true} }
func (devRingFactor) Begin(context.Context, string) (any, error) {
	if os.Getenv("DEV_PORTAL_PATTERN") == "" {
		return nil, devFail("factor_not_configured", 503)
	}
	return nil, nil
}
func (devRingFactor) Verify(_ context.Context, _ string, in devFactorInput) (*uuid.UUID, error) {
	expected := os.Getenv("DEV_PORTAL_PATTERN")
	if expected == "" {
		return nil, devFail("factor_not_configured", 503)
	}
	if subtle.ConstantTimeCompare([]byte(in.Value), []byte(expected)) != 1 {
		return nil, devFail("invalid_ring", 403)
	}
	return nil, nil
}

type devPasskeyFactor struct{}

func (devPasskeyFactor) Metadata() devFactorMetadata { return devFactorMetadata{"passkey", false} }

var devPasskeyHTTP = &http.Client{Timeout: 15 * time.Second}

func devPasskeyCall(ctx context.Context, operation string, payload any) (json.RawMessage, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	base := os.Getenv("ADMIN_INTERNAL_URL")
	if base == "" {
		base = "http://admin:8000"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(base, "/")+"/api/auth/passkey/internal/devportal/"+operation, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Internal-Key", internalApiKey)
	resp, err := devPasskeyHTTP.Do(req)
	if err != nil {
		return nil, devFail("passkey_service_unavailable", 503)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != 200 {
		if resp.StatusCode >= 500 {
			return nil, devFail("rp_app_association_unavailable", 503)
		}
		return nil, devFail("webauthn_validation_failed", 403)
	}
	var result struct {
		Data json.RawMessage `json:"data"`
	}
	err = json.NewDecoder(io.LimitReader(resp.Body, 32768)).Decode(&result)
	return result.Data, err
}
func (devPasskeyFactor) Begin(ctx context.Context, id string) (any, error) {
	return devPasskeyCall(ctx, "begin", map[string]any{"transaction_id": id})
}
func (devPasskeyFactor) Verify(ctx context.Context, id string, in devFactorInput) (*uuid.UUID, error) {
	data, err := devPasskeyCall(ctx, "complete", map[string]any{"transaction_id": id, "credential": in.Credential})
	if err != nil {
		return nil, err
	}
	var result struct {
		ActorID uuid.UUID `json:"actor_id"`
	}
	if err = json.Unmarshal(data, &result); err != nil {
		return nil, err
	}
	if result.ActorID == uuid.Nil {
		return nil, devFail("developer_required", 403)
	}
	return &result.ActorID, nil
}

var devFactors = map[string]devAuthFactor{
	"passkey": devPasskeyFactor{}, "passphrase": devPassphraseFactor{}, "ring": devRingFactor{},
}

func validateDevPolicy(policy []string) error {
	if len(policy) == 0 {
		return devFail("invalid_factor_policy", 400)
	}
	seen := map[string]bool{}
	for _, id := range policy {
		if _, ok := devFactors[id]; !ok || seen[id] {
			return devFail("invalid_factor_policy", 400)
		}
		seen[id] = true
	}
	return nil
}
func devAudit(ctx context.Context, tx pgx.Tx, actor any, device any, source, setting string, old, next any) error {
	oldJSON, err := json.Marshal(old)
	if err != nil {
		return err
	}
	newJSON, err := json.Marshal(next)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO dev_control_audit(actor_id,device_id,source,setting,previous_value,new_value) VALUES($1,$2,$3,$4,$5,$6)`, actor, device, source, setting, oldJSON, newJSON)
	return err
}
func HandleDevAuthPolicy(w http.ResponseWriter, r *http.Request) {
	err := handleDevAuthPolicy(w, r)
	if err != nil {
		devErrorResponse(w, err)
	}
}
func handleDevAuthPolicy(w http.ResponseWriter, r *http.Request) error {
	actor, err := devActor(r)
	if err != nil {
		return err
	}
	ctx := r.Context()
	tx, err := devBegin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var policy []string
	if err = tx.QueryRow(ctx, `SELECT factors FROM dev_auth_policy WHERE singleton FOR UPDATE`).Scan(&policy); err != nil {
		return err
	}
	if r.Method == http.MethodPut {
		if err = devLockActor(ctx, tx, actor); err != nil {
			return err
		}
		var body struct {
			Factors []string `json:"factors"`
		}
		if err = devDecode(w, r, &body); err != nil {
			return err
		}
		if err = validateDevPolicy(body.Factors); err != nil {
			return err
		}
		if err = devAudit(ctx, tx, actor, nil, "dashboard", "auth_policy", policy, body.Factors); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE dev_auth_policy SET factors=$1,updated_by=$2,updated_at=now() WHERE singleton`, body.Factors, actor); err != nil {
			return err
		}
		policy = body.Factors
	}
	if err = validateDevPolicy(policy); err != nil {
		return devFail("invalid_persisted_policy", 503)
	}
	if err = tx.Commit(ctx); err != nil {
		return err
	}
	metadata := []devFactorMetadata{}
	for _, id := range []string{"passkey", "passphrase", "ring"} {
		metadata = append(metadata, devFactors[id].Metadata())
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]any{"factors": policy, "available_factors": metadata})
	return nil
}

type devAuthTransaction struct {
	ID               string     `json:"transaction_id"`
	DeviceID         uuid.UUID  `json:"-"`
	Policy           []string   `json:"policy_snapshot"`
	Index            int        `json:"current_factor_index"`
	Completed        []string   `json:"completed_factors"`
	CreatedAt        time.Time  `json:"created_at"`
	ExpiresAt        time.Time  `json:"expires_at"`
	Status           string     `json:"status"`
	Actor            *uuid.UUID `json:"-"`
	Attempts         int        `json:"-"`
	Session          string     `json:"session,omitempty"`
	SessionExpiresAt *time.Time `json:"session_expires_at,omitempty"`
}

func (t devAuthTransaction) expected(device uuid.UUID, factor string, now time.Time) error {
	if t.DeviceID != device {
		return devFail("transaction_device_mismatch", 403)
	}
	if !now.Before(t.ExpiresAt) {
		return devFail("transaction_expired", 410)
	}
	if t.Status != "pending" {
		return devFail("transaction_used", 409)
	}
	if validateDevPolicy(t.Policy) != nil || t.Index < 0 || t.Index >= len(t.Policy) || len(t.Completed) != t.Index {
		return devFail("invalid_transaction", 409)
	}
	for i, id := range t.Completed {
		if id != t.Policy[i] {
			return devFail("invalid_transaction", 409)
		}
	}
	if t.Policy[t.Index] != factor {
		return devFail("unexpected_factor", 409)
	}
	return nil
}
func HandleDevAuthTransaction(w http.ResponseWriter, r *http.Request) {
	// Sentry's HTTP middleware buffers bodies even with SendDefaultPII=false.
	// Detach that buffer before any factor input is read, including error paths.
	if hub := sentry.GetHubFromContext(r.Context()); hub != nil {
		hub.Scope().SetRequestBody(nil)
	}
	if err := handleDevAuthTransaction(w, r); err != nil {
		devErrorResponse(w, err)
	}
}
func handleDevAuthTransaction(w http.ResponseWriter, r *http.Request) error {
	device, err := devDeviceIdentity(r)
	if err != nil {
		return err
	}
	ctx := r.Context()
	tx, err := devBegin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err = devDevice(ctx, tx, device, true); err != nil {
		return err
	}
	id := chi.URLParam(r, "transaction")
	now := time.Now().UTC()
	t := devAuthTransaction{DeviceID: device, Completed: []string{}, CreatedAt: now, ExpiresAt: now.Add(5 * time.Minute), Status: "pending"}
	if id == "" {
		// Bound repeated starts independently of per-transaction factor attempts.
		if _, err = tx.Exec(ctx, `DELETE FROM dev_auth_transactions WHERE expires_at < now() - interval '1 day'`); err != nil {
			return err
		}
		var attempts int
		if err = tx.QueryRow(ctx, `SELECT count(*) FROM dev_auth_transactions WHERE device_id=$1 AND created_at>now()-interval '5 minutes'`, device).Scan(&attempts); err != nil {
			return err
		}
		if attempts >= 10 {
			return devFail("authentication_rate_limited", 429)
		}
		if err = tx.QueryRow(ctx, `SELECT factors FROM dev_auth_policy WHERE singleton`).Scan(&t.Policy); err != nil {
			return err
		}
		if validateDevPolicy(t.Policy) != nil {
			return devFail("invalid_persisted_policy", 503)
		}
		t.ID, err = devOpaque()
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO dev_auth_transactions(id,device_id,policy_snapshot,expires_at) VALUES($1,$2,$3,$4)`, t.ID, device, t.Policy, t.ExpiresAt)
		if err != nil {
			return err
		}
	} else {
		err = tx.QueryRow(ctx, `SELECT id,device_id,policy_snapshot,current_factor_index,completed_factors,created_at,expires_at,status,actor_id,attempts FROM dev_auth_transactions WHERE id=$1 FOR UPDATE`, id).Scan(&t.ID, &t.DeviceID, &t.Policy, &t.Index, &t.Completed, &t.CreatedAt, &t.ExpiresAt, &t.Status, &t.Actor, &t.Attempts)
		if errors.Is(err, pgx.ErrNoRows) {
			return devFail("transaction_unavailable", 404)
		}
		if err != nil {
			return err
		}
		factor := chi.URLParam(r, "factor")
		if err = t.expected(device, factor, now); err != nil {
			return err
		}
		impl := devFactors[factor]
		if strings.HasSuffix(r.URL.Path, "/begin") {
			options, beginErr := impl.Begin(ctx, t.ID)
			if beginErr != nil {
				return beginErr
			}
			if err = tx.Commit(ctx); err != nil {
				return err
			}
			writeJSON(w, 200, options)
			return nil
		}
		var input devFactorInput
		if err = devDecode(w, r, &input); err != nil {
			return err
		}
		actor, verifyErr := impl.Verify(ctx, t.ID, input)
		if verifyErr != nil {
			_, err = tx.Exec(ctx, `UPDATE dev_auth_transactions SET attempts=attempts+1,status=CASE WHEN attempts>=4 THEN 'failed' ELSE status END WHERE id=$1`, t.ID)
			if err != nil {
				return err
			}
			if err = tx.Commit(ctx); err != nil {
				return err
			}
			return verifyErr
		}
		if actor != nil {
			var active bool
			if err = tx.QueryRow(ctx, `SELECT is_active AND role='dev' FROM users WHERE id=$1 FOR SHARE`, actor).Scan(&active); err != nil {
				return err
			}
			if !active {
				return devFail("user_no_longer_dev", 403)
			}
			t.Actor = actor
		}
		// External WebAuthn verification may take time; an expired transaction
		// must not advance or issue a capability after that round trip.
		now = time.Now().UTC()
		if !now.Before(t.ExpiresAt) {
			return devFail("transaction_expired", 410)
		}
		t.Completed = append(t.Completed, factor)
		t.Index++
		if t.Index == len(t.Policy) {
			t.Status = "completed"
			t.Session, err = devOpaque()
			if err != nil {
				return err
			}
			expires := now.Add(5 * time.Minute)
			t.SessionExpiresAt = &expires
			_, err = tx.Exec(ctx, `INSERT INTO dev_portal_sessions(token_hash,device_id,transaction_id,expires_at) VALUES($1,$2,$3,$4)`, devHash(t.Session), device, t.ID, expires)
			if err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, `UPDATE dev_auth_transactions SET current_factor_index=$2,completed_factors=$3,status=$4,actor_id=$5 WHERE id=$1`, t.ID, t.Index, t.Completed, t.Status, t.Actor)
		if err != nil {
			return err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return err
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, t)
	return nil
}

// Old clients must upgrade instead of bypassing the configured factor policy.
func HandleRetiredDevPortal(w http.ResponseWriter, r *http.Request) {
	devErrorResponse(w, devFail("android_upgrade_required", 426))
}

func HandleDevPortalClose(w http.ResponseWriter, r *http.Request) {
	device, err := devDeviceIdentity(r)
	if err == nil {
		_, err = db.Pool.Exec(r.Context(), `DELETE FROM dev_portal_sessions WHERE token_hash=$1 AND device_id=$2`, devHash(r.Header.Get("X-Dev-Portal-Session")), device)
	}
	if err != nil {
		devErrorResponse(w, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"closed": true})
}
