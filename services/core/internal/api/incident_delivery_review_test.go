//go:build integration

package api

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"core/internal/fcm"

	firebase "firebase.google.com/go"
	"firebase.google.com/go/messaging"
	"github.com/stretchr/testify/require"
	"google.golang.org/api/option"
)

type incidentFCMTransport struct{ code string }

func (tr incidentFCMTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: 400, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(fmt.Sprintf(`{"error":{"status":"INVALID_ARGUMENT","details":[{"@type":"type.googleapis.com/google.firebase.fcm.v1.FcmError","errorCode":%q}]}}`, tr.code))), Request: r}, nil
}
func incidentSDKError(t *testing.T, code string) error {
	t.Helper()
	ctx := context.Background()
	app, err := firebase.NewApp(ctx, &firebase.Config{ProjectID: "test-project"}, option.WithHTTPClient(&http.Client{Transport: incidentFCMTransport{code}}))
	require.NoError(t, err)
	client, err := app.Messaging(ctx)
	require.NoError(t, err)
	_, err = client.Send(ctx, &messaging.Message{Token: "test-token", Data: map[string]string{"test": "value"}})
	require.Error(t, err)
	return err
}
func TestIncidentsPostgresPermanentPushRegistration(t *testing.T) {
	f := newIncidentFixture(t)
	f.observe(t, IncidentObservation{Type: "mdm_removed", DeviceID: &f.device, StudentID: &f.student, Confirmed: true, Impacted: true})
	_, err := f.pool.Exec(f.ctx, `INSERT INTO user_fcm_tokens VALUES($1,'working'),($1,'rejected')`, f.teacher)
	require.NoError(t, err)
	rejected := incidentSDKError(t, "UNREGISTERED")
	calls := map[string]int{}
	sender := func(_ context.Context, token, _, _ string, _ map[string]string, _ string) error {
		calls[token]++
		if token == "rejected" {
			return rejected
		}
		return nil
	}
	require.NoError(t, dispatchIncidentPushes(f.ctx, sender))
	require.Equal(t, 0, f.count(t, "SELECT count(*) FROM user_fcm_tokens WHERE token='rejected'"))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incident_deliveries WHERE delivered_at IS NOT NULL"))
	require.NoError(t, dispatchIncidentPushes(f.ctx, sender))
	require.Equal(t, 1, calls["working"])
}

func TestIncidentsPostgresPushFailureClassification(t *testing.T) {
	for _, tc := range []struct{ sdk, code string }{
		{"UNREGISTERED", fcm.IncidentTokenRejected}, {"INVALID_ARGUMENT", fcm.IncidentPayloadInvalid},
		{"SENDER_ID_MISMATCH", fcm.IncidentProviderConfiguration}, {"UNAUTHENTICATED", fcm.IncidentProviderConfiguration},
		{"UNAVAILABLE", fcm.IncidentProviderTransient}, {"QUOTA_EXCEEDED", fcm.IncidentProviderTransient},
	} {
		t.Run(tc.sdk, func(t *testing.T) {
			require.Equal(t, tc.code, fcm.ClassifyIncidentSendError(fmt.Errorf("wrapped: %w", incidentSDKError(t, tc.sdk))))
		})
	}
	require.Equal(t, fcm.IncidentProviderConfiguration, fcm.ClassifyIncidentSendError(fcm.ErrMessagingUnavailable))
	require.Equal(t, fcm.IncidentProviderTransient, fcm.ClassifyIncidentSendError(context.DeadlineExceeded))
}
func TestIncidentsPostgresAllRejectedAndNoRecipient(t *testing.T) {
	for _, registered := range []bool{true, false} {
		t.Run(fmt.Sprint(registered), func(t *testing.T) {
			f := newIncidentFixture(t)
			f.observe(t, IncidentObservation{Type: "mdm_removed", DeviceID: &f.device, StudentID: &f.student, Confirmed: true, Impacted: true})
			if registered {
				_, err := f.pool.Exec(f.ctx, `INSERT INTO user_fcm_tokens VALUES($1,'rejected')`, f.teacher)
				require.NoError(t, err)
			}
			rejected := incidentSDKError(t, "UNREGISTERED")
			calls := 0
			sender := func(_ context.Context, _, _, _ string, _ map[string]string, _ string) error { calls++; return rejected }
			require.NoError(t, dispatchIncidentPushes(f.ctx, sender))
			require.NoError(t, reconcileIncidentDeliveryFailures(f.ctx))
			outcome := "no_recipient"
			if registered {
				outcome = "undeliverable"
			}
			require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incident_deliveries WHERE outcome=$1 AND completed_at IS NOT NULL AND delivered_at IS NULL", outcome))
			require.Equal(t, 0, f.count(t, "SELECT count(*) FROM incidents WHERE type='fcm_delivery_failure'"))
			require.Equal(t, 0, f.count(t, "SELECT count(*) FROM user_fcm_tokens"))
			require.NoError(t, dispatchIncidentPushes(f.ctx, sender))
			if registered {
				require.Equal(t, 1, calls)
			} else {
				require.Zero(t, calls)
			}
		})
	}
}
func TestIncidentsPostgresRetryableDeliveryFailures(t *testing.T) {
	for _, code := range []string{"UNAVAILABLE", "UNAUTHENTICATED", "INVALID_ARGUMENT"} {
		t.Run(code, func(t *testing.T) {
			f := newIncidentFixture(t)
			f.observe(t, IncidentObservation{Type: "mdm_removed", DeviceID: &f.device, StudentID: &f.student, Confirmed: true, Impacted: true})
			_, err := f.pool.Exec(f.ctx, `INSERT INTO user_fcm_tokens VALUES($1,'working'),($1,'retry')`, f.teacher)
			require.NoError(t, err)
			failure := incidentSDKError(t, code)
			failing := true
			calls := map[string]int{}
			sender := func(_ context.Context, token, _, _ string, _ map[string]string, _ string) error {
				calls[token]++
				if token == "retry" && failing {
					return failure
				}
				return nil
			}
			require.NoError(t, dispatchIncidentPushes(f.ctx, sender))
			require.NoError(t, reconcileIncidentDeliveryFailures(f.ctx))
			require.Equal(t, 2, f.count(t, "SELECT count(*) FROM user_fcm_tokens"))
			require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents WHERE type='fcm_delivery_failure' AND dev_severity='critical'"))
			require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incident_deliveries WHERE audience='dev'"))
			require.NoError(t, reconcileIncidentDeliveryFailures(f.ctx))
			require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incident_deliveries WHERE audience='dev'"))
			failing = false
			_, err = f.pool.Exec(f.ctx, `UPDATE incident_deliveries SET next_attempt_at=now() WHERE completed_at IS NULL`)
			require.NoError(t, err)
			// Receipts and completion survive a fresh worker invocation (no in-memory state).
			require.NoError(t, dispatchIncidentPushes(f.ctx, sender))
			require.Equal(t, 1, calls["working"])
			require.Equal(t, 2, calls["retry"])
			require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incident_deliveries WHERE audience='teacher' AND outcome='delivered'"))
			require.NoError(t, reconcileIncidentDeliveryFailures(f.ctx))
			_, err = f.pool.Exec(f.ctx, `UPDATE incidents SET healthy_since=now()-interval '6 minutes' WHERE type='fcm_delivery_failure'`)
			require.NoError(t, err)
			require.NoError(t, reconcileIncidentDeliveryFailures(f.ctx))
			require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents WHERE type='fcm_delivery_failure' AND state='resolved'"))
		})
	}
}
func TestIncidentsPostgresRegistrationChangesDuringSend(t *testing.T) {
	for _, reassign := range []bool{false, true} {
		t.Run(fmt.Sprint(reassign), func(t *testing.T) {
			f := newIncidentFixture(t)
			f.observe(t, IncidentObservation{Type: "mdm_removed", DeviceID: &f.device, StudentID: &f.student, Confirmed: true, Impacted: true})
			_, err := f.pool.Exec(f.ctx, `INSERT INTO user_fcm_tokens VALUES($1,'changing')`, f.teacher)
			require.NoError(t, err)
			failure := incidentSDKError(t, "UNREGISTERED")
			calls := 0
			sender := func(_ context.Context, _, _, _ string, _ map[string]string, _ string) error {
				calls++
				if calls > 1 {
					return nil
				}
				owner := f.teacher
				if reassign {
					owner = f.other
				}
				_, e := f.pool.Exec(f.ctx, `UPDATE user_fcm_tokens SET user_id=$1 WHERE token='changing'`, owner)
				require.NoError(t, e)
				return failure
			}
			require.NoError(t, dispatchIncidentPushes(f.ctx, sender))
			require.Equal(t, 1, f.count(t, "SELECT count(*) FROM user_fcm_tokens WHERE token='changing'"))
			require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incident_delivery_rejections"))
			_, err = f.pool.Exec(f.ctx, `UPDATE incident_deliveries SET next_attempt_at=now()`)
			require.NoError(t, err)
			require.NoError(t, dispatchIncidentPushes(f.ctx, sender))
			require.NoError(t, reconcileIncidentDeliveryFailures(f.ctx))
			if reassign {
				require.Equal(t, 1, calls)
				require.Equal(t, 0, f.count(t, "SELECT count(*) FROM incident_deliveries WHERE delivered_at IS NOT NULL"))
			} else {
				require.Equal(t, 2, calls)
				require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incident_deliveries WHERE delivered_at IS NOT NULL"))
			}
			require.Equal(t, 0, f.count(t, "SELECT count(*) FROM incidents WHERE type='fcm_delivery_failure'"))
		})
	}
}
func TestIncidentsPostgresLegacyFailureReclassification(t *testing.T) {
	f := newIncidentFixture(t)
	now := time.Now()
	id := f.observe(t, IncidentObservation{Type: "fcm_delivery_failure", Key: "provider_failure", Component: "fcm", Impacted: true, At: now})
	_, err := f.pool.Exec(f.ctx, `UPDATE incident_deliveries SET last_error_code='legacy_unclassified'`)
	require.NoError(t, err)
	require.NoError(t, reconcileIncidentDeliveryFailures(f.ctx))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents WHERE id=$1 AND dev_severity='warning' AND resolved_at IS NULL", id))
	sender := func(_ context.Context, _, _, _ string, _ map[string]string, _ string) error {
		t.Fatal("no recipient must not send")
		return nil
	}
	require.NoError(t, dispatchIncidentPushes(f.ctx, sender))
	require.NoError(t, reconcileIncidentDeliveryFailures(f.ctx))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incident_deliveries WHERE outcome='no_recipient'"))
}

func TestIncidentsPostgresDeliveryMigrationPreservesReceipts(t *testing.T) {
	f := newIncidentFixture(t)
	f.observe(t, IncidentObservation{Type: "mdm_removed", DeviceID: &f.device, StudentID: &f.student, Confirmed: true, Impacted: true})
	_, err := f.pool.Exec(f.ctx, `UPDATE incident_deliveries SET last_error_code='provider_failure';
 INSERT INTO incident_delivery_tokens(delivery_id,token_hash) SELECT id,'old-receipt' FROM incident_deliveries;`)
	require.NoError(t, err)
	raw, err := os.ReadFile("../db/incidents_review.sql")
	require.NoError(t, err)
	_, err = f.pool.Exec(f.ctx, string(raw))
	require.NoError(t, err)
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incident_deliveries WHERE completed_at IS NULL AND last_error_code='legacy_unclassified'"))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incident_delivery_tokens"))
	_, err = f.pool.Exec(f.ctx, `UPDATE incident_deliveries SET delivered_at=now()`)
	require.NoError(t, err)
	_, err = f.pool.Exec(f.ctx, string(raw))
	require.NoError(t, err)
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incident_deliveries WHERE completed_at=delivered_at AND outcome='delivered'"))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incident_delivery_tokens"))
}
