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

func TestLocalLockAuthorizationBindingRevocationAndOutage(t *testing.T) {
	var payload = `{"data":{"version":5,"verifier":{"credential_reference":"explicit-key"}}}`
	var status = http.StatusOK
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/api/auth/passkey/internal/devportal/local-verifier", r.URL.Path)
		require.Equal(t, internalApiKey, r.Header.Get("X-Internal-Key"))
		w.WriteHeader(status)
		_, _ = w.Write([]byte(payload))
	}))
	defer server.Close()
	t.Setenv("ADMIN_INTERNAL_URL", server.URL)
	device, enrollment := uuid.New(), uuid.New()
	snapshot, err := localLockAuthorization(context.Background(), device, enrollment)
	require.NoError(t, err)
	require.Equal(t, device.String(), snapshot["device_id"])
	require.Equal(t, enrollment.String(), snapshot["enrollment_generation"])
	require.NotNil(t, snapshot["verifier"])
	payload = `{"data":{"version":6,"verifier":null}}`
	snapshot, err = localLockAuthorization(context.Background(), device, enrollment)
	require.NoError(t, err)
	require.Nil(t, snapshot["verifier"])
	status = 503
	snapshot, err = localLockAuthorization(context.Background(), device, enrollment)
	require.Error(t, err)
	require.Nil(t, snapshot)
}

func TestCheckinDecodesOnlyNonSecretLocalOverrideAudit(t *testing.T) {
	event := LocalLockOverrideEvent{uuid.New(), uuid.New(), 84, uuid.New(), 5, time.Now().UTC()}
	raw, err := json.Marshal(CheckinRequest{LocalLockOverrides: []LocalLockOverrideEvent{event}})
	require.NoError(t, err)
	req := httptest.NewRequest("POST", "/api/mdm/checkin", bodyFromString(string(raw)))
	decoded, err := decodeCheckinRequest(req)
	require.NoError(t, err)
	require.Equal(t, event, decoded.LocalLockOverrides[0])
	for _, forbidden := range []string{"challenge", "signature", "authenticatorData", "clientDataJSON"} {
		require.NotContains(t, string(raw), forbidden)
	}
}
