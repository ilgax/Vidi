//go:build integration

package api

// This fixture is launched only by the existing rendered-proxy browser harness.
// It runs production handlers and the real migration chain on a test-owned DB;
// only the OS result and unrelated Admin endpoints are controlled fixtures.
import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"core/internal/db"
)

func TestDeviceOperationsBrowserFixture(t *testing.T) {
	dsn, state := os.Getenv("VIDI_BROWSER_DATABASE"), os.Getenv("VIDI_CSP_STATE")
	if dsn == "" || state == "" {
		t.Skip("rendered-proxy fixture only")
	}
	ensureTestSecret(t)
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	require.NoError(t, err)
	defer pool.Close()
	db.Pool = &db.ScopedPool{Pool: pool}
	require.NoError(t, db.MigrateSchema(ctx))
	t.Setenv("DATABASE_URL", dsn)
	t.Setenv("WS_ALLOWED_ORIGINS", "https://canonical.test,https://panel.test")
	t.Setenv("CORS_ORIGINS", "https://canonical.test,https://panel.test")
	teacher, student, device := uuid.New(), uuid.New(), uuid.New()
	otherTeacher, developer := uuid.New(), uuid.New()
	enrollment := "browser-fixture-" + device.String()
	_, err = pool.Exec(ctx, `INSERT INTO users(id,password_hash,role,name) VALUES($1,'fixture','teacher','Other Test'),($2,'fixture','dev','Developer Test')`, otherTeacher, developer)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO users(id,password_hash,role,name) VALUES($1,'fixture','teacher','Test')`, teacher)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO users(id,password_hash,role,name,created_by) VALUES($1,'fixture','student','Browser Student',$2)`, student, teacher)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO devices(id,student_id,udid,platform,ios_enrollment_generation,model) VALUES($1,$2,$3,'ios',$4,'Browser iPad')`, device, student, enrollment, uuid.New())
	require.NoError(t, err)
	require.NoError(t, replaceInstalledApps(ctx, device, []reportedApp{{Identifier: "test.cached", Name: "Cached Fixture App", Version: "1"}}))
	var ref uuid.UUID
	require.NoError(t, pool.QueryRow(ctx, `SELECT panel_ref FROM devices WHERE id=$1`, device).Scan(&ref))
	signToken := func(actor uuid.UUID, version int, lifetime time.Duration) string {
		token, signErr := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{"sub": actor.String(), "ver": version, "exp": time.Now().Add(lifetime).Unix()}).SignedString([]byte(jwtSecret()))
		require.NoError(t, signErr)
		return token
	}
	fixture, _ := json.Marshal(map[string]string{
		"device": "dvc_" + strings.ReplaceAll(ref.String(), "-", ""), "teacher": teacher.String(),
		"token": signToken(teacher, 0, time.Hour), "rotatedToken": signToken(teacher, 0, 2*time.Hour),
		"otherToken": signToken(otherTeacher, 0, time.Hour), "developerToken": signToken(developer, 0, time.Hour),
		"otherTeacher": otherTeacher.String(), "developer": developer.String(), "staleToken": signToken(teacher, 1, time.Hour),
	})
	// Local fixture credentials stay in the test-owned mount, never stdout/logs.
	require.NoError(t, os.WriteFile(filepath.Join(state, "operations.json"), fixture, 0600))
	GlobalHub = NewHub()
	go operationNotificationSession(ctx)
	router := chi.NewRouter()
	router.Get("/api/ws", HandleWebSocket)
	router.Group(func(r chi.Router) {
		r.Use(RequireTeacher)
		r.Get("/api/teacher/operations/lookup", HandleTeacherOperationLookup)
		r.Get("/api/teacher/operations/{operation_id}", HandleTeacherGetOperation)
		r.Get("/api/teacher/devices/{id}/operations", HandleTeacherDeviceOperations)
		r.Get("/api/teacher/devices/{id}", HandleTeacherGetDevice)
		r.Get("/api/teacher/devices", HandleTeacherListDevices)
		r.Get("/api/teacher/devices/{id}/ios/apps", HandleTeacherListIOSApps)
		r.Post("/api/teacher/devices/{id}/ios/apps/refresh", HandleTeacherRefreshIOSApps)
		r.Get("/api/teacher/devices/{id}/ios/compliance", HandleIOSCompliance)
		r.Get("/api/teacher/devices/{id}/ios/profile-integrity", HandleIOSProfileIntegrity)
		r.Get("/api/teacher/devices/{id}/ios/profile-repair-setting", HandleIOSProfileRepairSetting)
		r.Get("/api/teacher/devices/{id}/ios/remediation-setting", HandleIOSAppRemediationSetting)
	})
	upstream, _ := url.Parse("http://127.0.0.1:8000")
	fallback := httputil.NewSingleHostReverseProxy(upstream)
	router.NotFound(fallback.ServeHTTP)
	var logMu sync.Mutex
	record := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var control map[string]string
		if raw, err := os.ReadFile(filepath.Join(state, "control.json")); err == nil {
			_ = json.Unmarshal(raw, &control)
		}
		if control["operations"] != "on" {
			fallback.ServeHTTP(w, r)
			return
		}
		entry, _ := json.Marshal(map[string]any{"time": time.Now().UnixMilli(), "service": "api", "method": r.Method, "path": r.URL.Path, "origin": r.Header.Get("Origin"), "idempotency": r.Header.Get("Idempotency-Key") != ""})
		logMu.Lock()
		f, e := os.OpenFile(filepath.Join(state, "requests.jsonl"), os.O_APPEND|os.O_WRONLY, 0600)
		if e == nil {
			_, _ = f.Write(append(entry, '\n'))
			_ = f.Close()
		}
		logMu.Unlock()
		router.ServeHTTP(w, r)
	})
	go func() {
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		for range ticker.C {
			raw, e := os.ReadFile(filepath.Join(state, "control.json"))
			if e != nil {
				continue
			}
			var control map[string]string
			if json.Unmarshal(raw, &control) != nil || control["inventory"] != "complete" {
				continue
			}
			rows, e := pool.Query(ctx, `SELECT command_uuid FROM mdm_commands WHERE device_id=$1 AND purpose=$2 AND state=ANY($3::text[])`, device, CommandPurposeInstalledAppList, cmdPendingStates())
			if e != nil {
				continue
			}
			var commands []uuid.UUID
			for rows.Next() {
				var id uuid.UUID
				if rows.Scan(&id) == nil {
					commands = append(commands, id)
				}
			}
			rows.Close()
			for _, id := range commands {
				_ = acceptOperationInventory(ctx, mdmCommandRow{CommandUUID: id, DeviceID: device, EnrollmentID: enrollment, RequestType: "InstalledApplicationList", Purpose: CommandPurposeInstalledAppList}, commandReport{InstalledApps: []reportedApp{}, InstalledAppsPresent: true})
			}
		}
	}()
	require.NoError(t, http.ListenAndServe(":8002", CORS(record)))
}
