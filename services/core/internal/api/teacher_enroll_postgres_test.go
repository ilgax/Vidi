//go:build integration

package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"core/internal/db"
	"core/internal/security"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// TestEnrollPostgresHistoryPreserved exercises re-enrollment against real
// PostgreSQL. In particular, it proves that reactivation updates the existing
// device row instead of deleting it and cascading its child history.
func TestEnrollPostgresHistoryPreserved(t *testing.T) {
	dsn := os.Getenv("VIDI_TEST_POSTGRES_URL")
	if dsn == "" {
		t.Skip("VIDI_TEST_POSTGRES_URL is not set")
	}

	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect to test PostgreSQL: %v", err)
	}
	// Register pool cleanup before the schema cleanup below so the disposable
	// schema is dropped while the pool is still usable.
	t.Cleanup(pool.Close)
	if err := pool.Ping(ctx); err != nil {
		t.Fatalf("ping test PostgreSQL: %v", err)
	}
	createEnrollmentIntegrationSchema(t, ctx, pool)

	oldPool := db.Pool
	oldHub := GlobalHub
	db.Pool = pool
	GlobalHub = NewHub()
	t.Setenv("SECRET_KEY", "integration-secret")
	t.Cleanup(func() {
		db.Pool = oldPool
		GlobalHub = oldHub
	})

	teacherID := uuid.New()
	studentID := uuid.New()
	otherStudentID := uuid.New()
	insertEnrollmentIntegrationUser(t, ctx, pool, teacherID, nil)
	insertEnrollmentIntegrationUser(t, ctx, pool, studentID, &teacherID)
	insertEnrollmentIntegrationUser(t, ctx, pool, otherStudentID, &teacherID)

	oldDeviceID := uuid.New()
	oldEnrolledAt := time.Now().UTC().Add(-24 * time.Hour).Truncate(time.Microsecond)
	insertEnrollmentIntegrationDevice(t, ctx, pool, enrollmentDeviceFixture{
		id:                 oldDeviceID,
		studentID:          studentID,
		udid:               "reenroll-udid",
		status:             "removed",
		name:               "old name",
		model:              "old model",
		osVersion:          "old os",
		pushToken:          "old push",
		enrolledAt:         oldEnrolledAt,
		lastCheckin:        time.Now().UTC().Add(-2 * time.Hour),
		lastManagement:     time.Now().UTC().Add(-2 * time.Hour),
		lastDNS:            time.Now().UTC().Add(-2 * time.Hour),
		dnsResumedAt:       time.Now().UTC().Add(-2 * time.Hour),
		protectionHealth:   []byte(`{"dns_protection":"degraded"}`),
		protectionReported: time.Now().UTC().Add(-2 * time.Hour),
		integrityState:     "failed",
		integrityJSON:      []byte(`{"verdict":"old"}`),
		integrityAttempted: time.Now().UTC().Add(-2 * time.Hour),
		integritySuccess:   time.Now().UTC().Add(-3 * time.Hour),
		integrityCategory:  "old_failure",
		integrityMessage:   "old message",
		managementReadyAt:  time.Now().UTC().Add(-2 * time.Hour),
		lockedUntil:        time.Now().UTC().Add(time.Hour),
		lockMessage:        "old lock",
		lockImageURL:       "https://example.invalid/old.png",
		lockRevision:       7,
	})
	queriedAt := time.Now().UTC().Add(-90 * time.Minute).Truncate(time.Microsecond)
	if _, err := pool.Exec(ctx,
		`INSERT INTO dns_logs (id, device_id, domain, queried_at, blocked)
		 VALUES ($1, $2, $3, $4, false)`,
		int64(1), oldDeviceID, "old.example.com", queriedAt,
	); err != nil {
		t.Fatalf("insert historical DNS log: %v", err)
	}
	historicalAlertID := uuid.New()
	if _, err := pool.Exec(ctx,
		`INSERT INTO alerts (id, device_id, type, score, triggered_at, acknowledged)
		 VALUES ($1, $2, 'security_history', 8, $3, false)`,
		historicalAlertID, oldDeviceID, queriedAt,
	); err != nil {
		t.Fatalf("insert historical alert: %v", err)
	}
	removedAlertID := uuid.New()
	if _, err := pool.Exec(ctx,
		`INSERT INTO alerts (id, device_id, type, score, triggered_at, acknowledged)
		 VALUES ($1, $2, 'removed', 10, $3, false)`,
		removedAlertID, oldDeviceID, queriedAt,
	); err != nil {
		t.Fatalf("insert removed alert: %v", err)
	}
	tokenID := uuid.New()
	if _, err := pool.Exec(ctx,
		`INSERT INTO enrollment_tokens (id, token, student_id, expires_at)
		 VALUES ($1, $2, $3, $4)`,
		tokenID, "same-student-token", studentID, time.Now().UTC().Add(time.Hour),
	); err != nil {
		t.Fatalf("insert re-enrollment token: %v", err)
	}

	enrolledAt := time.Now().UTC()
	status, returnedID := performIntegrationEnrollment(t, "same-student-token", "reenroll-udid", "new name", "new model", "new os", "new push")
	if status != http.StatusCreated {
		t.Fatalf("same-student re-enrollment status = %d, body=%s", status, returnedID)
	}
	reusedID, err := security.VerifyDeviceToken(returnedID, "integration-secret", "")
	if err != nil {
		t.Fatalf("verify re-enrollment device token: %v", err)
	}
	if reusedID != oldDeviceID {
		t.Fatalf("re-enrollment returned device %s, want reused %s", reusedID, oldDeviceID)
	}

	var (
		statusValue, name, model, osVersion, pushToken         string
		enrolledValue                                          time.Time
		removedAt                                              *time.Time
		lastCheckin, lastManagement, lastDNS, dnsResumedAt     *time.Time
		protectionHealth, protectionReported, integrityState   []byte
		integrityJSON                                          []byte
		integrityAttempted, integritySuccess, lockedUntil      *time.Time
		integrityCategory, integrityMessage, managementReadyAt *string
		lockMessage, lockImageURL                              *string
		lockRevision                                           int64
		studentValue                                           uuid.UUID
		platform                                               string
	)
	if err := pool.QueryRow(ctx, `
		SELECT student_id, platform, status, removed_at, name, model, os_version, push_token,
		       enrolled_at, last_checkin, last_management_checkin, last_dns_at,
		       dns_monitoring_resumed_at, protection_health,
		       protection_health_reported_at, integrity_state,
		       integrity_verdict_json, integrity_last_attempted_at,
		       integrity_last_success_at, integrity_last_error_category,
		       integrity_last_error_message, management_ready_at, locked_until,
		       lock_message, lock_image_url, lock_revision
		FROM devices WHERE id = $1`, oldDeviceID).Scan(
		&studentValue, &platform, &statusValue, &removedAt, &name, &model, &osVersion, &pushToken,
		&enrolledValue, &lastCheckin, &lastManagement, &lastDNS, &dnsResumedAt,
		&protectionHealth, &protectionReported, &integrityState, &integrityJSON, &integrityAttempted,
		&integritySuccess, &integrityCategory, &integrityMessage, &managementReadyAt,
		&lockedUntil, &lockMessage, &lockImageURL, &lockRevision,
	); err != nil {
		t.Fatalf("read reactivated device: %v", err)
	}
	if studentValue != studentID || platform != "android" || statusValue != "active" || removedAt != nil || name != "new name" || model != "new model" || osVersion != "new os" || pushToken != "new push" {
		t.Fatalf("reactivated device identity/state = %s/%s/%s/%v/%s/%s/%s/%s", studentValue, platform, statusValue, removedAt, name, model, osVersion, pushToken)
	}
	var oldCoreStudent uuid.UUID
	if err := pool.QueryRow(ctx,
		"SELECT student_id FROM devices WHERE id = $1 AND status <> 'removed'",
		oldDeviceID,
	).Scan(&oldCoreStudent); err != nil {
		t.Fatalf("evaluate old Core authorization contract: %v", err)
	}
	oldDNSAuthorized := false
	if err := pool.QueryRow(ctx,
		"SELECT EXISTS(SELECT 1 FROM devices WHERE id = $1 AND status <> 'removed')",
		oldDeviceID,
	).Scan(&oldDNSAuthorized); err != nil {
		t.Fatalf("evaluate old DNS authorization contract: %v", err)
	}
	if oldCoreStudent != studentID || !oldDNSAuthorized {
		t.Fatalf("re-enrolled device must satisfy old status authorization contracts: core student=%s dns=%t", oldCoreStudent, oldDNSAuthorized)
	}
	if enrolledValue.Before(enrolledAt.Add(-time.Second)) || enrolledValue.After(time.Now().UTC().Add(time.Second)) {
		t.Fatalf("enrolled_at = %s, want current enrollment time", enrolledValue)
	}
	if lastCheckin != nil || lastManagement != nil || lastDNS != nil || dnsResumedAt != nil || protectionHealth != nil || protectionReported != nil || integrityState != nil || integrityJSON != nil || integrityAttempted != nil || integritySuccess != nil || integrityCategory != nil || integrityMessage != nil || managementReadyAt != nil || lockedUntil != nil || lockMessage != nil || lockImageURL != nil {
		t.Fatalf("reactivation retained stale live state: checkin=%v management=%v dns=%v resumed=%v health=%s report=%v integrity=%s attempted=%v success=%v category=%v message=%v ready=%v lock=%v/%v/%v", lastCheckin, lastManagement, lastDNS, dnsResumedAt, protectionHealth, protectionReported, integrityState, integrityAttempted, integritySuccess, integrityCategory, integrityMessage, managementReadyAt, lockedUntil, lockMessage, lockImageURL)
	}
	if lockRevision != 8 {
		t.Fatalf("lock_revision = %d, want 8", lockRevision)
	}

	var logCount, alertCount, unresolvedRemoved int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM dns_logs WHERE device_id = $1", oldDeviceID).Scan(&logCount); err != nil {
		t.Fatalf("count preserved DNS logs: %v", err)
	}
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM alerts WHERE device_id = $1", oldDeviceID).Scan(&alertCount); err != nil {
		t.Fatalf("count preserved alerts: %v", err)
	}
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM alerts WHERE device_id = $1 AND type = 'removed' AND resolved_at IS NULL", oldDeviceID).Scan(&unresolvedRemoved); err != nil {
		t.Fatalf("count unresolved removed alerts: %v", err)
	}
	if logCount != 1 || alertCount != 2 || unresolvedRemoved != 1 {
		t.Fatalf("preserved history = logs %d, alerts %d, unresolved removed %d; want 1, 2, 1", logCount, alertCount, unresolvedRemoved)
	}
	var historicalResolved *time.Time
	if err := pool.QueryRow(ctx, "SELECT resolved_at FROM alerts WHERE id = $1", historicalAlertID).Scan(&historicalResolved); err != nil {
		t.Fatalf("read historical alert: %v", err)
	}
	if historicalResolved != nil {
		t.Fatal("historical security alert was unexpectedly resolved")
	}
	var removedResolved *time.Time
	if err := pool.QueryRow(ctx, "SELECT resolved_at FROM alerts WHERE id = $1", removedAlertID).Scan(&removedResolved); err != nil {
		t.Fatalf("read removed alert: %v", err)
	}
	if removedResolved != nil {
		t.Fatal("historical removal alert was unexpectedly modified")
	}
	var tokenDeviceID uuid.UUID
	var tokenUsedAt *time.Time
	if err := pool.QueryRow(ctx, "SELECT device_id, used_at FROM enrollment_tokens WHERE id = $1", tokenID).Scan(&tokenDeviceID, &tokenUsedAt); err != nil {
		t.Fatalf("read consumed enrollment token: %v", err)
	}
	if tokenDeviceID != oldDeviceID || tokenUsedAt == nil {
		t.Fatalf("token link = %s/%v, want %s/non-null", tokenDeviceID, tokenUsedAt, oldDeviceID)
	}

	// A removed device owned by another student is a hard conflict. The old
	// row and the new student's token must remain untouched.
	crossDeviceID := uuid.New()
	insertEnrollmentIntegrationDevice(t, ctx, pool, enrollmentDeviceFixture{
		id:         crossDeviceID,
		studentID:  otherStudentID,
		udid:       "cross-student-udid",
		status:     "removed",
		enrolledAt: oldEnrolledAt,
	})
	crossTokenID := uuid.New()
	if _, err := pool.Exec(ctx,
		`INSERT INTO enrollment_tokens (id, token, student_id, expires_at)
		 VALUES ($1, $2, $3, $4)`,
		crossTokenID, "cross-student-token", studentID, time.Now().UTC().Add(time.Hour),
	); err != nil {
		t.Fatalf("insert cross-student token: %v", err)
	}
	status, body := performIntegrationEnrollment(t, "cross-student-token", "cross-student-udid", "", "", "", "")
	if status != http.StatusConflict || !strings.Contains(body, "removed device belongs to another student") {
		t.Fatalf("cross-student re-enrollment = %d/%q", status, body)
	}
	var crossStatus string
	var crossRemovedAt *time.Time
	if err := pool.QueryRow(ctx, "SELECT status, removed_at FROM devices WHERE id = $1", crossDeviceID).Scan(&crossStatus, &crossRemovedAt); err != nil {
		t.Fatalf("read cross-student device: %v", err)
	}
	if crossStatus != "removed" {
		t.Fatalf("cross-student device status = %q, want removed", crossStatus)
	}
	if crossRemovedAt == nil {
		t.Fatal("cross-student device must remain removed")
	}
	var crossUsedAt *time.Time
	if err := pool.QueryRow(ctx, "SELECT used_at FROM enrollment_tokens WHERE id = $1", crossTokenID).Scan(&crossUsedAt); err != nil {
		t.Fatalf("read cross-student token: %v", err)
	}
	if crossUsedAt != nil {
		t.Fatal("cross-student conflict consumed enrollment token")
	}

	// A database error during reactivation must roll back both the device
	// update and token consumption. A trigger gives this test a narrow,
	// database-level failure seam without connecting to production.
	failureDeviceID := uuid.New()
	insertEnrollmentIntegrationDevice(t, ctx, pool, enrollmentDeviceFixture{
		id:         failureDeviceID,
		studentID:  studentID,
		udid:       "failed-reenroll-udid",
		status:     "removed",
		enrolledAt: oldEnrolledAt,
	})
	failureTokenID := uuid.New()
	if _, err := pool.Exec(ctx,
		`INSERT INTO enrollment_tokens (id, token, student_id, expires_at)
		 VALUES ($1, $2, $3, $4)`,
		failureTokenID, "failed-reenroll-token", studentID, time.Now().UTC().Add(time.Hour),
	); err != nil {
		t.Fatalf("insert failed re-enrollment token: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		CREATE OR REPLACE FUNCTION fail_reactivation() RETURNS trigger
		LANGUAGE plpgsql AS $$
		BEGIN
			IF OLD.removed_at IS NOT NULL AND NEW.removed_at IS NULL THEN
				RAISE EXCEPTION 'injected reactivation failure';
			END IF;
			RETURN NEW;
		END
		$$;
		CREATE TRIGGER fail_reactivation_trigger
		BEFORE UPDATE ON devices FOR EACH ROW EXECUTE FUNCTION fail_reactivation();`); err != nil {
		t.Fatalf("install reactivation failure trigger: %v", err)
	}
	_, body = performIntegrationEnrollment(t, "failed-reenroll-token", "failed-reenroll-udid", "new", "new", "new", "new")
	if !strings.Contains(body, "internal server error") {
		t.Fatalf("failed re-enrollment response = %q", body)
	}
	if _, err := pool.Exec(ctx, "DROP TRIGGER fail_reactivation_trigger ON devices; DROP FUNCTION fail_reactivation()"); err != nil {
		t.Fatalf("remove reactivation failure trigger: %v", err)
	}
	var failureStatus string
	var failureRemovedAt *time.Time
	if err := pool.QueryRow(ctx, "SELECT status, removed_at FROM devices WHERE id = $1", failureDeviceID).Scan(&failureStatus, &failureRemovedAt); err != nil {
		t.Fatalf("read failed re-enrollment device: %v", err)
	}
	if failureStatus != "removed" {
		t.Fatalf("failed re-enrollment device status = %q, want removed", failureStatus)
	}
	if failureRemovedAt == nil {
		t.Fatal("failed re-enrollment device must remain removed")
	}
	var failureUsedAt *time.Time
	if err := pool.QueryRow(ctx, "SELECT used_at FROM enrollment_tokens WHERE id = $1", failureTokenID).Scan(&failureUsedAt); err != nil {
		t.Fatalf("read failed re-enrollment token: %v", err)
	}
	if failureUsedAt != nil {
		t.Fatal("failed re-enrollment consumed enrollment token")
	}
}

type enrollmentDeviceFixture struct {
	id, studentID                                           uuid.UUID
	udid, status, name, model, osVersion, pushToken         string
	enrolledAt                                              time.Time
	lastCheckin, lastManagement, lastDNS                    time.Time
	dnsResumedAt, protectionReported                        time.Time
	protectionHealth, integrityJSON                         []byte
	integrityState, integrityCategory, integrityMessage     string
	integrityAttempted, integritySuccess, managementReadyAt time.Time
	lockedUntil                                             time.Time
	lockMessage, lockImageURL                               string
	lockRevision                                            int64
}

func createEnrollmentIntegrationSchema(t *testing.T, ctx context.Context, pool interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}) {
	t.Helper()
	_, err := pool.Exec(ctx, `
CREATE TABLE users (
    id UUID PRIMARY KEY,
    created_by UUID,
    role TEXT NOT NULL,
    is_active BOOLEAN NOT NULL DEFAULT true,
    fcm_token TEXT
);
CREATE TABLE devices (
    id UUID PRIMARY KEY,
    student_id UUID NOT NULL REFERENCES users(id),
    udid TEXT NOT NULL UNIQUE,
    platform TEXT NOT NULL,
    name TEXT,
    model TEXT,
    os_version TEXT,
    push_token TEXT,
    status TEXT NOT NULL DEFAULT 'active',
    removed_at TIMESTAMPTZ,
    enrolled_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_checkin TIMESTAMPTZ,
    last_ip TEXT,
    last_asn TEXT,
    last_ip_type TEXT,
    last_management_checkin TIMESTAMPTZ,
    last_dns_at TIMESTAMPTZ,
    dns_monitoring_resumed_at TIMESTAMPTZ,
    protection_health JSONB,
    protection_health_reported_at TIMESTAMPTZ,
    integrity_state TEXT,
    integrity_verdict_json JSONB,
    integrity_last_attempted_at TIMESTAMPTZ,
    integrity_last_success_at TIMESTAMPTZ,
    integrity_last_error_category TEXT,
    integrity_last_error_message TEXT,
    management_ready_at TIMESTAMPTZ,
    locked_until TIMESTAMPTZ,
    lock_message TEXT,
    lock_image_url TEXT,
    lock_revision BIGINT NOT NULL DEFAULT 0,
    media_enrollment_generation UUID NOT NULL DEFAULT gen_random_uuid()
);
CREATE TABLE alerts (
    id UUID PRIMARY KEY,
    device_id UUID NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    type TEXT NOT NULL,
    score INTEGER NOT NULL,
    triggered_at TIMESTAMPTZ NOT NULL,
    resolved_at TIMESTAMPTZ,
    acknowledged BOOLEAN NOT NULL
);
CREATE TABLE dns_logs (
    id BIGSERIAL PRIMARY KEY,
    device_id UUID NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    domain TEXT NOT NULL,
    queried_at TIMESTAMPTZ NOT NULL,
    blocked BOOLEAN NOT NULL
);
CREATE TABLE enrollment_tokens (
    id UUID PRIMARY KEY,
    token TEXT NOT NULL UNIQUE,
    student_id UUID NOT NULL REFERENCES users(id),
    device_id UUID REFERENCES devices(id) ON DELETE CASCADE,
    used_at TIMESTAMPTZ,
    expires_at TIMESTAMPTZ NOT NULL,
    pre_device_id UUID,
    target_platform TEXT,
    reserved_at TIMESTAMPTZ
);`)
	if err != nil {
		t.Fatalf("create enrollment PostgreSQL fixture schema: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DROP TABLE IF EXISTS enrollment_tokens, dns_logs, alerts, devices, users")
	})
}

func insertEnrollmentIntegrationUser(t *testing.T, ctx context.Context, pool interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}, id uuid.UUID, createdBy *uuid.UUID) {
	t.Helper()
	role := "teacher"
	if createdBy != nil {
		role = "student"
	}
	if _, err := pool.Exec(ctx, "INSERT INTO users (id, created_by, role) VALUES ($1, $2, $3)", id, createdBy, role); err != nil {
		t.Fatalf("insert enrollment integration user: %v", err)
	}
}

func insertEnrollmentIntegrationDevice(t *testing.T, ctx context.Context, pool interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}, fixture enrollmentDeviceFixture) {
	t.Helper()
	_, err := pool.Exec(ctx, `
INSERT INTO devices (
    id, student_id, udid, platform, name, model, os_version, push_token,
    status, removed_at, enrolled_at, last_checkin, last_management_checkin, last_dns_at,
    dns_monitoring_resumed_at, protection_health, protection_health_reported_at,
    integrity_state, integrity_verdict_json, integrity_last_attempted_at,
    integrity_last_success_at, integrity_last_error_category,
    integrity_last_error_message, management_ready_at, locked_until,
    lock_message, lock_image_url, lock_revision
) VALUES (
    $1, $2, $3, 'android', $4, $5, $6, $7, $8,
    CASE WHEN $8 = 'removed' THEN $9::timestamptz ELSE NULL END, $9,
    NULLIF($10::timestamptz, '0001-01-01 00:00:00+00'),
    NULLIF($11::timestamptz, '0001-01-01 00:00:00+00'),
    NULLIF($12::timestamptz, '0001-01-01 00:00:00+00'),
    NULLIF($13::timestamptz, '0001-01-01 00:00:00+00'), $14, NULLIF($15::timestamptz, '0001-01-01 00:00:00+00'),
    NULLIF($16, ''), $17, NULLIF($18::timestamptz, '0001-01-01 00:00:00+00'),
    NULLIF($19::timestamptz, '0001-01-01 00:00:00+00'), NULLIF($20, ''), NULLIF($21, ''),
    NULLIF($22::timestamptz, '0001-01-01 00:00:00+00'), NULLIF($23::timestamptz, '0001-01-01 00:00:00+00'),
    NULLIF($24, ''), NULLIF($25, ''), $26
)`, fixture.id, fixture.studentID, fixture.udid, fixture.name, fixture.model,
		fixture.osVersion, fixture.pushToken, fixture.status, fixture.enrolledAt,
		fixture.lastCheckin, fixture.lastManagement, fixture.lastDNS, fixture.dnsResumedAt,
		fixture.protectionHealth, fixture.protectionReported, fixture.integrityState,
		fixture.integrityJSON, fixture.integrityAttempted, fixture.integritySuccess,
		fixture.integrityCategory, fixture.integrityMessage, fixture.managementReadyAt,
		fixture.lockedUntil, fixture.lockMessage, fixture.lockImageURL, fixture.lockRevision)
	if err != nil {
		t.Fatalf("insert enrollment integration device: %v", err)
	}
}

func performIntegrationEnrollmentResponse(t *testing.T, token, udid, name, model, osVersion, pushToken string) (int, string, string) {
	t.Helper()
	body := fmt.Sprintf(`{"token":%q,"udid":%q,"platform":"android","name":%q,"model":%q,"os_version":%q,"push_token":%q}`,
		token, udid, name, model, osVersion, pushToken)
	req := httptest.NewRequest(http.MethodPost, "/api/mdm/enroll", strings.NewReader(body))
	rec := httptest.NewRecorder()
	HandleEnroll(rec, req)
	if rec.Code != http.StatusCreated {
		return rec.Code, rec.Body.String(), ""
	}
	var response struct {
		Data struct {
			ID                   string `json:"id"`
			EnrollmentGeneration string `json:"enrollment_generation"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		return rec.Code, fmt.Sprintf("decode enrollment response: %v", err), ""
	}
	return rec.Code, response.Data.ID, response.Data.EnrollmentGeneration
}

func performIntegrationEnrollment(t *testing.T, token, udid, name, model, osVersion, pushToken string) (int, string) {
	t.Helper()
	body := fmt.Sprintf(`{"token":%q,"udid":%q,"platform":"android","name":%q,"model":%q,"os_version":%q,"push_token":%q}`,
		token, udid, name, model, osVersion, pushToken)
	req := httptest.NewRequest(http.MethodPost, "/api/mdm/enroll", strings.NewReader(body))
	rec := httptest.NewRecorder()
	HandleEnroll(rec, req)
	if rec.Code != http.StatusCreated {
		return rec.Code, rec.Body.String()
	}
	var response struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		return rec.Code, fmt.Sprintf("decode enrollment response: %v", err)
	}
	return rec.Code, response.Data.ID
}

func TestEnrollPostgresRotatesMediaEnrollmentGeneration(t *testing.T) {
	dsn := os.Getenv("VIDI_TEST_POSTGRES_URL")
	if dsn == "" {
		t.Skip("VIDI_TEST_POSTGRES_URL is not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect to test PostgreSQL: %v", err)
	}
	t.Cleanup(pool.Close)
	createEnrollmentIntegrationSchema(t, ctx, pool)

	oldPool := db.Pool
	db.Pool = pool
	t.Setenv("SECRET_KEY", "integration-secret")
	t.Cleanup(func() { db.Pool = oldPool })

	teacherID := uuid.New()
	studentID := uuid.New()
	insertEnrollmentIntegrationUser(t, ctx, pool, teacherID, nil)
	insertEnrollmentIntegrationUser(t, ctx, pool, studentID, &teacherID)

	deviceID := uuid.New()
	insertEnrollmentIntegrationDevice(t, ctx, pool, enrollmentDeviceFixture{
		id:         deviceID,
		studentID:  studentID,
		udid:       "rotate-generation-udid",
		status:     "removed",
		enrolledAt: time.Now().UTC(),
	})
	var generationBefore uuid.UUID
	if err := pool.QueryRow(ctx,
		"SELECT media_enrollment_generation FROM devices WHERE id = $1", deviceID,
	).Scan(&generationBefore); err != nil {
		t.Fatalf("read generation before reactivation: %v", err)
	}
	if generationBefore == uuid.Nil {
		t.Fatal("device row must have a server-generated media enrollment generation")
	}

	reactivateTokenID := uuid.New()
	if _, err := pool.Exec(ctx,
		`INSERT INTO enrollment_tokens (id, token, student_id, expires_at)
		 VALUES ($1, $2, $3, $4)`,
		reactivateTokenID, "rotate-generation-token", studentID, time.Now().UTC().Add(time.Hour),
	); err != nil {
		t.Fatalf("insert reactivation token: %v", err)
	}
	status, _, responseGeneration := performIntegrationEnrollmentResponse(
		t, "rotate-generation-token", "rotate-generation-udid", "", "", "", "",
	)
	if status != http.StatusCreated || responseGeneration == "" {
		t.Fatalf("reactivation = %d generation=%q", status, responseGeneration)
	}
	if responseGeneration == generationBefore.String() {
		t.Fatal("reactivation must rotate the media enrollment generation")
	}
	var generationAfter uuid.UUID
	if err := pool.QueryRow(ctx,
		"SELECT media_enrollment_generation FROM devices WHERE id = $1", deviceID,
	).Scan(&generationAfter); err != nil {
		t.Fatalf("read generation after reactivation: %v", err)
	}
	if generationAfter.String() != responseGeneration {
		t.Fatalf("response generation %q does not match stored %q", responseGeneration, generationAfter)
	}

	// A fresh enrollment receives its own distinct generation.
	freshTokenID := uuid.New()
	if _, err := pool.Exec(ctx,
		`INSERT INTO enrollment_tokens (id, token, student_id, expires_at)
		 VALUES ($1, $2, $3, $4)`,
		freshTokenID, "fresh-generation-token", studentID, time.Now().UTC().Add(time.Hour),
	); err != nil {
		t.Fatalf("insert fresh token: %v", err)
	}
	status, _, freshGeneration := performIntegrationEnrollmentResponse(
		t, "fresh-generation-token", "fresh-generation-udid", "", "", "", "",
	)
	if status != http.StatusCreated || freshGeneration == "" {
		t.Fatalf("fresh enrollment = %d generation=%q", status, freshGeneration)
	}
	if freshGeneration == responseGeneration {
		t.Fatal("fresh enrollment must not reuse another device generation")
	}
}
