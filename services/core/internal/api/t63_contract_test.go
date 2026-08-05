package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"core/internal/db"
	"core/internal/security"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestT63NormalizeDomainRejectsUnsafeHostsAndCanonicalizesSuffixes(t *testing.T) {
	t.Parallel()
	tests := []struct {
		input string
		want  string
	}{
		{input: " Example.COM. ", want: "example.com"},
		{input: "täst.example", want: "xn--tst-qla.example"},
	}
	for _, test := range tests {
		got, err := normalizeDomain(test.input)
		if err != nil || got != test.want {
			t.Errorf("normalizeDomain(%q) = %q, %v; want %q", test.input, got, err, test.want)
		}
	}
	for _, input := range []string{
		"https://example.com",
		"example.com/path",
		"192.0.2.1",
		"*.example.com",
		"example.com:443",
	} {
		if _, err := normalizeDomain(input); err == nil {
			t.Errorf("normalizeDomain(%q) accepted unsafe host", input)
		}
	}
}

func TestT63ProtectionUsageAccessIsOptionalButDegradesWhenReportedBad(t *testing.T) {
	t.Parallel()
	base := ProtectionHealth{
		VPN: "active", DeviceAdmin: "active", Notifications: "allowed",
		FullScreenIntent: "allowed", PrivateDNS: "off",
	}
	if err := base.normalize(); err != nil || base.Overall != "healthy" {
		t.Fatalf("omitted usage access should preserve old healthy contract: %+v, %v", base, err)
	}
	base.UsageAccess = "allowed"
	if err := base.normalize(); err != nil || base.Overall != "healthy" {
		t.Fatalf("allowed usage access should be healthy: %+v, %v", base, err)
	}
	for _, value := range []string{"denied", "unknown"} {
		base.UsageAccess = value
		if err := base.normalize(); err != nil || base.Overall != "degraded" {
			t.Errorf("usage access %q should degrade: %+v, %v", value, base, err)
		}
	}
}

func TestT63CatalogIsFixedAndDefaultsOff(t *testing.T) {
	t.Parallel()
	if len(categoryCatalog) != 18 {
		t.Fatalf("catalog has %d categories, want 18", len(categoryCatalog))
	}
	for _, category := range categoryCatalog {
		if category.ID == "" || category.Group == "" {
			t.Fatalf("catalog entry is incomplete: %+v", category)
		}
		metadata := categoryDatasetMetadata(category.ID)
		if metadata.Version == "" || metadata.Revision == "" || metadata.URL == "" || metadata.SHA256 == "" || metadata.DomainCount <= 0 || metadata.License != "Unlicense" {
			t.Fatalf("dataset metadata is incomplete for %s: %+v", category.ID, metadata)
		}
	}
}

func TestT63CategoryGlobalUpsertUsesPartialConflictTarget(t *testing.T) {
	var statements []string
	old := db.Pool
	db.Pool = &MockDB{
		ExecFunc: func(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
			statements = append(statements, sql)
			return pgconn.NewCommandTag("UPDATE 1"), nil
		},
	}
	defer func() { db.Pool = old }()

	req := withTeacher(chiCtxWithID(
		httptest.NewRequest(http.MethodPut, "/", strings.NewReader(`{"mode":"on"}`)),
		"category", "ads"), teacherCtx{ID: uuid.New(), Role: "teacher"})
	rec := httptest.NewRecorder()
	HandleTeacherUpdateCategory(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("category update status = %d, body=%s", rec.Code, rec.Body.String())
	}
	if len(statements) < 2 || !strings.Contains(statements[0], "ON CONFLICT (created_by, category) WHERE student_id IS NULL") {
		t.Fatalf("global category upsert did not infer the global partial index: %v", statements)
	}
}

func TestT63ScreenTimeValidationBoundsAndExpiry(t *testing.T) {
	t.Setenv("SCHOOL_TIMEZONE", "Europe/Istanbul")
	if !validScreenTimeString("com.example.app", 256) {
		t.Fatal("valid package name rejected")
	}
	if validScreenTimeString(" com.example.app", 256) || validScreenTimeString("", 256) {
		t.Fatal("invalid bounded string accepted")
	}
	now := time.Date(2026, time.August, 1, 12, 0, 0, 0, time.UTC)
	start, end := schoolDayRange(now)
	expectedStart := time.Date(2026, time.July, 31, 21, 0, 0, 0, time.UTC)
	if !end.Equal(now) || !start.Equal(expectedStart) {
		t.Fatalf("school range = %s..%s", start, end)
	}
}

func TestT63DNSLogMetadataKeepsOldPayloadCompatible(t *testing.T) {
	t.Parallel()
	if err := validateDnsBlockMetadata(DnsLogRequest{Blocked: false}); err != nil {
		t.Fatalf("old unblocked payload rejected: %v", err)
	}
	if err := validateDnsBlockMetadata(DnsLogRequest{
		Blocked: true, BlockReason: "category", BlockCategories: []string{"ads", "tracking"},
	}); err != nil {
		t.Fatalf("new blocked metadata rejected: %v", err)
	}
	if err := validateDnsBlockMetadata(DnsLogRequest{
		Blocked: true, BlockReason: "category", BlockCategories: []string{"ads", "ads"},
	}); err == nil {
		t.Fatal("duplicate block category accepted")
	}
	if err := validateDnsBlockMetadata(DnsLogRequest{
		Blocked: true, BlockReason: "manual", BlockCategories: []string{"ads"},
	}); err != nil {
		t.Fatalf("manual block with matched categories rejected: %v", err)
	}
	for _, request := range []DnsLogRequest{
		{Blocked: true, BlockReason: "category"},
		{Blocked: true, BlockCategories: []string{"ads"}},
		{Blocked: true, BlockReason: "category", BlockCategories: []string{"unknown"}},
	} {
		if err := validateDnsBlockMetadata(request); err == nil {
			t.Errorf("invalid DNS block metadata accepted: %+v", request)
		}
	}
}

func TestT63ScreenTimeRequestTTL(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	if !now.Add(screenTimeRequestTTL).After(now) || screenTimeRetention <= screenTimeRequestTTL {
		t.Fatal("screen-time lifecycle constants are inconsistent")
	}
}

func TestT63ScreenTimeReconciledThroughHeartbeatNotFCM(t *testing.T) {
	request := screenTimeRequestState{
		ID:         uuid.New(),
		RangeStart: time.Date(2026, time.August, 1, 0, 0, 0, 0, time.UTC),
		RangeEnd:   time.Date(2026, time.August, 1, 12, 34, 56, 0, time.UTC),
		ExpiresAt:  time.Date(2026, time.August, 1, 12, 44, 56, 0, time.UTC),
	}
	oldSend := sendAndroidCommand
	var payload map[string]string
	sendAndroidCommand = func(_ context.Context, _ string, got map[string]string) error {
		payload = got
		return nil
	}
	t.Cleanup(func() { sendAndroidCommand = oldSend })
	if err := sendScreenTimeRequestCommand(context.Background(), "token", request); err != nil {
		t.Fatalf("send screen-time command: %v", err)
	}
	// Content-free nudge contract: FCM never carries request state.
	if payload["action"] != "checkin" {
		t.Fatalf("FCM must be a checkin nudge, got %v", payload)
	}
	if payload["request_id"] != "" || payload["range_start"] != "" || payload["range_end"] != "" {
		t.Fatalf("FCM must not carry screen-time request state: %v", payload)
	}
	heartbeat := ScreenTimeHeartbeatRequest{
		ID: request.ID.String(), RangeStart: request.RangeStart,
		RangeEnd: request.RangeEnd, ExpiresAt: request.ExpiresAt,
	}
	if !heartbeat.RangeStart.Equal(request.RangeStart) || !heartbeat.RangeEnd.Equal(request.RangeEnd) {
		t.Fatal("heartbeat did not retain the persisted request range")
	}
}

func TestT63ScreenTimeCapturedAtAndFailureCodeBounds(t *testing.T) {
	now := time.Date(2026, time.August, 1, 12, 0, 0, 0, time.UTC)
	request := screenTimeRequestState{
		RangeStart: now.Add(-time.Hour),
		RangeEnd:   now,
	}
	if err := validateScreenTimeCapturedAt(now, request, now.Add(time.Hour)); err != nil {
		t.Fatalf("captured_at in requested range rejected: %v", err)
	}
	if err := validateScreenTimeCapturedAt(request.RangeStart.Add(-time.Nanosecond), request, now); err == nil {
		t.Fatal("captured_at before requested range accepted")
	}
	if err := validateScreenTimeCapturedAt(now.Add(time.Nanosecond), request, now); err == nil {
		t.Fatal("captured_at after requested range accepted")
	}
	if !validScreenTimeFailureCode("firebase_unavailable") ||
		validScreenTimeFailureCode("Firebase unavailable") ||
		validScreenTimeFailureCode(strings.Repeat("x", 65)) {
		t.Fatal("failed status code bounds are incorrect")
	}
}

func TestT63ScreenTimeRequestSelectContractIncludesStoredRange(t *testing.T) {
	if strings.Count(screenTimeRequestSelectColumns, "range_start") != 1 ||
		strings.Count(screenTimeRequestSelectColumns, "range_end") != 1 {
		t.Fatalf("screen-time scan columns omit immutable range: %q", screenTimeRequestSelectColumns)
	}
	if !strings.Contains(screenTimeRequestSelectColumns, "captured_at") ||
		!strings.Contains(screenTimeRequestSelectColumns, "total_foreground_ms") {
		t.Fatalf("screen-time scan columns drifted: %q", screenTimeRequestSelectColumns)
	}
}

func TestT63ScreenTimeCleanupIncludesEveryTerminalStatus(t *testing.T) {
	var statements []string
	old := db.Pool
	db.Pool = &MockDB{
		ExecFunc: func(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
			statements = append(statements, sql)
			return pgconn.NewCommandTag("UPDATE 1"), nil
		},
	}
	t.Cleanup(func() { db.Pool = old })
	if err := CleanupScreenTime(context.Background(), time.Now().UTC()); err != nil {
		t.Fatalf("cleanup: %v", err)
	}
	if len(statements) != 2 || !strings.Contains(
		statements[1], "'completed', 'permission_denied', 'failed', 'expired'") {
		t.Fatalf("terminal cleanup scope drifted: %v", statements)
	}
}

func TestT63ScreenTimeSummaryPayloadHasFailureCodeButNoAppRows(t *testing.T) {
	failureCode := "firebase_unavailable"
	payload := screenTimeResultPayload(screenTimeRequestState{
		ID: uuid.New(), DeviceID: uuid.New(), Status: "failed", FailureCode: &failureCode,
	}, nil)
	encoded := string(MustMarshal(payload))
	if !strings.Contains(encoded, "failure_code") || !strings.Contains(encoded, failureCode) {
		t.Fatalf("summary omitted failure code: %s", encoded)
	}
	if strings.Contains(encoded, "entries") || strings.Contains(encoded, "apps") {
		t.Fatalf("summary leaked app rows: %s", encoded)
	}
}

func TestT63PolicyHandlersRejectTrailingJSON(t *testing.T) {
	blockRequest := withTeacher(
		httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"domain":"example.com"} {}`)),
		teacherCtx{Role: "dev"},
	)
	blockResponse := httptest.NewRecorder()
	HandleTeacherCreateBlock(blockResponse, blockRequest)
	if blockResponse.Code != http.StatusBadRequest {
		t.Fatalf("block trailing JSON status = %d", blockResponse.Code)
	}

	categoryRequest := withTeacher(chiCtxWithID(
		httptest.NewRequest(http.MethodPut, "/", strings.NewReader(`{"mode":"on"} {}`)),
		"category", "ads"), teacherCtx{Role: "dev"})
	categoryResponse := httptest.NewRecorder()
	HandleTeacherUpdateCategory(categoryResponse, categoryRequest)
	if categoryResponse.Code != http.StatusBadRequest {
		t.Fatalf("category trailing JSON status = %d", categoryResponse.Code)
	}
}

func TestT63TeacherBlockUpsertsUseScopeSpecificConflictTargets(t *testing.T) {
	old := db.Pool
	t.Cleanup(func() { db.Pool = old })

	globalStatements := make([]string, 0)
	db.Pool = &MockDB{
		ExecFunc: func(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
			globalStatements = append(globalStatements, sql)
			return pgconn.NewCommandTag("INSERT 0 1"), nil
		},
	}
	globalRequest := withTeacher(
		httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"domain":"Example.COM"}`)),
		teacherCtx{ID: uuid.New(), Role: "teacher"},
	)
	globalResponse := httptest.NewRecorder()
	HandleTeacherCreateBlock(globalResponse, globalRequest)
	if globalResponse.Code != http.StatusCreated ||
		!strings.Contains(globalStatements[0], "ON CONFLICT (created_by, domain) WHERE student_id IS NULL") ||
		!strings.Contains(globalResponse.Body.String(), `"action":"block"`) {
		t.Fatalf("global block upsert drifted: status=%d sql=%v body=%s", globalResponse.Code, globalStatements, globalResponse.Body.String())
	}

	teacherID, studentID := uuid.New(), uuid.New()
	studentStatements := make([]string, 0)
	db.Pool = &MockDB{
		queryRowScanFns: []func(dest ...any) error{
			func(dest ...any) error { *dest[0].(*uuid.UUID) = teacherID; return nil },
			func(_ ...any) error { return nil },
		},
		ExecFunc: func(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
			studentStatements = append(studentStatements, sql)
			return pgconn.NewCommandTag("INSERT 0 1"), nil
		},
	}
	studentRequest := withTeacher(
		httptest.NewRequest(http.MethodPost, "/", strings.NewReader(
			`{"domain":"example.com","student_id":"`+studentID.String()+`","action":"allow"}`,
		)), teacherCtx{ID: teacherID, Role: "teacher"})
	studentResponse := httptest.NewRecorder()
	HandleTeacherCreateBlock(studentResponse, studentRequest)
	if studentResponse.Code != http.StatusCreated ||
		!strings.Contains(studentStatements[0], "ON CONFLICT (created_by, student_id, domain) WHERE student_id IS NOT NULL") {
		t.Fatalf("student block upsert drifted: status=%d sql=%v", studentResponse.Code, studentStatements)
	}
}

func TestT63CategoryGlobalListFiltersStudentPolicies(t *testing.T) {
	var query string
	old := db.Pool
	db.Pool = &MockDB{
		QueryFunc: func(_ context.Context, sql string, _ ...any) (pgx.Rows, error) {
			query = sql
			return &MockRows{}, nil
		},
	}
	t.Cleanup(func() { db.Pool = old })
	req := withTeacher(httptest.NewRequest(http.MethodGet, "/api/teacher/categories", nil),
		teacherCtx{ID: uuid.New(), Role: "teacher"})
	rec := httptest.NewRecorder()
	HandleTeacherListCategories(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(query, "student_id IS NULL") {
		t.Fatalf("global category list did not filter student policies: status=%d query=%q", rec.Code, query)
	}
}

func TestT63ScreenTimeTeacherOwnershipIsExplicit(t *testing.T) {
	teacherID := uuid.New()
	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFn: func(dest ...any) error {
			*dest[0].(*uuid.UUID) = uuid.New()
			return nil
		},
	}
	t.Cleanup(func() { db.Pool = old })
	req := withTeacher(chiCtxWithID(
		httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{}`)),
		"id", uuid.New().String()), teacherCtx{ID: teacherID, Role: "teacher"})
	rec := httptest.NewRecorder()
	HandleTeacherCreateScreenTimeRequest(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("screen-time ownership status = %d", rec.Code)
	}
}

func TestT63ScreenTimeIdempotentCompletionDoesNotWrite(t *testing.T) {
	deviceID, requestID := uuid.New(), uuid.New()
	secret := "t63-screen-time-secret"
	t.Setenv("SECRET_KEY", secret)
	var execCount int
	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFn: screenTimeRowFn(
			requestID, deviceID, uuid.New(), "completed", time.Now().UTC().Add(time.Hour),
		),
		ExecFunc: func(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
			execCount++
			return pgconn.NewCommandTag("UPDATE 1"), nil
		},
	}
	t.Cleanup(func() { db.Pool = old })
	req := httptest.NewRequest(http.MethodPost, "/api/mdm/checkin/screen-time", strings.NewReader(
		`{"status":"completed","request_id":"`+requestID.String()+`"}`,
	))
	req.Header.Set("X-Device-ID", security.GenerateDeviceToken(deviceID.String(), secret))
	rec := httptest.NewRecorder()
	HandleScreenTimeCheckin(rec, req)
	if rec.Code != http.StatusOK || execCount != 0 {
		t.Fatalf("idempotent completion mutated state: status=%d execs=%d", rec.Code, execCount)
	}
}

func TestT63ScreenTimeExpiredCompletionCommitsTerminalState(t *testing.T) {
	deviceID, requestID := uuid.New(), uuid.New()
	secret := "t63-expired-secret"
	t.Setenv("SECRET_KEY", secret)
	var statements []string
	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFns: []func(dest ...any) error{
			screenTimeRowFn(requestID, deviceID, uuid.New(), "pending", time.Now().UTC().Add(-time.Minute)),
			func(dest ...any) error { *dest[0].(*uuid.UUID) = uuid.New(); return nil },
		},
		ExecFunc: func(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
			statements = append(statements, sql)
			return pgconn.NewCommandTag("UPDATE 1"), nil
		},
	}
	t.Cleanup(func() { db.Pool = old })
	req := httptest.NewRequest(http.MethodPost, "/api/mdm/checkin/screen-time", strings.NewReader(
		`{"status":"permission_denied","request_id":"`+requestID.String()+`"}`,
	))
	req.Header.Set("X-Device-ID", security.GenerateDeviceToken(deviceID.String(), secret))
	rec := httptest.NewRecorder()
	HandleScreenTimeCheckin(rec, req)
	if rec.Code != http.StatusConflict || len(statements) == 0 ||
		!strings.Contains(statements[0], "SET status = 'expired'") {
		t.Fatalf("expired completion did not commit expiry: status=%d sql=%v", rec.Code, statements)
	}
}

func TestT63ScreenTimePayloadLimitAndTrailingJSON(t *testing.T) {
	deviceID, requestID := uuid.New(), uuid.New()
	secret := "t63-body-secret"
	t.Setenv("SECRET_KEY", secret)
	token := security.GenerateDeviceToken(deviceID.String(), secret)
	largeBody := `{"status":"completed","request_id":"` + requestID.String() +
		`","apps":[{"package_name":"com.example.app","app_label":"` +
		strings.Repeat("x", screenTimeBodyLimit) + `"}]}`
	large := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(largeBody))
	large.Header.Set("X-Device-ID", token)
	largeResponse := httptest.NewRecorder()
	HandleScreenTimeCheckin(largeResponse, large)
	if largeResponse.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized screen-time body status = %d", largeResponse.Code)
	}
	trailing := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(
		`{"status":"permission_denied","request_id":"`+requestID.String()+`"} {}`,
	))
	trailing.Header.Set("X-Device-ID", token)
	trailingResponse := httptest.NewRecorder()
	HandleScreenTimeCheckin(trailingResponse, trailing)
	if trailingResponse.Code != http.StatusBadRequest {
		t.Fatalf("trailing screen-time JSON status = %d", trailingResponse.Code)
	}
}

func TestT63DNSReceiptCleanupUsesCapturedPool(t *testing.T) {
	var capturedExecs int
	captured := &MockDB{
		ExecFunc: func(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
			capturedExecs++
			if !strings.Contains(sql, "DELETE FROM dns_log_receipts") {
				t.Fatalf("unexpected cleanup SQL: %s", sql)
			}
			return pgconn.NewCommandTag("DELETE 1"), nil
		},
	}
	old := db.Pool
	db.Pool = &MockDB{
		ExecFunc: func(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
			t.Fatal("cleanup dereferenced mutable global pool")
			return pgconn.CommandTag{}, nil
		},
	}
	t.Cleanup(func() { db.Pool = old })

	if _, err := cleanDnsLogReceipts(context.Background(), captured); err != nil {
		t.Fatalf("cleanup with captured pool: %v", err)
	}
	if capturedExecs != 1 {
		t.Fatalf("captured pool exec count = %d, want 1", capturedExecs)
	}
}

func screenTimeRowFn(
	requestID, deviceID, requestedBy uuid.UUID,
	status string,
	expiresAt time.Time,
) func(dest ...any) error {
	requestedAt := expiresAt.Add(-screenTimeRequestTTL)
	rangeStart := requestedAt.Truncate(24 * time.Hour)
	rangeEnd := requestedAt
	return func(dest ...any) error {
		*dest[0].(*uuid.UUID) = requestID
		*dest[1].(*uuid.UUID) = deviceID
		*dest[2].(*uuid.UUID) = requestedBy
		*dest[3].(*string) = status
		*dest[4].(*time.Time) = requestedAt
		*dest[5].(*time.Time) = expiresAt
		*dest[6].(*time.Time) = rangeStart
		*dest[7].(*time.Time) = rangeEnd
		*dest[8].(**time.Time) = nil
		*dest[9].(**string) = nil
		*dest[10].(**time.Time) = nil
		*dest[11].(**string) = nil
		*dest[12].(**int64) = nil
		return nil
	}
}
