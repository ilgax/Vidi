package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestDevPolicyValidation(t *testing.T) {
	for _, invalid := range [][]string{nil, {}, {"unknown"}, {"passphrase"}, {"passkey", "passphrase"}, {"passkey", "passkey"}} {
		require.Error(t, validateDevPolicy(invalid))
	}
	// All ordered non-empty subsets, not just the examples.
	var visit func([]string)
	count := 0
	visit = func(policy []string) {
		if len(policy) > 0 {
			require.NoError(t, validateDevPolicy(policy))
			count++
		}
		for _, id := range []string{"passkey", "ring"} {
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
	require.Equal(t, 4, count)
	require.False(t, devFactors["passkey"].Metadata().Legacy)
	require.True(t, devFactors["ring"].Metadata().Legacy)
	require.NotContains(t, devFactors, "passphrase")
}
func TestDevTransactionGuards(t *testing.T) {
	now := time.Now()
	device := uuid.New()
	for _, policy := range [][]string{{"passkey"}, {"passkey", "ring"}, {"ring", "passkey"}, {"ring"}} {
		txn := devAuthTransaction{DeviceID: device, Policy: policy, Completed: []string{}, Status: "pending", ExpiresAt: now.Add(time.Minute)}
		for i, factor := range policy {
			require.NoError(t, txn.expected(device, factor, now))
			require.Error(t, txn.expected(uuid.New(), factor, now))
			require.Error(t, txn.expected(device, factor, now.Add(time.Hour)))
			for _, other := range []string{"passkey", "ring"} {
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
