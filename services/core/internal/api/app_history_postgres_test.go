//go:build integration

package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"core/internal/security"
)

func newAppHistoryFixture(t *testing.T) incidentFixture {
	f := newIncidentFixture(t)
	ddl, err := os.ReadFile("../db/app_history.sql")
	require.NoError(t, err)
	_, err = f.pool.Exec(f.ctx, string(ddl))
	require.NoError(t, err)
	return f
}

func recordSnapshot(t *testing.T, f incidentFixture, device uuid.UUID, at time.Time, apps ...appSnapshotEntry) {
	t.Helper()
	require.NoError(t, withDBTransaction(f.ctx, func(exec sqlExecutor) error {
		return recordAppSnapshot(f.ctx, exec, device, apps, at)
	}))
}

type appHistoryEventRow struct {
	appID, name, event string
	occurredAt         *time.Time
	windowStart        *time.Time
}

func appHistoryEvents(t *testing.T, f incidentFixture, device uuid.UUID) []appHistoryEventRow {
	t.Helper()
	rows, err := f.pool.Query(f.ctx, `SELECT app_id,name,event,occurred_at,window_start FROM device_app_events WHERE device_id=$1 ORDER BY id`, device)
	require.NoError(t, err)
	defer rows.Close()
	var out []appHistoryEventRow
	for rows.Next() {
		var e appHistoryEventRow
		require.NoError(t, rows.Scan(&e.appID, &e.name, &e.event, &e.occurredAt, &e.windowStart))
		out = append(out, e)
	}
	require.NoError(t, rows.Err())
	return out
}

func TestAppHistoryFirstSnapshotIsBaselineThenDiffs(t *testing.T) {
	f := newAppHistoryFixture(t)
	start := time.Now().UTC().Add(-2 * time.Hour).Truncate(time.Second)
	recordSnapshot(t, f, f.device, start, appSnapshotEntry{ID: "com.school", Name: "School"}, appSnapshotEntry{ID: "com.game", Name: "Game"})
	require.Empty(t, appHistoryEvents(t, f, f.device))

	installedAt := start.Add(30 * time.Minute)
	second := start.Add(time.Hour)
	recordSnapshot(t, f, f.device, second, appSnapshotEntry{ID: "com.school", Name: "School"}, appSnapshotEntry{ID: "com.video", Name: "Video", InstalledAt: &installedAt})
	events := appHistoryEvents(t, f, f.device)
	require.Len(t, events, 2)
	require.Equal(t, "com.game", events[0].appID)
	require.Equal(t, "Game", events[0].name)
	require.Equal(t, "removed", events[0].event)
	require.Nil(t, events[0].occurredAt)
	require.Equal(t, "com.video", events[1].appID)
	require.Equal(t, "installed", events[1].event)
	require.True(t, installedAt.Equal(*events[1].occurredAt))
	require.True(t, start.Equal(*events[1].windowStart))

	// A delayed older snapshot cannot rewind history.
	recordSnapshot(t, f, f.device, start.Add(10*time.Minute), appSnapshotEntry{ID: "com.game", Name: "Game"})
	require.Len(t, appHistoryEvents(t, f, f.device), 2)

	// Reinstalling a removed app records a new install.
	recordSnapshot(t, f, f.device, second.Add(time.Minute), appSnapshotEntry{ID: "com.school", Name: "School"}, appSnapshotEntry{ID: "com.video", Name: "Video"}, appSnapshotEntry{ID: "com.game", Name: "Game"})
	events = appHistoryEvents(t, f, f.device)
	require.Len(t, events, 3)
	require.Equal(t, "com.game", events[2].appID)
	require.Equal(t, "installed", events[2].event)

	// Other devices keep separate baselines.
	require.Empty(t, appHistoryEvents(t, f, f.otherDevice))
}

func TestAppHistoryFromIOSInventoryAndPeriodicRefresh(t *testing.T) {
	f := newAppHistoryFixture(t)
	_, err := f.pool.Exec(f.ctx, `CREATE TABLE mdm_installed_apps(device_id uuid,bundle_id text,name text,version text,captured_at timestamptz,PRIMARY KEY(device_id,bundle_id));
 CREATE TABLE mdm_installed_app_inventory(device_id uuid PRIMARY KEY,captured_at timestamptz)`)
	require.NoError(t, err)
	require.NoError(t, replaceInstalledApps(f.ctx, f.device, []reportedApp{{Identifier: "com.apple.Pages", Name: "Pages"}}))
	require.NoError(t, acceptAppHistorySnapshot(f.ctx, f.device, []reportedApp{{Identifier: "com.apple.Pages", Name: "Pages"}, {Identifier: "com.game", Name: "Game"}}))
	events := appHistoryEvents(t, f, f.device)
	require.Len(t, events, 1)
	require.Equal(t, "com.game", events[0].appID)
	require.Equal(t, "installed", events[0].event)
	// The periodic refresh never rewrites the teacher-requested inventory.
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM mdm_installed_apps`))
}

func TestRefreshIOSAppHistoryQueuesOncePerWindow(t *testing.T) {
	f := newAppHistoryFixture(t)
	_, err := f.pool.Exec(f.ctx, `UPDATE devices SET platform='ios',udid='UDID-1',management_ready_at=now() WHERE id=$1`, f.device)
	require.NoError(t, err)
	// A teacher-requested full list today satisfies the daily window.
	_, err = f.pool.Exec(f.ctx, `INSERT INTO mdm_commands(id,device_id,purpose,request_type,state,command_uuid,created_at) VALUES($1,$2,'ios:InstalledAppList','InstalledApplicationList','acknowledged',$3,now()-interval '1 hour')`, uuid.New(), f.device, uuid.New())
	require.NoError(t, err)
	require.NoError(t, refreshIOSAppHistory(f.ctx))
	require.Zero(t, f.count(t, `SELECT count(*) FROM mdm_commands WHERE purpose='ios:AppHistory'`))
	_, err = f.pool.Exec(f.ctx, `UPDATE mdm_commands SET created_at=now()-interval '26 hours'`)
	require.NoError(t, err)
	// NanoMDM is not reachable in tests, so the enqueue fails and is recorded
	// as a failed command, which still holds the device's slot.
	require.NoError(t, refreshIOSAppHistory(f.ctx))
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM mdm_commands WHERE purpose='ios:AppHistory'`))
	require.NoError(t, refreshIOSAppHistory(f.ctx))
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM mdm_commands WHERE purpose='ios:AppHistory'`))
}

func appHistoryRequest(t *testing.T, f incidentFixture, teacher uuid.UUID, query string) *httptest.ResponseRecorder {
	t.Helper()
	router := chi.NewRouter()
	router.Get("/api/teacher/devices/{id}/apps/history", HandleTeacherAppHistory)
	req := httptest.NewRequest("GET", "/api/teacher/devices/"+f.device.String()+"/apps/history"+query, nil).
		WithContext(context.WithValue(f.ctx, ctxTeacherKey{}, teacherCtx{ID: teacher, Role: "teacher"}))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func TestTeacherAppHistoryPagesAndChecksOwnership(t *testing.T) {
	f := newAppHistoryFixture(t)
	start := time.Now().UTC().Add(-3 * time.Hour)
	recordSnapshot(t, f, f.device, start)
	recordSnapshot(t, f, f.device, start.Add(time.Hour), appSnapshotEntry{ID: "com.a", Name: "A"}, appSnapshotEntry{ID: "com.b", Name: "B"}, appSnapshotEntry{ID: "com.c", Name: "C"})

	rec := appHistoryRequest(t, f, f.other, "")
	require.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())

	var page struct {
		Data []appHistoryRow `json:"data"`
		Meta struct {
			NextBefore     *string    `json:"next_before"`
			LastSnapshotAt *time.Time `json:"last_snapshot_at"`
		} `json:"meta"`
	}
	rec = appHistoryRequest(t, f, f.teacher, "?limit=2")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &page))
	require.Len(t, page.Data, 2)
	require.NotNil(t, page.Meta.NextBefore)
	require.NotNil(t, page.Meta.LastSnapshotAt)
	seen := []string{page.Data[0].AppID, page.Data[1].AppID}

	rec = appHistoryRequest(t, f, f.teacher, "?limit=2&before="+*page.Meta.NextBefore)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	page.Meta.NextBefore = nil
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &page))
	require.Len(t, page.Data, 1)
	require.Nil(t, page.Meta.NextBefore)
	require.NotContains(t, seen, page.Data[0].AppID)

	require.Equal(t, http.StatusBadRequest, appHistoryRequest(t, f, f.teacher, "?limit=0").Code)
	require.Equal(t, http.StatusBadRequest, appHistoryRequest(t, f, f.teacher, "?before=abc").Code)
}

func androidSnapshotRequest(t *testing.T, f incidentFixture, device uuid.UUID, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest("POST", "/api/mdm/checkin/apps", strings.NewReader(body)).WithContext(f.ctx)
	req.Header.Set("X-Device-ID", security.GenerateDeviceToken(device.String(), jwtSecret()))
	rec := httptest.NewRecorder()
	HandleAppSnapshotCheckin(rec, req)
	return rec
}

func TestAndroidAppSnapshotCheckin(t *testing.T) {
	f := newAppHistoryFixture(t)
	rec := androidSnapshotRequest(t, f, f.device, `{"apps":[{"package_name":"com.school","label":"School","first_install_time_ms":1}]}`)
	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
	installed := time.Now().UTC().Add(-time.Minute).UnixMilli()
	body, err := json.Marshal(map[string]any{"apps": []map[string]any{
		{"package_name": "com.school", "label": "School"},
		{"package_name": "com.game", "label": "Game", "first_install_time_ms": installed},
	}})
	require.NoError(t, err)
	rec = androidSnapshotRequest(t, f, f.device, string(body))
	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
	events := appHistoryEvents(t, f, f.device)
	require.Len(t, events, 1)
	require.Equal(t, "com.game", events[0].appID)
	require.Equal(t, "installed", events[0].event)
	require.Equal(t, installed, events[0].occurredAt.UnixMilli())

	require.Equal(t, http.StatusBadRequest, androidSnapshotRequest(t, f, f.device, `{"apps":[{"package_name":" bad"}]}`).Code)
	rec = androidSnapshotRequest(t, f, f.device, `{"apps":[{"package_name":"com.school","label":"School"},{"package_name":"com.game","label":"Game"},{"package_name":"com.odd","label":"Odd\nLabel "}]}`)
	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
	events = appHistoryEvents(t, f, f.device)
	require.Len(t, events, 2)
	require.Equal(t, "com.odd", events[1].name)
	require.Equal(t, http.StatusBadRequest, androidSnapshotRequest(t, f, f.device, `{"apps":[],"extra":true}`).Code)
	_, err = f.pool.Exec(f.ctx, `UPDATE devices SET platform='ios' WHERE id=$1`, f.otherDevice)
	require.NoError(t, err)
	require.Equal(t, http.StatusBadRequest, androidSnapshotRequest(t, f, f.otherDevice, `{"apps":[]}`).Code)
	_, err = f.pool.Exec(f.ctx, `UPDATE devices SET removed_at=now() WHERE id=$1`, f.device)
	require.NoError(t, err)
	require.Equal(t, http.StatusNotFound, androidSnapshotRequest(t, f, f.device, `{"apps":[]}`).Code)
}

func TestCleanupAppHistoryDropsExpiredEvents(t *testing.T) {
	f := newAppHistoryFixture(t)
	_, err := f.pool.Exec(f.ctx, `INSERT INTO device_app_events(device_id,app_id,name,event,detected_at) VALUES($1,'old','Old','installed',now()-interval '91 days'),($1,'new','New','installed',now())`, f.device)
	require.NoError(t, err)
	require.NoError(t, CleanupAppHistory(f.ctx, time.Now()))
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM device_app_events`))
}
