//go:build integration

package api

import (
	"context"
	"core/internal/db"
	"encoding/json"
	"fmt"
	"github.com/jackc/pgx/v5"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

type realtimeQueryCounter struct{ count atomic.Int64 }

func (c *realtimeQueryCounter) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	c.count.Add(1)
	return ctx
}
func (c *realtimeQueryCounter) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

type realtimeMeasurement struct {
	AuthenticationQueries int64  `json:"experiment_auth_queries,omitempty"`
	DeliveryQueries       int64  `json:"experiment_delivery_privacy_queries,omitempty"`
	Devices               int    `json:"devices"`
	Mode                  string `json:"mode"`
	View                  string `json:"view"`
	RawFrames             int    `json:"raw_frames"`
	RawBytes              int    `json:"raw_bytes"`
	RawRows               int    `json:"raw_rows"`
	ControlFrames         int    `json:"control_frames"`
	ControlBytes          int    `json:"control_bytes"`
	Resyncs               int    `json:"resyncs"`
	ForeignRows           int    `json:"foreign_rows"`
	PeakEvents            int    `json:"peak_queued_events"`
	PeakBytes             int    `json:"peak_queued_bytes"`
	PeakState             int    `json:"peak_state_entries"`
}

// Baseline is the retained individual-message legacy delivery path. The same
// authenticated users, source events and pacing are replayed for negotiated v2.
// These are local fixture measurements, not production latency estimates.
func measureRealtimePostgres(t *testing.T, pool *pgxpool.Pool) {
	ctx := context.Background()
	var reports []realtimeMeasurement
	for _, size := range []int{10, 100, 500} {
		t.Run(fmt.Sprintf("realtime_fixture_%d_devices", size), func(t *testing.T) {
			teacher, student, otherTeacher, otherStudent, otherDevice := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
			for _, id := range []uuid.UUID{teacher, otherTeacher} {
				_, err := pool.Exec(ctx, `INSERT INTO users(id,password_hash,role) VALUES($1,'fixture','teacher')`, id)
				require.NoError(t, err)
			}
			for _, pair := range [][2]uuid.UUID{{student, teacher}, {otherStudent, otherTeacher}} {
				_, err := pool.Exec(ctx, `INSERT INTO users(id,password_hash,role,created_by) VALUES($1,'fixture','student',$2)`, pair[0], pair[1])
				require.NoError(t, err)
			}
			devices := make([]uuid.UUID, size)
			public := make([]string, size)
			for i := range devices {
				devices[i] = uuid.New()
				var ref uuid.UUID
				require.NoError(t, pool.QueryRow(ctx, `INSERT INTO devices(id,student_id,udid,platform) VALUES($1,$2,$3,'android') RETURNING panel_ref`, devices[i], student, "measure-"+devices[i].String()).Scan(&ref))
				public[i] = "dvc_" + strings.ReplaceAll(ref.String(), "-", "")
			}
			_, err := pool.Exec(ctx, `INSERT INTO devices(id,student_id,udid,platform) VALUES($1,$2,$3,'android')`, otherDevice, otherStudent, "measure-"+otherDevice.String())
			require.NoError(t, err)
			for _, mode := range []string{"legacy", "v2"} {
				oldDB := db.Pool
				config := pool.Config().Copy()
				queries := &realtimeQueryCounter{}
				config.ConnConfig.Tracer = queries
				measuredPool, err := pgxpool.NewWithConfig(ctx, config)
				require.NoError(t, err)
				db.Pool = &db.ScopedPool{Pool: measuredPool}
				old := GlobalHub
				GlobalHub = NewHub()
				server := httptest.NewServer(http.HandlerFunc(HandleWebSocket))
				type viewer struct {
					conn *websocket.Conn
					mu   sync.Mutex
					m    realtimeMeasurement
					done chan struct{}
				}
				var viewers []*viewer
				for _, name := range []string{"workspace_tab_1", "workspace_tab_2", "one_device", "non_dns", "hidden", "other_teacher"} {
					owner := teacher
					if name == "other_teacher" {
						owner = otherTeacher
					}
					token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{"sub": owner.String(), "ver": 0, "exp": time.Now().Add(time.Minute).Unix()}).SignedString([]byte(jwtSecret()))
					require.NoError(t, err)
					conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
					require.NoError(t, err)
					auth := map[string]any{"type": "auth", "token": token}
					if mode == "v2" {
						auth["protocol_version"] = 2
					}
					require.NoError(t, conn.WriteJSON(auth))
					var ack map[string]any
					require.NoError(t, conn.ReadJSON(&ack))
					require.Equal(t, "auth_ok", ack["type"])
					if mode == "v2" {
						descriptors := []wsSubscription{}
						switch name {
						case "workspace_tab_1", "workspace_tab_2", "other_teacher":
							descriptors = []wsSubscription{{Topic: "dns_log", Scope: wsScope{Authorized: true}}, {Topic: "dns_statistics", Scope: wsScope{Authorized: true}}}
						case "one_device":
							descriptors = []wsSubscription{{Topic: "dns_log", Scope: wsScope{Device: public[0]}}, {Topic: "dns_statistics", Scope: wsScope{Device: public[0]}}}
						case "non_dns":
							descriptors = []wsSubscription{{Topic: "operation_updated", Scope: wsScope{Authorized: true}}}
						}
						require.NoError(t, conn.WriteJSON(wsReplacement{Type: "subscriptions_set", Generation: 1, Subscriptions: descriptors}))
						require.NoError(t, conn.ReadJSON(&ack))
						require.Equal(t, "subscriptions_ack", ack["type"])
					}
					v := &viewer{conn: conn, m: realtimeMeasurement{Devices: size, Mode: mode, View: name}, done: make(chan struct{})}
					viewers = append(viewers, v)
					go func() {
						defer close(v.done)
						for {
							_, raw, err := conn.ReadMessage()
							if err != nil {
								return
							}
							var frame struct {
								Type string          `json:"type"`
								Data json.RawMessage `json:"data"`
							}
							if json.Unmarshal(raw, &frame) != nil {
								continue
							}
							v.mu.Lock()
							if frame.Type == "dns_log" || frame.Type == "dns_logs_batch" {
								v.m.RawFrames++
								v.m.RawBytes += len(raw)
								var rows []map[string]any
								if frame.Type == "dns_log" {
									var row map[string]any
									json.Unmarshal(frame.Data, &row)
									rows = append(rows, row)
								} else {
									json.Unmarshal(frame.Data, &rows)
								}
								v.m.RawRows += len(rows)
								for _, row := range rows {
									if name == "one_device" && row["device_id"] != public[0] {
										v.m.ForeignRows++
									}
								}
							} else {
								v.m.ControlFrames++
								v.m.ControlBytes += len(raw)
								if frame.Type == "resync_required" {
									v.m.Resyncs++
								}
							}
							v.mu.Unlock()
						}
					}()
				}
				sample := func() {
					GlobalHub.mu.RLock()
					clients := append([]*Client(nil), GlobalHub.clients[teacher.String()]...)
					GlobalHub.mu.RUnlock()
					for i, c := range clients {
						if c.v2 == nil {
							continue
						}
						c.v2.mu.Lock()
						v := viewers[i]
						v.mu.Lock()
						v.m.PeakEvents = max(v.m.PeakEvents, len(c.v2.telemetry))
						v.m.PeakBytes = max(v.m.PeakBytes, c.v2.telemetryBytes)
						v.m.PeakState = max(v.m.PeakState, len(c.v2.state))
						v.mu.Unlock()
						c.v2.mu.Unlock()
					}
				}
				publish := func(owner, student, device uuid.UUID, id int) {
					GlobalHub.Broadcast(owner.String(), MustMarshal(map[string]any{"type": "dns_log", "data": map[string]any{"id": id, "device_id": device.String(), "student_id": student.String(), "domain": "fixture.example", "timestamp": "2026-09-22T12:00:00Z", "blocked": false}}))
				}
				authenticationQueries := queries.count.Swap(0)
				for i, device := range devices {
					publish(teacher, student, device, i+1)
					if i%10 == 0 {
						publish(otherTeacher, otherStudent, otherDevice, 10000+i)
					}
					sample()
					time.Sleep(10 * time.Millisecond)
				}
				time.Sleep(1250 * time.Millisecond) // Includes the trailing scope invalidation.
				deliveryQueries := queries.count.Load()
				for index, v := range viewers {
					v.mu.Lock()
					m := v.m
					if index == 0 {
						m.AuthenticationQueries = authenticationQueries
						m.DeliveryQueries = deliveryQueries
					}
					v.mu.Unlock()
					if mode == "v2" {
						require.Zero(t, m.ForeignRows)
						require.LessOrEqual(t, m.PeakEvents, wsTelemetryLimit)
						require.LessOrEqual(t, m.PeakBytes, wsTelemetryBytes)
						require.LessOrEqual(t, m.PeakState, 1)
						if m.View == "non_dns" || m.View == "hidden" {
							require.Zero(t, m.RawRows)
						}
						if m.View == "one_device" {
							require.Equal(t, 1, m.RawRows)
						}
						if strings.HasPrefix(m.View, "workspace") {
							require.Equal(t, size, m.RawRows)
							require.LessOrEqual(t, m.ControlFrames, (size+99)/100+2)
						}
					}
					reports = append(reports, m)
				}
				if mode == "v2" && size == 500 {
					gate, err := pool.Acquire(ctx)
					require.NoError(t, err)
					_, err = gate.Exec(ctx, `SELECT pg_advisory_lock(hashtextextended($1,0))`, "vidi-teacher-ownership:"+teacher.String())
					require.NoError(t, err)
					for i := 0; i < 1000; i++ {
						publish(teacher, student, devices[i%size], 20000+i)
						sample()
					}
					_, err = gate.Exec(ctx, `SELECT pg_advisory_unlock(hashtextextended($1,0))`, "vidi-teacher-ownership:"+teacher.String())
					require.NoError(t, err)
					gate.Release()
					time.Sleep(1500 * time.Millisecond)
					for _, v := range viewers[:2] {
						v.mu.Lock()
						m := v.m
						v.mu.Unlock()
						require.Greater(t, m.Resyncs, 0)
						require.LessOrEqual(t, m.PeakEvents, 128)
						require.LessOrEqual(t, m.PeakBytes, 128*1024)
						require.LessOrEqual(t, m.PeakState, 1)
						m.View += "_including_overflow_burst"
						reports = append(reports, m)
					}
				}
				for _, v := range viewers {
					v.conn.Close()
					<-v.done
				}
				server.Close()
				require.Eventually(t, func() bool { GlobalHub.mu.RLock(); defer GlobalHub.mu.RUnlock(); return len(GlobalHub.clients) == 0 }, time.Second, 10*time.Millisecond)
				measuredPool.Close()
				db.Pool = oldDB
				GlobalHub = old
			}
		})
	}
	raw, err := json.MarshalIndent(reports, "", "  ")
	require.NoError(t, err)
	t.Logf("REALTIME_FIXTURE_MEASUREMENTS %s", raw)
	if path := os.Getenv("VIDI_REALTIME_MEASUREMENTS"); path != "" {
		require.NoError(t, os.WriteFile(path, append(raw, '\n'), 0600))
	}
}
