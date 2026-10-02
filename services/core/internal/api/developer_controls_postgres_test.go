//go:build integration

package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"core/internal/db"
)

// Invoked by the Admin production migration-chain fixture. The same handlers
// and authorization middleware are exercised against real row locks and SQL.
func TestDeveloperControlsMigratedSchemaProbe(t *testing.T) {
	dsn := os.Getenv("VIDI_DEV_CONTROLS_PROBE")
	if dsn == "" {
		t.Skip("production migration fixture required")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	require.NoError(t, err)
	defer pool.Close()
	old := db.Pool
	db.Pool = &db.ScopedPool{Pool: pool}
	defer func() { db.Pool = old }()
	t.Setenv("SECRET_KEY", "dev-controls-test-secret")
	t.Setenv("DEV_PORTAL_PATTERN", "0-1-2-1-0")
	t.Setenv("DEV_PORTAL_PASSPHRASE", "test-only long secret")
	dev, teacher, student, device, other := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	for _, entry := range []struct {
		id   uuid.UUID
		role string
	}{{dev, "dev"}, {teacher, "teacher"}, {student, "student"}} {
		_, err = pool.Exec(ctx, `INSERT INTO users(id,password_hash,role) VALUES($1,'test',$2)`, entry.id, entry.role)
		require.NoError(t, err)
	}
	for _, id := range []uuid.UUID{device, other} {
		_, err = pool.Exec(ctx, `INSERT INTO devices(id,student_id,udid,platform) VALUES($1,$2,$3,'android')`, id, student, id.String())
		require.NoError(t, err)
	}
	jwtFor := func(id uuid.UUID) string {
		raw, e := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{"sub": id.String(), "ver": 0, "exp": time.Now().Add(time.Hour).Unix()}).SignedString([]byte("dev-controls-test-secret"))
		require.NoError(t, e)
		return "Bearer " + raw
	}
	login := jwtFor(dev)
	passkeyActor := dev
	admin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "begin") {
			writeJSON(w, 200, map[string]any{"options": map[string]any{"userVerification": "required"}})
		} else {
			writeJSON(w, 200, map[string]string{"actor_id": passkeyActor.String()})
		}
	}))
	defer admin.Close()
	t.Setenv("ADMIN_INTERNAL_URL", admin.URL)
	router := chi.NewRouter()
	router.Post("/transactions", HandleDevAuthTransaction)
	router.Post("/transactions/{transaction}/factors/{factor}", HandleDevAuthTransaction)
	router.Post("/transactions/{transaction}/factors/{factor}/begin", HandleDevAuthTransaction)
	router.Get("/state", HandleDeviceDevState)
	router.Patch("/state", HandleDeviceDevState)
	router.Post("/state", HandleDeviceDevState)
	router.Post("/close", HandleDevPortalClose)
	router.Group(func(r chi.Router) {
		r.Use(RequireTeacher)
		r.Get("/policy", HandleDevAuthPolicy)
		r.Put("/policy", HandleDevAuthPolicy)
		r.Get("/devices/{id}", HandleRemoteDevState)
		r.Patch("/devices/{id}", HandleRemoteDevState)
	})
	call := func(method, path, body string, headers map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("X-Device-ID", testDeviceToken(device.String(), "dev-controls-test-secret"))
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	decode := func(rec *httptest.ResponseRecorder, out any) {
		t.Helper()
		require.Equal(t, 200, rec.Code, rec.Body.String())
		var envelope struct {
			Data json.RawMessage `json:"data"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &envelope))
		require.NoError(t, json.Unmarshal(envelope.Data, out))
	}
	auth := map[string]string{"Authorization": login}
	var policy struct {
		Factors   []string            `json:"factors"`
		Available []devFactorMetadata `json:"available_factors"`
	}
	decode(call("GET", "/policy", "", auth), &policy)
	require.Equal(t, []string{"passkey"}, policy.Factors)
	require.Equal(t, []devFactorMetadata{{"passkey", false}, {"passphrase", true}, {"ring", true}}, policy.Available)
	for _, body := range []string{`{"factors":[]}`, `{"factors":["other"]}`, `{"factors":["ring","ring"]}`} {
		require.Equal(t, 400, call("PUT", "/policy", body, auth).Code)
	}
	require.Equal(t, 403, call("PUT", "/policy", `{"factors":["ring"]}`, map[string]string{"Authorization": jwtFor(teacher)}).Code)
	require.Equal(t, 403, call("PUT", "/policy", `{"factors":["ring"]}`, map[string]string{"Authorization": jwtFor(student)}).Code)
	var portal string
	for _, chain := range [][]string{{"passkey"}, {"passphrase", "ring"}, {"passkey", "ring"}, {"passkey", "passphrase", "ring"}, {"ring", "passkey", "passphrase"}} {
		raw, _ := json.Marshal(map[string]any{"factors": chain})
		require.Equal(t, 200, call("PUT", "/policy", string(raw), auth).Code)
		var txn devAuthTransaction
		decode(call("POST", "/transactions", "", nil), &txn)
		require.Equal(t, chain, txn.Policy)
		// Global edits cannot change a transaction snapshot.
		require.Equal(t, 200, call("PUT", "/policy", `{"factors":["passkey"]}`, auth).Code)
		for index, factor := range chain {
			path := "/transactions/" + txn.ID + "/factors/" + factor
			require.Equal(t, 403, call("POST", path, `{}`, map[string]string{"X-Device-ID": testDeviceToken(other.String(), "dev-controls-test-secret")}).Code)
			wrong := "ring"
			if factor == wrong {
				wrong = "passkey"
			}
			require.Equal(t, 409, call("POST", "/transactions/"+txn.ID+"/factors/"+wrong, `{}`, nil).Code)
			value := ""
			if factor == "ring" {
				value = "0-1-2-1-0"
			}
			if factor == "passphrase" {
				value = "test-only long secret"
			}
			require.Equal(t, 200, call("POST", path+"/begin", `{}`, nil).Code)
			input, _ := json.Marshal(devFactorInput{Value: value, Credential: json.RawMessage(`{}`)})
			decode(call("POST", path, string(input), nil), &txn)
			require.Equal(t, index+1, txn.Index)
			require.Equal(t, chain[:index+1], txn.Completed)
			if index < len(chain)-1 {
				require.Empty(t, txn.Session, "intermediate factors cannot issue portal capabilities")
			}
		}
		require.Equal(t, "completed", txn.Status)
		require.NotEmpty(t, txn.Session)
		portal = txn.Session
		require.Equal(t, 409, call("POST", "/transactions/"+txn.ID+"/factors/"+chain[0], `{}`, nil).Code)
	}
	// Failed passphrases never advance and consume the same bounded attempt budget.
	require.Equal(t, 200, call("PUT", "/policy", `{"factors":["passphrase","ring"]}`, auth).Code)
	var failed devAuthTransaction
	decode(call("POST", "/transactions", "", nil), &failed)
	failPath := "/transactions/" + failed.ID + "/factors/passphrase"
	for attempt := 0; attempt < 5; attempt++ {
		require.Equal(t, 403, call("POST", failPath, `{"value":"incorrect"}`, nil).Code)
	}
	require.NoError(t, pool.QueryRow(ctx, `SELECT status,current_factor_index,completed_factors,attempts FROM dev_auth_transactions WHERE id=$1`, failed.ID).Scan(&failed.Status, &failed.Index, &failed.Completed, &failed.Attempts))
	require.Equal(t, "failed", failed.Status)
	require.Zero(t, failed.Index)
	require.Empty(t, failed.Completed)
	require.Equal(t, 5, failed.Attempts)
	require.Equal(t, 409, call("POST", failPath, `{"value":"test-only long secret"}`, nil).Code)
	// Concurrent final-factor submissions issue exactly one scoped session.
	require.Equal(t, 200, call("PUT", "/policy", `{"factors":["ring"]}`, auth).Code)
	var racing devAuthTransaction
	decode(call("POST", "/transactions", "", nil), &racing)
	var factorWG sync.WaitGroup
	factorCodes := make(chan int, 2)
	for i := 0; i < 2; i++ {
		factorWG.Add(1)
		go func() {
			defer factorWG.Done()
			factorCodes <- call("POST", "/transactions/"+racing.ID+"/factors/ring", `{"value":"0-1-2-1-0"}`, nil).Code
		}()
	}
	factorWG.Wait()
	close(factorCodes)
	factorCounts := map[int]int{}
	for code := range factorCodes {
		factorCounts[code]++
	}
	require.Equal(t, map[int]int{200: 1, 409: 1}, factorCounts)
	var sessions int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM dev_portal_sessions WHERE transaction_id=$1`, racing.ID).Scan(&sessions))
	require.Equal(t, 1, sessions)
	require.Equal(t, 200, call("PUT", "/policy", `{"factors":["passkey"]}`, auth).Code)
	var txn devAuthTransaction
	decode(call("POST", "/transactions", "", nil), &txn)
	_, err = pool.Exec(ctx, `UPDATE dev_auth_transactions SET expires_at=now()-interval '1 second' WHERE id=$1`, txn.ID)
	require.NoError(t, err)
	require.Equal(t, 410, call("POST", "/transactions/"+txn.ID+"/factors/passkey", `{}`, nil).Code)
	decode(call("POST", "/transactions", "", nil), &txn)
	passkeyActor = teacher
	require.Equal(t, 403, call("POST", "/transactions/"+txn.ID+"/factors/passkey", `{}`, nil).Code)
	passkeyActor = dev
	_, err = pool.Exec(ctx, `UPDATE users SET is_active=false WHERE id=$1`, dev)
	require.NoError(t, err)
	require.Equal(t, 403, call("POST", "/transactions/"+txn.ID+"/factors/passkey", `{}`, nil).Code)
	_, err = pool.Exec(ctx, `UPDATE users SET is_active=true WHERE id=$1`, dev)
	require.NoError(t, err)
	// A valid short elevation is bound to this exact login and purpose.
	_, err = pool.Exec(ctx, `INSERT INTO dev_control_elevations(token_hash,user_id,auth_version,login_hash,expires_at) VALUES($1,$2,0,$3,now()+interval '5 minutes')`, devHash("elevated"), dev, devHash(login))
	require.NoError(t, err)
	elevated := map[string]string{"Authorization": login, "X-Dev-Control-Elevation": "elevated"}
	var state devState
	devicePath := "/devices/" + device.String()
	decode(call("GET", devicePath, "", auth), &state)
	require.Equal(t, int64(1), state.Revision)
	settings := devSettings{DevMode: true, BypassBlocking: true, StealthMode: true, HiddenPackages: []string{"com.example.app"}}
	mutation := func(revision int64) string {
		raw, _ := json.Marshal(map[string]any{"expected_revision": revision, "settings": settings})
		return string(raw)
	}
	require.Equal(t, 403, call("PATCH", devicePath, mutation(1), auth).Code)
	require.Equal(t, 403, call("PATCH", devicePath, mutation(1), map[string]string{"Authorization": jwtFor(teacher), "X-Dev-Control-Elevation": "elevated"}).Code)
	require.Equal(t, 403, call("PATCH", "/state", mutation(1), map[string]string{"X-Dev-Portal-Session": "elevated"}).Code)
	require.Equal(t, 403, call("PATCH", devicePath, mutation(1), map[string]string{"Authorization": login, "X-Dev-Control-Elevation": portal}).Code)
	decode(call("PATCH", devicePath, mutation(1), elevated), &state)
	require.Equal(t, int64(2), state.Revision)
	require.Equal(t, "pending", state.Status)
	require.Equal(t, 409, call("PATCH", devicePath, mutation(1), elevated).Code)
	// Offline edits collapse into the one latest desired row.
	settings.DevMode = false
	decode(call("PATCH", devicePath, mutation(2), elevated), &state)
	settings.DevMode = true
	decode(call("PATCH", devicePath, mutation(3), elevated), &state)
	require.Equal(t, int64(4), state.Revision)
	report := func(revision int64) string {
		raw, _ := json.Marshal(map[string]any{"applied_revision": revision, "actual": settings, "apply_error": ""})
		return string(raw)
	}
	require.Equal(t, 409, call("POST", "/state", report(2), nil).Code)
	decode(call("GET", "/state", "", nil), &state)
	require.Equal(t, int64(4), state.Revision)
	require.Equal(t, int64(0), state.AppliedRevision)
	decode(call("POST", "/state", report(4), nil), &state)
	require.Equal(t, "synced", state.Status)
	require.True(t, IsDevMode(ctx, device))
	decode(call("PATCH", "/state", mutation(4), map[string]string{"X-Dev-Portal-Session": portal}), &state)
	require.Equal(t, int64(5), state.Revision)
	// CAS serializes concurrent human writes: exactly one wins.
	var wg sync.WaitGroup
	codes := make(chan int, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); codes <- call("PATCH", devicePath, mutation(5), elevated).Code }()
	}
	wg.Wait()
	close(codes)
	counts := map[int]int{}
	for code := range codes {
		counts[code]++
	}
	require.Equal(t, map[int]int{200: 1, 409: 1}, counts)
	_, err = pool.Exec(ctx, `UPDATE dev_control_elevations SET expires_at=now()-interval '1 second'`)
	require.NoError(t, err)
	require.Equal(t, 403, call("PATCH", devicePath, mutation(6), elevated).Code)
	// Keep valid remote authorization so block denial cannot be mistaken for expiry.
	_, err = pool.Exec(ctx, `UPDATE dev_control_elevations SET expires_at=now()+interval '5 minutes'`)
	require.NoError(t, err)
	var beforeBlock, afterBlock []byte
	require.NoError(t, pool.QueryRow(ctx, `SELECT to_jsonb(s) FROM dev_device_state s WHERE device_id=$1`, device).Scan(&beforeBlock))
	var auditBefore, auditAfter int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM dev_control_audit WHERE device_id=$1`, device).Scan(&auditBefore))
	_, err = pool.Exec(ctx, `UPDATE devices SET dev_portal_blocked=true WHERE id=$1`, device)
	require.NoError(t, err)
	require.Equal(t, 403, call("POST", "/transactions", "", nil).Code)
	require.Equal(t, 403, call("PATCH", devicePath, mutation(6), elevated).Code)
	require.Equal(t, 403, call("PATCH", "/state", mutation(6), map[string]string{"X-Dev-Portal-Session": portal}).Code)
	decode(call("GET", "/state", "", nil), &state)
	require.Equal(t, settings, state.Desired)
	require.Equal(t, settings, *state.Actual)
	require.Equal(t, int64(6), state.Revision)
	require.Equal(t, int64(4), state.AppliedRevision)
	require.True(t, IsDevMode(ctx, device))
	require.NoError(t, pool.QueryRow(ctx, `SELECT to_jsonb(s) FROM dev_device_state s WHERE device_id=$1`, device).Scan(&afterBlock))
	require.JSONEq(t, string(beforeBlock), string(afterBlock))
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM dev_portal_sessions WHERE device_id=$1`, device).Scan(&sessions))
	require.Zero(t, sessions)
	var transactionStatus string
	require.NoError(t, pool.QueryRow(ctx, `SELECT status FROM dev_auth_transactions WHERE id=$1`, txn.ID).Scan(&transactionStatus))
	require.Equal(t, "failed", transactionStatus)
	require.Equal(t, 403, call("POST", "/transactions/"+txn.ID+"/factors/passkey", `{}`, nil).Code)
	_, err = pool.Exec(ctx, `UPDATE devices SET dev_portal_blocked=false WHERE id=$1`, device)
	require.NoError(t, err)
	require.Equal(t, 403, call("PATCH", "/state", mutation(6), map[string]string{"X-Dev-Portal-Session": portal}).Code)
	require.Equal(t, 409, call("POST", "/transactions/"+txn.ID+"/factors/passkey", `{}`, nil).Code)
	require.NoError(t, pool.QueryRow(ctx, `SELECT to_jsonb(s) FROM dev_device_state s WHERE device_id=$1`, device).Scan(&afterBlock))
	require.JSONEq(t, string(beforeBlock), string(afterBlock))
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM dev_control_audit WHERE device_id=$1`, device).Scan(&auditAfter))
	require.Equal(t, auditBefore, auditAfter, "blocking/unblocking must not rewrite settings history")
	// New authentication works after unblocking, but old authorization stays revoked.
	decode(call("POST", "/transactions", "", nil), &txn)
	var audits int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM dev_control_audit`).Scan(&audits))
	require.Greater(t, audits, 15)
	// Invalid persisted policy fails closed.
	// Age earlier attempts so this assertion tests policy validation, not start limits.
	_, err = pool.Exec(ctx, `UPDATE dev_auth_transactions SET created_at=now()-interval '6 minutes' WHERE device_id=$1`, device)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE dev_auth_policy SET factors='["unknown"]'`)
	require.NoError(t, err)
	require.Equal(t, 503, call("POST", "/transactions", "", nil).Code)
	// Permanent removal retains its separate safe cleanup behavior.
	_, err = pool.Exec(ctx, `UPDATE devices SET removed_at=now() WHERE id=$1`, device)
	require.NoError(t, err)
	var desired devSettings
	var revision int64
	var raw []byte
	require.NoError(t, pool.QueryRow(ctx, `SELECT desired,revision FROM dev_device_state WHERE device_id=$1`, device).Scan(&raw, &revision))
	require.NoError(t, json.Unmarshal(raw, &desired))
	require.Equal(t, devSettings{HiddenPackages: []string{}}, desired)
	require.Equal(t, int64(7), revision)
}
