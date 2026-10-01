package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestIOSLockDeliveryRequiresServerAuthentication(t *testing.T) {
	old := nanomdmWebhookKey
	nanomdmWebhookKey = "fixture-key"
	defer func() { nanomdmWebhookKey = old }()
	request := httptest.NewRequest("POST", "/api/mdm/secure-lock/delivery", strings.NewReader(`{}`))
	response := httptest.NewRecorder()
	HandleIOSLockDelivery(response, request)
	require.Equal(t, http.StatusUnauthorized, response.Code)
	request = httptest.NewRequest("POST", "/api/mdm/secure-lock/delivery", strings.NewReader(`{}`))
	request.SetBasicAuth("nanomdm", nanomdmWebhookKey)
	response = httptest.NewRecorder()
	HandleIOSLockDelivery(response, request)
	require.Equal(t, http.StatusBadRequest, response.Code)
}

func TestIOSLockRetryDelayIsBounded(t *testing.T) {
	require.Equal(t, 5*time.Second, iosLockReassertDelay)
	for attempts, want := range []time.Duration{30 * time.Second, 30 * time.Second, time.Minute, 2 * time.Minute, 4 * time.Minute, 5 * time.Minute} {
		require.Equal(t, want, iosLockRetryDelay(attempts))
	}
	require.Equal(t, 5*time.Minute, iosLockRetryDelay(1000))
}
