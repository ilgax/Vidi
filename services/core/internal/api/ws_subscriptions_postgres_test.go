//go:build integration

package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"core/internal/db"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
)

func TestWSSubscriptionsPostgresMixedOwnersAndTransferAtWrite(t *testing.T) {
	f := newIncidentFixture(t)
	_, err := f.pool.Exec(f.ctx, `ALTER TABLE devices ADD panel_ref uuid NOT NULL DEFAULT gen_random_uuid()`)
	require.NoError(t, err)
	old := db.Pool
	db.Pool = &db.ScopedPool{Pool: f.pool}
	defer func() { db.Pool = old }()
	errors := make(chan error, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, e := upgrader.Upgrade(w, r, nil)
		if e != nil {
			errors <- e
			return
		}
		defer func() { _ = conn.Close() }()
		c := &Client{TeacherID: f.teacher.String(), Conn: conn, v2: newWSV2()}
		c.v2.generation = 1
		c.v2.subscriptions = []resolvedSubscription{{wsSubscription: wsSubscription{Topic: "dns_log", Scope: wsScope{Authorized: true}}}}
		event := func(id uuid.UUID) queuedWS {
			return queuedWS{generation: 1, body: MustMarshal(map[string]any{"type": "dns_log", "data": map[string]any{"id": 1, "device_id": id, "domain": "fixture.test", "queried_at": time.Now().UTC(), "blocked": false, "command_uuid": "private-correlation", "enrollment_id": "private-enrollment"}})}
		}
		if e = c.writeV2([]queuedWS{event(f.device), event(f.otherDevice)}, true); e != nil {
			errors <- e
			return
		}
		queued := event(f.device)
		// Ownership changes after enqueue. The subsequent write must drop that row.
		if _, e = f.pool.Exec(f.ctx, `UPDATE users SET created_by=$1 WHERE id=$2`, f.other, f.student); e != nil {
			errors <- e
			return
		}
		if e = c.writeV2([]queuedWS{queued}, true); e != nil {
			errors <- e
			return
		}
		errors <- c.writeV2([]queuedWS{{control: true, body: MustMarshal(map[string]any{"type": "resync_required", "data": map[string]any{"reason": "fixture_done"}})}}, false)
	}))
	defer server.Close()
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(5*time.Second)))
	_, body, err := conn.ReadMessage()
	require.NoError(t, err)
	require.Contains(t, string(body), "dns_logs_batch")
	require.Contains(t, string(body), "dvc_")
	require.NotContains(t, string(body), f.device.String())
	require.NotContains(t, string(body), f.otherDevice.String())
	require.NotContains(t, string(body), "private-")
	_, body, err = conn.ReadMessage()
	require.NoError(t, err)
	require.Contains(t, string(body), "fixture_done")
	require.NoError(t, <-errors)
}
func TestWSSubscriptionsPostgresReferencesAndIncidentBoundary(t *testing.T) {
	f := newIncidentFixture(t)
	_, err := f.pool.Exec(f.ctx, `ALTER TABLE devices ADD panel_ref uuid NOT NULL DEFAULT gen_random_uuid()`)
	require.NoError(t, err)
	old := db.Pool
	db.Pool = f.pool
	defer func() { db.Pool = old }()
	var panel uuid.UUID
	require.NoError(t, f.pool.QueryRow(f.ctx, `SELECT panel_ref FROM devices WHERE id=$1`, f.device).Scan(&panel))
	c := &Client{TeacherID: f.teacher.String(), v2: newWSV2()}
	replace := func(g uint64, scope wsScope) {
		c.replaceSubscriptions(MustMarshal(wsReplacement{Type: "subscriptions_set", Generation: g, Subscriptions: []wsSubscription{{Topic: "dns_log", Scope: scope}}}))
	}
	replace(1, wsScope{Device: "dvc_" + strings.ReplaceAll(panel.String(), "-", "")})
	require.Equal(t, uint64(1), c.v2.generation)
	require.Equal(t, f.device.String(), c.v2.subscriptions[0].device)
	replace(2, wsScope{Device: f.device.String()})
	require.Equal(t, uint64(1), c.v2.generation, "teacher raw IDs are rejected")
	replace(3, wsScope{Student: f.otherStudent.String()})
	require.Equal(t, uint64(1), c.v2.generation, "foreign scope cannot replace authorized set")
	replace(4, wsScope{Student: f.student.String()})
	require.Equal(t, uint64(4), c.v2.generation)
	// A safe routing device must never bypass stricter incident audience checks.
	incident := f.observe(t, IncidentObservation{Type: "vpn_offline", DeviceID: &f.device, StudentID: &f.student, At: time.Now().UTC(), Impacted: true})
	_, err = f.pool.Exec(f.ctx, `UPDATE incidents SET audience='dev',teacher_severity=NULL,dev_severity='warning' WHERE id=$1`, incident)
	require.NoError(t, err)
	message := MustMarshal(map[string]any{"type": "incident_updated", "data": map[string]any{"id": incident, "device_id": f.device}})
	require.False(t, websocketMessageOwned(f.ctx, f.teacher, message))
	require.False(t, websocketMessageOwned(f.ctx, f.teacher, MustMarshal(map[string]any{"type": "future_event", "data": map[string]any{"device_id": f.device}})))
	require.False(t, websocketMessageOwned(f.ctx, f.teacher, MustMarshal(map[string]any{"type": "student_transferred", "data": map[string]any{"student_id": f.student, "transfer_id": uuid.New(), "student": map[string]string{"name": "private"}}})))
}
