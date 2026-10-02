package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"core/internal/db"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
)

// ── Shared test helpers (available to all _test.go files in package api) ──────

// FuncRows implements pgx.Rows via per-row scan functions.
// Each scan function is called in order as Next()/Scan() are invoked.
type FuncRows struct {
	scanFns []func(dest ...any) error
	idx     int
}

func (r *FuncRows) Close()                                       {}
func (r *FuncRows) Err() error                                   { return nil }
func (r *FuncRows) CommandTag() pgconn.CommandTag                { return pgconn.NewCommandTag("SELECT") }
func (r *FuncRows) FieldDescriptions() []pgconn.FieldDescription { return nil }
func (r *FuncRows) Next() bool                                   { return r.idx < len(r.scanFns) }
func (r *FuncRows) Scan(dest ...any) error {
	fn := r.scanFns[r.idx]
	r.idx++
	return fn(dest...)
}
func (r *FuncRows) Values() ([]any, error) { return nil, nil }
func (r *FuncRows) RawValues() [][]byte    { return nil }
func (r *FuncRows) Conn() *pgx.Conn        { return nil }

// makeJWT creates a signed HS256 JWT with the given user ID and signing secret.
func makeJWT(tb testing.TB, userID uuid.UUID, secret string) string {
	return makeJWTWithVersion(tb, userID, secret, 0)
}

func makeJWTWithVersion(tb testing.TB, userID uuid.UUID, secret string, authVersion int) string {
	tb.Helper()
	tok := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"sub": userID.String(),
		"exp": time.Now().Add(time.Hour).Unix(),
		"ver": authVersion,
	})
	signed, err := tok.SignedString([]byte(secret))
	if err != nil {
		tb.Fatalf("makeJWT: %v", err)
	}
	return signed
}

// withTeacher returns a copy of r with the teacher context injected.
// Use this to test handlers directly, bypassing RequireTeacher.
func withTeacher(r *http.Request, t teacherCtx) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), ctxTeacherKey{}, t))
}

// ── Middleware tests ──────────────────────────────────────────────────────────

// sentinelHandler replies 200 to signal the middleware passed.
var sentinelHandler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusOK)
})

func TestRequireTeacher_MissingAuth(t *testing.T) {
	t.Parallel()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	RequireTeacher(sentinelHandler).ServeHTTP(rec, req)
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
}

func TestRequireTeacher_MalformedAuth(t *testing.T) {
	t.Parallel()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Authorization", "Token somethingelse")
	rec := httptest.NewRecorder()
	RequireTeacher(sentinelHandler).ServeHTTP(rec, req)
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
}

func TestRequireTeacher_InvalidJWT(t *testing.T) {
	t.Setenv("SECRET_KEY", "test-secret")
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Authorization", "Bearer not-a-valid-jwt")
	rec := httptest.NewRecorder()
	RequireTeacher(sentinelHandler).ServeHTTP(rec, req)
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
}

func TestValidateJWTokenRejectsUnissuedShapes(t *testing.T) {
	t.Setenv("SECRET_KEY", "test-secret")
	uid := uuid.New()
	sign := func(method jwt.SigningMethod, claims jwt.MapClaims, secret string) string {
		t.Helper()
		raw, err := jwt.NewWithClaims(method, claims).SignedString([]byte(secret))
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	exp := time.Now().Add(time.Hour).Unix()

	_, err := validateJWToken(sign(jwt.SigningMethodHS256, jwt.MapClaims{"sub": uid.String(), "ver": 0, "exp": exp}, "test-secret"))
	assert.NoError(t, err)

	_, err = validateJWToken(sign(jwt.SigningMethodHS256, jwt.MapClaims{"sub": uid.String(), "ver": 0}, "test-secret"))
	assert.Error(t, err, "token without exp must be rejected")

	_, err = validateJWToken(sign(jwt.SigningMethodHS512, jwt.MapClaims{"sub": uid.String(), "ver": 0, "exp": exp}, "test-secret"))
	assert.Error(t, err, "only HS256 is issued by Admin")

	t.Setenv("SECRET_KEY", "")
	_, err = validateJWToken(sign(jwt.SigningMethodHS256, jwt.MapClaims{"sub": uid.String(), "ver": 0, "exp": exp}, ""))
	assert.Error(t, err, "an unset secret must not validate empty-key signatures")
}

func TestRequireTeacher_UserNotFound(t *testing.T) {
	t.Setenv("SECRET_KEY", "test-secret")
	uid := uuid.New()
	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFn: func(_ ...any) error { return pgx.ErrNoRows },
	}
	defer func() { db.Pool = old }()

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Authorization", "Bearer "+makeJWT(t, uid, "test-secret"))
	rec := httptest.NewRecorder()
	RequireTeacher(sentinelHandler).ServeHTTP(rec, req)
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
}

func TestRequireTeacher_DatabaseUnavailable(t *testing.T) {
	t.Setenv("SECRET_KEY", "test-secret")
	old := db.Pool
	defer func() { db.Pool = old }()
	for _, dbErr := range []error{
		&pgconn.PgError{Code: "53300", Message: "sorry, too many clients already"},
		context.DeadlineExceeded,
	} {
		t.Run(dbErr.Error(), func(t *testing.T) {
			db.Pool = &MockDB{queryRowScanFn: func(_ ...any) error { return dbErr }}
			called := false
			handler := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true })
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.Header.Set("Authorization", "Bearer "+makeJWT(t, uuid.New(), "test-secret"))
			rec := httptest.NewRecorder()
			RequireTeacher(handler).ServeHTTP(rec, req)
			assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
			assert.Equal(t, "5", rec.Header().Get("Retry-After"))
			assert.Equal(t, "authentication temporarily unavailable\n", rec.Body.String())
			assert.False(t, called, "database failure must not grant access")
		})
	}
}

func TestRequireTeacher_UserInactive(t *testing.T) {
	t.Setenv("SECRET_KEY", "test-secret")
	uid := uuid.New()
	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFn: func(dest ...any) error {
			*dest[0].(*string) = "teacher"
			*dest[1].(*bool) = false
			*dest[2].(*int) = 0
			return nil
		},
	}
	defer func() { db.Pool = old }()

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Authorization", "Bearer "+makeJWT(t, uid, "test-secret"))
	rec := httptest.NewRecorder()
	RequireTeacher(sentinelHandler).ServeHTTP(rec, req)
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
}

func TestRequireTeacher_StudentRole(t *testing.T) {
	t.Setenv("SECRET_KEY", "test-secret")
	uid := uuid.New()
	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFn: func(dest ...any) error {
			*dest[0].(*string) = "student"
			*dest[1].(*bool) = true
			*dest[2].(*int) = 0
			return nil
		},
	}
	defer func() { db.Pool = old }()

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Authorization", "Bearer "+makeJWT(t, uid, "test-secret"))
	rec := httptest.NewRecorder()
	RequireTeacher(sentinelHandler).ServeHTTP(rec, req)
	assert.Equal(t, http.StatusForbidden, rec.Code)
}

func TestRequireTeacher_TeacherOK(t *testing.T) {
	t.Setenv("SECRET_KEY", "test-secret")
	uid := uuid.New()
	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFn: func(dest ...any) error {
			*dest[0].(*string) = "teacher"
			*dest[1].(*bool) = true
			*dest[2].(*int) = 0
			return nil
		},
	}
	defer func() { db.Pool = old }()

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Authorization", "Bearer "+makeJWT(t, uid, "test-secret"))
	rec := httptest.NewRecorder()
	RequireTeacher(sentinelHandler).ServeHTTP(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)
}

func TestRequireTeacher_DevOK(t *testing.T) {
	t.Setenv("SECRET_KEY", "test-secret")
	uid := uuid.New()
	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFn: func(dest ...any) error {
			*dest[0].(*string) = "dev"
			*dest[1].(*bool) = true
			*dest[2].(*int) = 0
			return nil
		},
	}
	defer func() { db.Pool = old }()

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Authorization", "Bearer "+makeJWT(t, uid, "test-secret"))
	rec := httptest.NewRecorder()
	RequireTeacher(sentinelHandler).ServeHTTP(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)
}

func TestRequireTeacher_DevImpersonatesTeacher(t *testing.T) {
	t.Setenv("SECRET_KEY", "test-secret")
	devID := uuid.New()
	teacherID := uuid.New()
	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFns: []func(dest ...any) error{
			func(dest ...any) error {
				*dest[0].(*string) = "dev"
				*dest[1].(*bool) = true
				*dest[2].(*int) = 0
				return nil
			},
			func(dest ...any) error {
				*dest[0].(*string) = "teacher"
				*dest[1].(*bool) = true
				return nil
			},
		},
	}
	defer func() { db.Pool = old }()

	var got teacherCtx
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = teacherFromCtx(r.Context())
		w.WriteHeader(http.StatusOK)
	})
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Authorization", "Bearer "+makeJWT(t, devID, "test-secret"))
	req.Header.Set("X-Impersonate", teacherID.String())
	rec := httptest.NewRecorder()

	RequireTeacher(handler).ServeHTTP(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, teacherID, got.ID)
	assert.Equal(t, "teacher", got.Role)
	assert.Equal(t, devID, got.ActorID)
	assert.Equal(t, "dev", got.ActorRole)
}

func TestRequireTeacher_DevCannotImpersonateStudent(t *testing.T) {
	t.Setenv("SECRET_KEY", "test-secret")
	devID := uuid.New()
	studentID := uuid.New()
	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFns: []func(dest ...any) error{
			func(dest ...any) error {
				*dest[0].(*string) = "dev"
				*dest[1].(*bool) = true
				*dest[2].(*int) = 0
				return nil
			},
			func(dest ...any) error {
				*dest[0].(*string) = "student"
				*dest[1].(*bool) = true
				return nil
			},
		},
	}
	defer func() { db.Pool = old }()

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Authorization", "Bearer "+makeJWT(t, devID, "test-secret"))
	req.Header.Set("X-Impersonate", studentID.String())
	rec := httptest.NewRecorder()

	RequireTeacher(sentinelHandler).ServeHTTP(rec, req)

	assert.Equal(t, http.StatusForbidden, rec.Code)
}

func TestRequireTeacher_StaleTokenVersion(t *testing.T) {
	t.Setenv("SECRET_KEY", "test-secret")
	uid := uuid.New()
	old := db.Pool
	db.Pool = &MockDB{
		queryRowScanFn: func(dest ...any) error {
			*dest[0].(*string) = "teacher"
			*dest[1].(*bool) = true
			*dest[2].(*int) = 2
			return nil
		},
	}
	defer func() { db.Pool = old }()

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Authorization", "Bearer "+makeJWTWithVersion(t, uid, "test-secret", 1))
	rec := httptest.NewRecorder()
	RequireTeacher(sentinelHandler).ServeHTTP(rec, req)
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
}

// ── deviceOwned tests ─────────────────────────────────────────────────────────

func TestDeviceOwned_Dev(t *testing.T) {
	t.Parallel()
	owns, err := deviceOwned(context.Background(), &MockDB{}, uuid.New(), teacherCtx{Role: "dev"})
	assert.NoError(t, err)
	assert.True(t, owns)
}

func TestDeviceOwned_TeacherOwns(t *testing.T) {
	t.Parallel()
	teacherID := uuid.New()
	mock := &MockDB{
		queryRowScanFn: func(dest ...any) error {
			*dest[0].(*uuid.UUID) = teacherID
			return nil
		},
	}
	owns, err := deviceOwned(context.Background(), mock, uuid.New(), teacherCtx{ID: teacherID, Role: "teacher"})
	assert.NoError(t, err)
	assert.True(t, owns)
}

func TestDeviceOwned_TeacherNotOwns(t *testing.T) {
	t.Parallel()
	teacherID := uuid.New()
	mock := &MockDB{
		queryRowScanFn: func(dest ...any) error {
			*dest[0].(*uuid.UUID) = uuid.New() // different teacher
			return nil
		},
	}
	owns, err := deviceOwned(context.Background(), mock, uuid.New(), teacherCtx{ID: teacherID, Role: "teacher"})
	assert.NoError(t, err)
	assert.False(t, owns)
}

func TestDeviceOwned_DBError(t *testing.T) {
	t.Parallel()
	mock := &MockDB{
		queryRowScanFn: func(_ ...any) error { return &SimpleError{msg: "db error"} },
	}
	owns, err := deviceOwned(context.Background(), mock, uuid.New(), teacherCtx{Role: "teacher"})
	assert.Error(t, err)
	assert.False(t, owns)
}

// ── auditEvent tests ──────────────────────────────────────────────────────────

func TestAuditEvent_OK(t *testing.T) {
	old := db.Pool
	db.Pool = &MockDB{
		ExecFunc: func(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
			return pgconn.NewCommandTag("INSERT 0 1"), nil
		},
	}
	defer func() { db.Pool = old }()
	// Must not panic.
	auditEvent(context.Background(), "actor-id", "teacher", "device_lock", "device", "device-id")
}

func TestAuditEvent_TableMissing(t *testing.T) {
	old := db.Pool
	db.Pool = &MockDB{
		ExecFunc: func(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
			return pgconn.CommandTag{}, &SimpleError{msg: "relation does not exist"}
		},
	}
	defer func() { db.Pool = old }()
	// Must log and not panic.
	auditEvent(context.Background(), "actor-id", "teacher", "device_lock", "device", "device-id")
}

func TestAuditEventWithDB_V121UsesCapturedPool(t *testing.T) {
	capturedCalled := false
	globalCalled := false
	captured := &MockDB{
		ExecFunc: func(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
			capturedCalled = true
			return pgconn.NewCommandTag("INSERT 0 1"), nil
		},
	}

	old := db.Pool
	db.Pool = &MockDB{
		ExecFunc: func(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
			globalCalled = true
			return pgconn.NewCommandTag("INSERT 0 1"), nil
		},
	}
	defer func() { db.Pool = old }()

	auditEventWithDB(context.Background(), captured, "actor-id", "teacher", "device_lock", "device", "device-id")

	assert.True(t, capturedCalled)
	assert.False(t, globalCalled)
}

// ── writeJSON tests ───────────────────────────────────────────────────────────

func TestWriteJSON(t *testing.T) {
	t.Parallel()
	rec := httptest.NewRecorder()
	writeJSON(rec, http.StatusCreated, map[string]string{"hello": "world"})
	assert.Equal(t, http.StatusCreated, rec.Code)
	assert.Contains(t, rec.Header().Get("Content-Type"), "application/json")
	assert.Contains(t, rec.Body.String(), `"hello"`)
	assert.Contains(t, rec.Body.String(), `"data"`)
}
