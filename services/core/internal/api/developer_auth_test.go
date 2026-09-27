package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/getsentry/sentry-go"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func allDevPolicies() [][]string {
	var policies [][]string
	var visit func([]string)
	visit = func(policy []string) {
		if len(policy) > 0 {
			policies = append(policies, append([]string{}, policy...))
		}
		for _, id := range []string{"passkey", "passphrase", "ring"} {
			seen := false
			for _, entry := range policy {
				seen = seen || entry == id
			}
			if !seen {
				visit(append(append([]string{}, policy...), id))
			}
		}
	}
	visit(nil)
	return policies
}
func TestDevPolicyValidation(t *testing.T) {
	for _, invalid := range [][]string{nil, {}, {"unknown"}, {"passkey", "passkey"}, {"passphrase", "ring", "passphrase"}} {
		require.Error(t, validateDevPolicy(invalid))
	}
	policies := allDevPolicies()
	require.Len(t, policies, 15)
	for _, policy := range policies {
		require.NoError(t, validateDevPolicy(policy), policy)
	}
	require.Len(t, devFactors, 3)
	require.False(t, devFactors["passkey"].Metadata().Legacy)
	require.True(t, devFactors["ring"].Metadata().Legacy)
	require.True(t, devFactors["passphrase"].Metadata().Legacy)
}
func TestDevTransactionGuards(t *testing.T) {
	now := time.Now()
	device := uuid.New()
	for _, policy := range allDevPolicies() {
		txn := devAuthTransaction{DeviceID: device, Policy: policy, Completed: []string{}, Status: "pending", ExpiresAt: now.Add(time.Minute)}
		for i, factor := range policy {
			require.NoError(t, txn.expected(device, factor, now))
			require.Error(t, txn.expected(uuid.New(), factor, now))
			require.Error(t, txn.expected(device, factor, now.Add(time.Hour)))
			for _, other := range []string{"passkey", "passphrase", "ring"} {
				if other != factor {
					require.Error(t, txn.expected(device, other, now))
				}
			}
			txn.Completed = append(txn.Completed, factor)
			txn.Index = i + 1
		}
		txn.Status = "completed"
		require.Error(t, txn.expected(device, policy[0], now))
	}
}
func TestDevPassphraseFactorIndependent(t *testing.T) {
	factor := devPassphraseFactor{}
	t.Setenv("DEV_PORTAL_PASSPHRASE", "test-only long secret")
	t.Setenv("DEV_PORTAL_PATTERN", "") // Configuration of other factors is irrelevant.
	options, err := factor.Begin(context.Background(), "transaction")
	require.NoError(t, err)
	require.Nil(t, options, "never expose the configured secret")
	actor, err := factor.Verify(context.Background(), "transaction", devFactorInput{Value: "test-only long secret"})
	require.NoError(t, err)
	require.Nil(t, actor, "legacy factors do not impersonate a developer account")
	for _, value := range []string{"", "incorrect", "test-only long secreu", "test-only long secret "} {
		_, err = factor.Verify(context.Background(), "transaction", devFactorInput{Value: value})
		require.Equal(t, devFail("invalid_passphrase", 403), err)
	}
	t.Setenv("DEV_PORTAL_PASSPHRASE", "")
	_, err = factor.Begin(context.Background(), "transaction")
	require.Equal(t, devFail("factor_not_configured", 503), err)
	_, err = factor.Verify(context.Background(), "transaction", devFactorInput{})
	require.Equal(t, devFail("factor_not_configured", 503), err)
}
func TestDevFactorRequestBodyExcludedFromTelemetry(t *testing.T) {
	for _, factor := range []string{"passkey", "passphrase", "ring"} {
		req := httptest.NewRequest("POST", "/api/mdm/devportal/transactions/opaque/factors/"+factor, strings.NewReader(`{"value":"sensitive-test-input"}`))
		hub := sentry.NewHub(nil, sentry.NewScope())
		hub.Scope().SetRequest(req) // Same lazy body buffer used by sentryhttp.
		req = req.WithContext(sentry.SetHubOnContext(req.Context(), hub))
		HandleDevAuthTransaction(httptest.NewRecorder(), req)
		// Reading through the original middleware wrapper must not reattach it.
		_, err := io.ReadAll(req.Body)
		require.NoError(t, err)
		event := hub.Scope().ApplyToEvent(sentry.NewEvent(), nil, nil)
		require.NotNil(t, event.Request)
		require.Empty(t, event.Request.Data)
	}
}
func TestDevRingFactorIndependent(t *testing.T) {
	t.Setenv("DEV_PORTAL_PATTERN", "0-1-2-1-0")
	for _, tc := range []struct{ id, value string }{{"ring", "0-1-2-1-0"}} {
		_, err := devFactors[tc.id].Verify(context.Background(), "any-transaction", devFactorInput{Value: tc.value})
		require.NoError(t, err)
		_, err = devFactors[tc.id].Verify(context.Background(), "any-transaction", devFactorInput{Value: "incorrect"})
		require.Error(t, err)
	}
}
func TestDevSettingsClosedSchema(t *testing.T) {
	for _, raw := range []string{`{}`, `{"arbitrary":true}`, `{"dev_mode":null,"bypass_blocking":false,"stealth_mode":false,"hidden_packages":[]}`, `{"dev_mode":"true","bypass_blocking":false,"stealth_mode":false,"hidden_packages":[]}`, `{"dev_mode":true,"bypass_blocking":false,"stealth_mode":false,"hidden_packages":["not a package"]}`} {
		var settings devSettings
		require.Error(t, json.Unmarshal([]byte(raw), &settings))
	}
	var settings devSettings
	require.NoError(t, json.Unmarshal([]byte(`{"dev_mode":true,"bypass_blocking":true,"stealth_mode":true,"hidden_packages":["com.z.app","com.a.app","com.z.app"]}`), &settings))
	require.Equal(t, []string{"com.a.app", "com.z.app"}, settings.HiddenPackages)
	state := devState{Revision: 2, Desired: settings, AppliedRevision: 1, Actual: &settings}
	require.Equal(t, "pending", state.syncStatus())
	state.AppliedRevision = 2
	require.Equal(t, "synced", state.syncStatus())
	state.ApplyError = "device_apply_failed"
	require.Equal(t, "error", state.syncStatus())
}
func TestDevTeacherDeniedAndLegacyRetired(t *testing.T) {
	for _, role := range []string{"teacher", "student", ""} {
		req := httptest.NewRequest(http.MethodPut, "/api/teacher/dev-controls/policy", nil)
		req = req.WithContext(context.WithValue(req.Context(), ctxTeacherKey{}, teacherCtx{ID: uuid.New(), Role: role}))
		w := httptest.NewRecorder()
		HandleDevAuthPolicy(w, req)
		require.Equal(t, 403, w.Code)
		w = httptest.NewRecorder()
		HandleRemoteDevState(w, req)
		require.Equal(t, 403, w.Code)
	}
	w := httptest.NewRecorder()
	HandleRetiredDevPortal(w, httptest.NewRequest("POST", "/legacy", nil))
	require.Equal(t, 426, w.Code)
}
