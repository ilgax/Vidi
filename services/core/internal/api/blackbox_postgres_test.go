//go:build integration

package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"core/internal/db"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/require"
)

func TestBlackboxIncidentDecisionSurvivesRecovery(t *testing.T) {
	f := newIncidentFixture(t)
	at := time.Now().UTC()
	since := at.Add(-20 * time.Hour)
	id, err := ObserveIncident(f.ctx, IncidentObservation{Type: "device_offline", DeviceID: &f.device, StudentID: &f.student, At: at, Since: &since, Impacted: true, Details: map[string]any{"last_management_checkin": since, "device_removed": false}})
	require.NoError(t, err)
	var first json.RawMessage
	require.NoError(t, f.pool.QueryRow(f.ctx, `SELECT details FROM incident_events WHERE incident_id=$1 AND kind='decision_snapshot' ORDER BY id LIMIT 1`, id).Scan(&first))
	_, err = ObserveIncident(f.ctx, IncidentObservation{Type: "device_offline", DeviceID: &f.device, StudentID: &f.student, At: at.Add(time.Minute), Healthy: true, Details: map[string]any{"last_management_checkin": at.Add(time.Minute)}})
	require.NoError(t, err)
	var saved json.RawMessage
	require.NoError(t, f.pool.QueryRow(f.ctx, `SELECT details FROM incident_events WHERE incident_id=$1 AND kind='decision_snapshot' ORDER BY id LIMIT 1`, id).Scan(&saved))
	require.JSONEq(t, string(first), string(saved))
	var teacherVisible bool
	require.NoError(t, f.pool.QueryRow(f.ctx, `SELECT teacher_visible FROM incident_events WHERE incident_id=$1 AND kind='decision_snapshot' LIMIT 1`, id).Scan(&teacherVisible))
	require.False(t, teacherVisible)
}

func TestPanelDeviceReferencesRoundTripWithoutInternalIdentifiers(t *testing.T) {
	f := newIncidentFixture(t)
	_, err := f.pool.Exec(f.ctx, `ALTER TABLE devices ADD COLUMN panel_ref uuid NOT NULL DEFAULT gen_random_uuid()`)
	require.NoError(t, err)
	input := `{"id":"` + f.device.String() + `","platform":"ios","udid":"private","request_id":"correlation-id"}`
	projected, err := panelDeviceResponse(f.ctx, []byte(input))
	require.NoError(t, err)
	require.NotContains(t, string(projected), f.device.String())
	require.NotContains(t, string(projected), "private")
	require.NotContains(t, string(projected), "correlation-id")
	var value map[string]any
	require.NoError(t, json.Unmarshal(projected, &value))
	ref := value["id"].(string)
	require.True(t, strings.HasPrefix(ref, "dvc_"))
	route := chi.NewRouteContext()
	route.URLParams.Add("deviceID", ref)
	r := httptest.NewRequest(http.MethodPost, "/api/teacher/devices/"+ref+"?device_id="+ref, strings.NewReader(`{"device_id":"`+ref+`"}`))
	r.Header.Set("Content-Type", "application/json")
	r = r.WithContext(context.WithValue(f.ctx, chi.RouteCtxKey, route))
	w := httptest.NewRecorder()
	servePanelDevicePrivacy(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, f.device.String(), chi.URLParam(r, "deviceID"))
		require.Equal(t, f.device.String(), r.URL.Query().Get("device_id"))
		var body map[string]string
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		require.Equal(t, f.device.String(), body["device_id"])
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Request-ID", "internal-correlation")
		_, _ = w.Write([]byte(input))
	}), w, r)
	require.Equal(t, http.StatusOK, w.Code)
	require.Empty(t, w.Header().Get("X-Request-ID"))
	require.JSONEq(t, string(projected), w.Body.String())
	// Platform is also present on application rules. Preserve their IDs while
	// projecting the device removal response, which contains no platform field.
	input = `{"rule":{"id":"` + f.student.String() + `","platform":"ios"},"device":{"id":"` + f.device.String() + `","status":"removed"}}`
	projected, err = panelDeviceResponse(f.ctx, []byte(input))
	require.NoError(t, err)
	require.Contains(t, string(projected), f.student.String())
	require.NotContains(t, string(projected), f.device.String())
}

func TestBlackboxRetentionRemovesOnlyExpiredEvents(t *testing.T) {
	f := newIncidentFixture(t)
	_, err := f.pool.Exec(f.ctx, `CREATE TABLE device_blackbox_events(id bigserial PRIMARY KEY,occurred_at timestamptz)`)
	require.NoError(t, err)
	now := time.Now().UTC()
	_, err = f.pool.Exec(f.ctx, `INSERT INTO device_blackbox_events(occurred_at) SELECT $1::timestamptz FROM generate_series(1,10001) UNION ALL SELECT $2::timestamptz`, now.Add(-31*24*time.Hour), now)
	require.NoError(t, err)
	old := db.Pool
	db.Pool = f.pool
	t.Cleanup(func() { db.Pool = old })
	require.NoError(t, CleanupBlackbox(f.ctx, now))
	var count int
	require.NoError(t, f.pool.QueryRow(f.ctx, `SELECT count(*) FROM device_blackbox_events`).Scan(&count))
	require.Equal(t, 1, count)
}
