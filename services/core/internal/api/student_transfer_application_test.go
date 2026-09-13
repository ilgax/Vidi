//go:build integration

package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"core/internal/db"
	"core/internal/security"

	"github.com/go-chi/chi/v5"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

// The Admin PostgreSQL test owns this disposable schema and performs actual
// transfers/purges between probe invocations. No transfer SQL is duplicated here.
type studentTransferApplicationFixture struct {
	Schema, Phase, Platform, SourceRole  string
	Student, Device, Source, Destination uuid.UUID
	Packages                             []string
	Revision                             int64
	FreshToken                           string
}

func TestStudentTransferApplicationProbe(t *testing.T) {
	raw := os.Getenv("VIDI_TRANSFER_PROBE")
	if raw == "" {
		t.Skip("Run from Admin's cross-service transfer acceptance test")
	}
	var fixture studentTransferApplicationFixture
	require.NoError(t, json.Unmarshal([]byte(raw), &fixture))
	require.Regexp(t, regexp.MustCompile(`^teacher_lifecycle_[a-f0-9]{32}$`), fixture.Schema)
	config, err := pgxpool.ParseConfig(os.Getenv("VIDI_TEST_POSTGRES_URL"))
	require.NoError(t, err)
	config.ConnConfig.RuntimeParams["search_path"] = fixture.Schema
	config.ConnConfig.RuntimeParams["application_name"] = fixture.Schema
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	pool, err := pgxpool.NewWithConfig(ctx, config)
	require.NoError(t, err)
	defer pool.Close()
	previousPool, previousHub := db.Pool, GlobalHub
	db.Pool, GlobalHub = pool, NewHub()
	t.Cleanup(func() { db.Pool, GlobalHub = previousPool, previousHub })
	t.Setenv("SECRET_KEY", "cross-service-transfer-test-only")
	t.Setenv("SCHOOL_TIMEZONE", "Europe/Istanbul")
	t.Setenv("MDM_PROFILE_SIGNING_REQUIRED", "false")
	ctx = withDBPool(ctx, pool)
	if fixture.Phase == "race" {
		transferEnrollmentProbe(t, ctx, pool, config, fixture)
		return
	}
	policy, err := appBlockPolicyForDevice(ctx, fixture.Device)
	require.NoError(t, err)
	require.Equal(t, fixture.Revision, policy.Revision)
	require.Equal(t, fixture.Platform, policy.Platform)
	packages := []string{}
	for _, app := range policy.Apps {
		if app.AlwaysBlock {
			packages = append(packages, app.PackageName)
		}
	}
	slices.Sort(packages)
	slices.Sort(fixture.Packages)
	require.Equal(t, fixture.Packages, packages)
	if fixture.Platform == "android" {
		request := httptest.NewRequest(http.MethodPost, "/api/checkin", strings.NewReader(`{}`)).WithContext(ctx)
		request.RemoteAddr = "127.0.0.1:1234"
		request.Header.Set("X-Device-ID", security.GenerateDeviceToken(fixture.Device.String(), jwtSecret()))
		response := httptest.NewRecorder()
		HandleCheckin(response, request)
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		var body struct {
			Data struct {
				Policy AppBlockPolicy `json:"app_block_policy"`
				Status string         `json:"enrollment_status"`
			}
		}
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
		require.Equal(t, "enrolled", body.Data.Status)
		require.Equal(t, *policy, body.Data.Policy, "Existing signed device identity receives the changed policy")
	} else {
		apps, fingerprint, err := compliancePolicy(ctx, fixture.Device, time.Now())
		require.NoError(t, err)
		require.Len(t, fingerprint, 64)
		actual := []string{}
		for name := range apps {
			actual = append(actual, name)
		}
		slices.Sort(actual)
		require.Equal(t, fixture.Packages, actual, "iOS compliance uses the transferred owner's policy")
	}
	for _, actor := range []uuid.UUID{fixture.Source, fixture.Destination} {
		token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{"sub": actor.String(), "ver": 0, "exp": time.Now().Add(time.Minute).Unix()}).SignedString([]byte(jwtSecret()))
		require.NoError(t, err)
		request := httptest.NewRequest(http.MethodGet, "/api/teacher/app-blocking?device_id="+fixture.Device.String()+"&platform="+fixture.Platform, nil).WithContext(ctx)
		request.Header.Set("Authorization", "Bearer "+token)
		response := httptest.NewRecorder()
		RequireTeacher(http.HandlerFunc(HandleTeacherListAppBlocking)).ServeHTTP(response, request)
		expected := http.StatusOK
		if fixture.Phase == "before" && actor == fixture.Destination || fixture.Phase != "before" && actor == fixture.Source && fixture.SourceRole != "dev" {
			expected = http.StatusForbidden
		}
		if fixture.Phase == "purged" && actor == fixture.Source {
			expected = http.StatusUnauthorized
		}
		require.Equal(t, expected, response.Code, response.Body.String())
	}
	message := MustMarshal(map[string]any{"type": "dns_log", "data": map[string]any{"device_id": fixture.Device}})
	require.Equal(t, fixture.Phase == "before" || fixture.SourceRole == "dev", websocketMessageOwned(ctx, fixture.Source, message))
	require.Equal(t, fixture.Phase != "before", websocketMessageOwned(ctx, fixture.Destination, message))
	if fixture.Phase == "before" {
		for _, actor := range []uuid.UUID{fixture.Source, fixture.Destination} {
			_, err := pool.Exec(ctx, "INSERT INTO user_fcm_tokens(user_id,token) VALUES($1,$2)", actor, "transfer-fixture-"+actor.String())
			require.NoError(t, err)
		}
	}
	// Queue under the old owner before transfer, then queue the current owner
	// afterward. Only the provider transport is replaced with a local recorder.
	require.NoError(t, queueIncidentPush(ctx, pool, Incident{ID: fixture.Device, StudentID: &fixture.Student, Confirmed: true, Version: 1}, IncidentType{Audience: "teacher", Push: true}, "created"))
	if fixture.Phase == "before" {
		if fixture.Platform == "android" && fixture.SourceRole == "teacher" {
			_, created, err := createAccess(ctx, fixture.Device, appAccessInput{PackageName: "com.fixture.source", Reason: "schoolwork", Duration: "30m"})
			require.NoError(t, err)
			require.True(t, created, "Seed a real pending approval before Admin transfers ownership")
		}
		var queued int
		require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM incident_deliveries WHERE user_id=$1 AND incident_id=$2 AND completed_at IS NULL", fixture.Source, fixture.Device).Scan(&queued))
		require.Equal(t, 1, queued, "Old-owner notification must be queued before transfer")
		return
	}
	sent := []string{}
	require.NoError(t, dispatchIncidentPushes(ctx, func(_ context.Context, _ string, _ string, _ string, data map[string]string, _ string) error {
		sent = append(sent, data["recipient_user_id"])
		return nil
	}))
	if fixture.Phase == "transferred" {
		require.Equal(t, []string{fixture.Destination.String()}, sent)
		var outcome string
		require.NoError(t, pool.QueryRow(ctx, "SELECT outcome FROM incident_deliveries WHERE user_id=$1 AND incident_id=$2", fixture.Source, fixture.Device).Scan(&outcome))
		require.Equal(t, "no_recipient", outcome)
	} else {
		require.Empty(t, sent, "Previously settled notifications are not replayed after source purge")
	}
	require.NoError(t, ReconcileStudentTransfers(ctx))
	require.NoError(t, ReconcileStudentTransfers(ctx))
	if fixture.Platform == "android" && fixture.SourceRole == "teacher" {
		var resolved int
		require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM app_access_requests r JOIN incidents i ON i.id=r.incident_id WHERE r.student_id=$1 AND r.status='cancelled' AND i.resolved_at IS NOT NULL`, fixture.Student).Scan(&resolved))
		require.Equal(t, 1, resolved, "Admin transfer cancellation must complete its Core incident lifecycle")
	}
	var pending int
	require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM student_transfers WHERE reconciled_at IS NULL").Scan(&pending))
	require.Zero(t, pending)
	transferEnrollmentProbe(t, ctx, pool, config, fixture)
}

func transferEnrollmentProbe(t *testing.T, ctx context.Context, pool *pgxpool.Pool, config *pgxpool.Config, fixture studentTransferApplicationFixture) {
	t.Helper()
	if fixture.Platform == "android" {
		for token, expected := range map[string]int{"test": http.StatusConflict, fixture.FreshToken: http.StatusCreated} {
			if token == "" {
				continue
			}
			body, err := json.Marshal(map[string]string{"token": token, "udid": "fresh-" + fixture.Phase, "platform": "android"})
			require.NoError(t, err)
			response := httptest.NewRecorder()
			HandleEnroll(response, httptest.NewRequest(http.MethodPost, "/api/enroll", strings.NewReader(string(body))).WithContext(ctx))
			require.Equal(t, expected, response.Code, response.Body.String())
		}
	} else {
		// Use a separate real PostgreSQL schema for NanoMDM's certificate read.
		// The certificate represents an identity already accepted by NanoMDM;
		// no physical device or APNs connection participates in this local test.
		nanoSchema := fixture.Schema + "_nanomdm"
		_, err := pool.Exec(ctx, "CREATE SCHEMA "+nanoSchema)
		require.NoError(t, err)
		defer func() {
			_, dropErr := pool.Exec(context.Background(), "DROP SCHEMA "+nanoSchema+" CASCADE")
			require.NoError(t, dropErr)
		}()
		nanoConfig := config.Copy()
		nanoConfig.ConnConfig.RuntimeParams["search_path"] = nanoSchema
		nano, err := pgxpool.NewWithConfig(ctx, nanoConfig)
		require.NoError(t, err)
		defer nano.Close()
		_, err = nano.Exec(ctx, "CREATE TABLE devices(id text PRIMARY KEY,identity_cert text NOT NULL)")
		require.NoError(t, err)
		previousNano := db.NanoMDMPool
		db.NanoMDMPool = nano
		defer func() { db.NanoMDMPool = previousNano }()
		oldTopic := mdmPushTopic
		mdmPushTopic = "com.apple.mgmt.fixture"
		t.Cleanup(func() { mdmPushTopic = oldTopic })
		// Profile issuance is exercised with a fixture identity payload. This
		// does not establish certificate validity or physical NanoMDM enrollment.
		for token, expected := range map[string]int{"test": http.StatusGone, fixture.FreshToken: http.StatusOK} {
			if token == "" {
				continue
			}
			response := httptest.NewRecorder()
			router := chi.NewRouter()
			router.Get("/profile/{token}", HandleMdmProfile)
			if fixture.Phase != "race" {
				router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/profile/"+token, nil).WithContext(ctx))
				require.Equal(t, expected, response.Code, response.Body.String())
			}
			var preDevice uuid.UUID
			require.NoError(t, pool.QueryRow(ctx, "SELECT pre_device_id FROM enrollment_tokens WHERE token=$1", token).Scan(&preDevice))
			udid := "nano-" + preDevice.String()
			_, err = nano.Exec(ctx, "INSERT INTO devices(id,identity_cert) VALUES($1,$2)", udid, identityCertFor(t, preDevice))
			require.NoError(t, err)
			err = handleAuthenticate(ctx, udid)
			if token == "test" {
				require.Error(t, err, "A previously reserved profile must lose enrollment authority at transfer")
			} else {
				require.NoError(t, err)
				var enrolledStudent uuid.UUID
				require.NoError(t, pool.QueryRow(ctx, "SELECT student_id FROM devices WHERE id=$1", preDevice).Scan(&enrolledStudent))
				require.Equal(t, fixture.Student, enrolledStudent)
				require.Error(t, handleAuthenticate(ctx, udid), "Successful enrollment consumes the reservation once")
			}
		}
	}
}
