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

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"
)

func TestWSSubscriptionsValidation(t *testing.T) {
	for _, body := range []string{
		`{"type":"subscriptions_set","generation":1,"subscriptions":[{"topic":"dns_log","scope":{"authorized":false,"student":"fixture"}}]}`,
		`{}`, `{"type":"subscriptions_set","generation":0,"subscriptions":[]}`,
		`{"type":"subscriptions_set","generation":1,"subscriptions":null}`,
		`{"type":"subscriptions_set","generation":1,"subscriptions":[{"topic":"dns_log","scope":{}}]}`,
		`{"type":"subscriptions_set","generation":1,"subscriptions":[{"topic":"secret","scope":{"authorized":true}}]}`,
		`{"type":"subscriptions_set","generation":1,"subscriptions":[{"topic":"dns_log","scope":{"authorized":true,"device":"dvc_123"}}]}`,
		`{"type":"subscriptions_set","generation":1,"subscriptions":[],"token":"private"}`,
		strings.Repeat(" ", wsSubscriptionBytes+1),
	} {
		_, _, err := parseWSReplacement([]byte(body))
		require.Error(t, err, body)
	}
	d := wsSubscription{Topic: "dns_log", Scope: wsScope{Authorized: true}}
	body := MustMarshal(wsReplacement{Type: "subscriptions_set", Generation: 1, Subscriptions: []wsSubscription{d, d}})
	r, _, err := parseWSReplacement(body)
	require.NoError(t, err)
	require.Len(t, r.Subscriptions, 1)
	descriptors := make([]wsSubscription, 33)
	for i := range descriptors {
		descriptors[i] = d
	}
	_, _, err = parseWSReplacement(MustMarshal(wsReplacement{Type: "subscriptions_set", Generation: 1, Subscriptions: descriptors}))
	require.Error(t, err)
}
func TestWSSubscriptionsBoundedQueuesAndGeneration(t *testing.T) {
	c := &Client{TeacherID: uuid.NewString(), v2: newWSV2()}
	msg := MustMarshal(map[string]any{"type": "dns_log", "data": map[string]any{"device_id": uuid.NewString(), "id": 1}})
	c.enqueueV2(msg)
	require.Empty(t, c.v2.telemetry, "v2 starts without raw feeds")
	set := func(g uint64, descriptors []wsSubscription) {
		c.replaceSubscriptions(MustMarshal(wsReplacement{Type: "subscriptions_set", Generation: g, Subscriptions: descriptors}))
	}
	d := wsSubscription{Topic: "dns_log", Scope: wsScope{Authorized: true}}
	set(2, []wsSubscription{d})
	require.Equal(t, uint64(2), c.v2.generation)
	set(1, []wsSubscription{})
	require.Len(t, c.v2.subscriptions, 1)
	set(2, []wsSubscription{})
	require.Len(t, c.v2.subscriptions, 1)
	set(2, []wsSubscription{d})
	require.Len(t, c.v2.subscriptions, 1)
	for range 300 {
		c.enqueueV2(msg)
	}
	require.Len(t, c.v2.telemetry, wsTelemetryLimit)
	require.LessOrEqual(t, c.v2.telemetryBytes, wsTelemetryBytes)
	require.True(t, c.v2.needsResync)
	set(3, []wsSubscription{})
	require.Empty(t, c.v2.telemetry)
	// Burst protection runs before DB scope resolution.
	for range 20 {
		set(4, []wsSubscription{d})
	}
	require.LessOrEqual(t, len(c.v2.state), wsControlLimit)
	require.True(t, c.v2.closed)
}
func TestWSSubscriptionsHandlerNegotiation(t *testing.T) {
	t.Setenv("SECRET_KEY", "fixture-only")
	old := db.Pool
	db.Pool = &MockDB{QueryRowFunc: func(_ context.Context, _ string, _ ...any) pgx.Row {
		return &MockRow{ScanFunc: func(dest ...any) error {
			*dest[0].(*bool) = true
			if len(dest) == 3 {
				*dest[1].(*string) = "teacher"
				*dest[2].(*int) = 1
			}
			return nil
		}}
	}}
	defer func() { db.Pool = old }()
	server := httptest.NewServer(http.HandlerFunc(HandleWebSocket))
	defer server.Close()
	for _, version := range []int{0, 2, 3} {
		conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
		require.NoError(t, err)
		auth := map[string]any{"type": "auth", "token": makeJWTWithVersion(t, uuid.New(), "fixture-only", 1)}
		if version != 0 {
			auth["protocol_version"] = version
		}
		require.NoError(t, conn.WriteJSON(auth))
		require.NoError(t, conn.SetReadDeadline(time.Now().Add(time.Second)))
		var ack map[string]any
		err = conn.ReadJSON(&ack)
		if version == 3 {
			require.Error(t, err)
		} else {
			require.NoError(t, err)
			require.Equal(t, "auth_ok", ack["type"])
			if version == 2 {
				require.Equal(t, float64(2), ack["protocol_version"])
				require.NoError(t, conn.WriteJSON(wsReplacement{Type: "subscriptions_set", Generation: 1, Subscriptions: []wsSubscription{}}))
				require.NoError(t, conn.ReadJSON(&ack))
				require.Equal(t, "subscriptions_ack", ack["type"])
				body, _ := json.Marshal(ack)
				require.NotContains(t, string(body), "fixture-only")
			} else {
				require.Nil(t, ack["protocol_version"])
			}
		}
		_ = conn.Close()
	}
	// Wait for the actual handlers to unregister before restoring the shared DB.
	require.Eventually(t, func() bool { GlobalHub.mu.RLock(); defer GlobalHub.mu.RUnlock(); return len(GlobalHub.clients) == 0 }, time.Second, time.Millisecond)
}

func TestWSSubscriptionsWorkspaceStatisticsBurstCoalescesByResource(t *testing.T) {
	for _, devices := range []int{10, 100, 500} {
		c := &Client{v2: newWSV2()}
		c.v2.generation = 1
		c.v2.subscriptions = []resolvedSubscription{{wsSubscription: wsSubscription{Topic: "dns_statistics", Scope: wsScope{Authorized: true}}}}
		for i := 0; i < devices; i++ {
			c.enqueueV2(MustMarshal(map[string]any{"type": "dns_log", "data": map[string]any{"device_id": uuid.New().String(), "id": i + 1}}))
		}
		if c.v2.closed || len(c.v2.state) != 1 || len(c.v2.telemetry) != 0 {
			t.Fatalf("%d devices: state=%d telemetry=%d closed=%v", devices, len(c.v2.state), len(c.v2.telemetry), c.v2.closed)
		}
		if c.v2.state[0].statistics == nil || !c.v2.state[0].statistics.Scope.Authorized {
			t.Fatal("missing authorized resource descriptor")
		}
	}
}
