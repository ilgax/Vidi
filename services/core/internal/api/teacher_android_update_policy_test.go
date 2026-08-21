package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"core/internal/db"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestGetAndroidUpdatePolicyDevReturnsBothOwners(t *testing.T) {
	setAndroidPolicyDB(t, androidPolicySettingsScan(`"v1.2.3"`, "1203", "1201"), nil)

	recorder := httptest.NewRecorder()
	request := withTeacher(httptest.NewRequest(http.MethodGet, "/api/teacher/android-update-policy", nil), teacherCtx{Role: "dev"})
	HandleTeacherGetAndroidUpdatePolicy(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", recorder.Code)
	}
	body := recorder.Body.String()
	for _, want := range []string{`"latest_release":"v1.2.3"`, `"latest_version_code":1203`, `"minimum_version_code":1201`} {
		if !strings.Contains(body, want) {
			t.Fatalf("response %q does not contain %s", body, want)
		}
	}
}

func TestGetAndroidUpdatePolicyDefaultsToZeroWithoutSettings(t *testing.T) {
	setAndroidPolicyDB(t, androidPolicySettingsScan("", "", ""), nil)

	recorder := httptest.NewRecorder()
	request := withTeacher(httptest.NewRequest(http.MethodGet, "/api/teacher/android-update-policy", nil), teacherCtx{Role: "dev"})
	HandleTeacherGetAndroidUpdatePolicy(recorder, request)

	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"minimum_version_code":0`) {
		t.Fatalf("status=%d response=%q, want a zero default minimum", recorder.Code, recorder.Body.String())
	}
}

func TestAndroidUpdatePolicyManagementRequiresDev(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodPut} {
		recorder := httptest.NewRecorder()
		request := withTeacher(httptest.NewRequest(method, "/api/teacher/android-update-policy", strings.NewReader(`{"minimum_version_code":0}`)), teacherCtx{Role: "teacher"})
		if method == http.MethodGet {
			HandleTeacherGetAndroidUpdatePolicy(recorder, request)
		} else {
			HandleTeacherSetAndroidUpdatePolicy(recorder, request)
		}
		if recorder.Code != http.StatusForbidden {
			t.Fatalf("%s status = %d, want 403", method, recorder.Code)
		}
	}
}

func TestSetAndroidUpdatePolicyPersistsOnlyMinimumAndAuditsDev(t *testing.T) {
	var sqlCalls []string
	var argCalls [][]any
	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFn: androidPolicySettingsScan(`"v1.2.3"`, "1203", "1201"),
		ExecFunc: func(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
			sqlCalls = append(sqlCalls, sql)
			argCalls = append(argCalls, args)
			return pgconn.NewCommandTag("INSERT 0 1"), nil
		},
	}
	t.Cleanup(func() { db.Pool = old })

	actorID := uuid.New()
	request := withTeacher(httptest.NewRequest(http.MethodPut, "/api/teacher/android-update-policy", strings.NewReader(`{"minimum_version_code":1202}`)), teacherCtx{ID: actorID, Role: "dev"})
	recorder := httptest.NewRecorder()
	HandleTeacherSetAndroidUpdatePolicy(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, response = %s", recorder.Code, recorder.Body.String())
	}
	if len(sqlCalls) != 2 || !strings.Contains(sqlCalls[0], "android_minimum_version_code") || !strings.Contains(sqlCalls[1], "audit_events") {
		t.Fatalf("SQL calls = %#v, want minimum upsert followed by audit insert", sqlCalls)
	}
	if len(argCalls[1]) < 3 || argCalls[1][2] != "android_minimum_version_set" {
		t.Fatalf("audit args = %#v, want android_minimum_version_set", argCalls[1])
	}
	if !strings.Contains(recorder.Body.String(), `"minimum_version_code":1202`) {
		t.Fatalf("response = %q, want minimum 1202", recorder.Body.String())
	}
}

func TestSetAndroidUpdatePolicyAllowsZeroWithoutKnownLatest(t *testing.T) {
	var execCalls int
	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFn: androidPolicySettingsScan("", "", ""),
		ExecFunc: func(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
			execCalls++
			return pgconn.NewCommandTag("INSERT 0 1"), nil
		},
	}
	t.Cleanup(func() { db.Pool = old })

	request := withTeacher(httptest.NewRequest(http.MethodPut, "/api/teacher/android-update-policy", strings.NewReader(`{"minimum_version_code":0}`)), teacherCtx{ID: uuid.New(), Role: "dev"})
	recorder := httptest.NewRecorder()
	HandleTeacherSetAndroidUpdatePolicy(recorder, request)
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"minimum_version_code":0`) {
		t.Fatalf("status=%d response=%q, want a successful zero minimum", recorder.Code, recorder.Body.String())
	}
	if execCalls != 2 {
		t.Fatalf("execCalls = %d, want minimum upsert plus audit", execCalls)
	}
}

func TestSetAndroidUpdatePolicyTakesEffectOnNextPolicyRead(t *testing.T) {
	minimumRaw := ""
	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFn: func(dest ...any) error {
			return androidPolicySettingsScan(`"v1.2.3"`, "1203", minimumRaw)(dest...)
		},
		ExecFunc: func(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
			if strings.Contains(sql, "android_minimum_version_code") {
				minimumRaw = args[0].(string)
			}
			return pgconn.NewCommandTag("INSERT 0 1"), nil
		},
	}
	t.Cleanup(func() { db.Pool = old })

	request := withTeacher(httptest.NewRequest(http.MethodPut, "/api/teacher/android-update-policy", strings.NewReader(`{"minimum_version_code":1202}`)), teacherCtx{ID: uuid.New(), Role: "dev"})
	recorder := httptest.NewRecorder()
	HandleTeacherSetAndroidUpdatePolicy(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, response = %s", recorder.Code, recorder.Body.String())
	}
	policy, err := loadAndroidUpdatePolicy()
	if err != nil {
		t.Fatalf("loadAndroidUpdatePolicy returned error: %v", err)
	}
	if policy == nil || policy.MinimumVersionCode != 1202 {
		t.Fatalf("policy = %#v, want minimum=1202 without restarting Core", policy)
	}
}

func TestSetAndroidUpdatePolicyValidatesMinimum(t *testing.T) {
	tests := []struct {
		name string
		body string
		scan func(...any) error
	}{
		{name: "negative", body: `{"minimum_version_code":-1}`, scan: androidPolicySettingsScan(`"v1.2.3"`, "1203", "1201")},
		{name: "above latest", body: `{"minimum_version_code":1300}`, scan: androidPolicySettingsScan(`"v1.2.3"`, "1203", "1201")},
		{name: "positive without latest", body: `{"minimum_version_code":1}`, scan: androidPolicySettingsScan("", "", "")},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var execCalls int
			old := db.Pool
			db.Pool = &MockDB{
				queryRowScanFn: test.scan,
				ExecFunc: func(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
					execCalls++
					return pgconn.NewCommandTag("INSERT 0 1"), nil
				},
			}
			t.Cleanup(func() { db.Pool = old })

			request := withTeacher(httptest.NewRequest(http.MethodPut, "/api/teacher/android-update-policy", strings.NewReader(test.body)), teacherCtx{ID: uuid.New(), Role: "dev"})
			recorder := httptest.NewRecorder()
			HandleTeacherSetAndroidUpdatePolicy(recorder, request)
			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400", recorder.Code)
			}
			if execCalls != 0 {
				t.Fatalf("execCalls = %d, invalid policy must not persist", execCalls)
			}
		})
	}
}

func TestSetAndroidUpdatePolicyIgnoresAttemptToChangeLatest(t *testing.T) {
	var sql string
	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFn: androidPolicySettingsScan(`"v1.2.3"`, "1203", "1201"),
		ExecFunc: func(_ context.Context, query string, _ ...any) (pgconn.CommandTag, error) {
			sql = query
			return pgconn.NewCommandTag("INSERT 0 1"), nil
		},
	}
	t.Cleanup(func() { db.Pool = old })

	request := withTeacher(httptest.NewRequest(http.MethodPut, "/api/teacher/android-update-policy", strings.NewReader(`{"minimum_version_code":1202,"latest_version_code":9999,"latest_release":"v9.9.9"}`)), teacherCtx{ID: uuid.New(), Role: "dev"})
	recorder := httptest.NewRecorder()
	HandleTeacherSetAndroidUpdatePolicy(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, response = %s", recorder.Code, recorder.Body.String())
	}
	if strings.Contains(sql, "android_latest") {
		t.Fatalf("minimum update SQL attempted to write latest metadata: %s", sql)
	}
}
