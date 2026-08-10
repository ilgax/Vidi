package api

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"core/internal/db"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func identityCertFor(t *testing.T, id uuid.UUID) string {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: id.String()},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

// mdmWebhookSig sets a valid X-Hmac-Signature header on req for the given body.
func mdmWebhookSig(req *http.Request, body, key string) {
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write([]byte(body))
	req.Header.Set("X-Hmac-Signature", base64.StdEncoding.EncodeToString(mac.Sum(nil)))
}

func TestHandleMdmEventMissingKey(t *testing.T) {
	oldKey := nanomdmWebhookKey
	nanomdmWebhookKey = "secret"
	defer func() { nanomdmWebhookKey = oldKey }()

	body := `{}`
	req := httptest.NewRequest(http.MethodPost, "/api/mdm/event", bodyFromString(body))
	w := httptest.NewRecorder()

	HandleMdmEvent(w, req)

	if w.Code != http.StatusUnauthorized {
		t.Errorf("expected status 401, got %d", w.Code)
	}
}

func TestHandleMdmEventBadSignature(t *testing.T) {
	oldKey := nanomdmWebhookKey
	nanomdmWebhookKey = "secret"
	defer func() { nanomdmWebhookKey = oldKey }()

	body := `{"topic":"mdm.Authenticate","checkin_event":{"enrollment_id":"test-udid"}}`
	req := httptest.NewRequest(http.MethodPost, "/api/mdm/event", bodyFromString(body))
	req.Header.Set("X-Hmac-Signature", base64.StdEncoding.EncodeToString([]byte("bad-signature")))
	w := httptest.NewRecorder()

	HandleMdmEvent(w, req)

	if w.Code != http.StatusUnauthorized {
		t.Errorf("expected status 401 for bad signature, got %d", w.Code)
	}
}

func TestHandleMdmEventProcessingFailureRequestsRetry(t *testing.T) {
	oldKey := nanomdmWebhookKey
	nanomdmWebhookKey = "secret"
	defer func() { nanomdmWebhookKey = oldKey }()

	body := `{"topic":"mdm.Authenticate","checkin_event":{"enrollment_id":"test-udid"}}`
	req := httptest.NewRequest(http.MethodPost, "/api/mdm/event", bodyFromString(body))
	mdmWebhookSig(req, body, "secret")
	w := httptest.NewRecorder()

	mock := &MockDB{
		queryRowScanFn: func(dest ...any) error {
			return &SimpleError{msg: "no rows"}
		},
	}
	origPool := db.Pool
	origNanoPool := db.NanoMDMPool
	db.Pool = mock
	db.NanoMDMPool = mock
	defer func() {
		db.Pool = origPool
		db.NanoMDMPool = origNanoPool
	}()

	HandleMdmEvent(w, req)

	if w.Code != http.StatusServiceUnavailable {
		t.Errorf("expected status 503, got %d", w.Code)
	}
}

func TestHandleMdmEventProcessingSuccess(t *testing.T) {
	oldKey := nanomdmWebhookKey
	nanomdmWebhookKey = "secret"
	defer func() { nanomdmWebhookKey = oldKey }()

	body := `{"topic":"mdm.TokenUpdate","checkin_event":{"enrollment_id":"test-udid"}}`
	req := httptest.NewRequest(http.MethodPost, "/api/mdm/event", bodyFromString(body))
	mdmWebhookSig(req, body, "secret")
	w := httptest.NewRecorder()

	origPool := db.Pool
	db.Pool = &MockDB{}
	defer func() { db.Pool = origPool }()

	HandleMdmEvent(w, req)

	if w.Code != http.StatusOK {
		t.Errorf("expected status 200, got %d", w.Code)
	}
}

func TestHandleMdmEventZeroRowUpdateRequestsRetry(t *testing.T) {
	oldKey := nanomdmWebhookKey
	nanomdmWebhookKey = "secret"
	defer func() { nanomdmWebhookKey = oldKey }()

	body := `{"topic":"mdm.TokenUpdate","checkin_event":{"enrollment_id":"missing-udid"}}`
	req := httptest.NewRequest(http.MethodPost, "/api/mdm/event", bodyFromString(body))
	mdmWebhookSig(req, body, "secret")
	w := httptest.NewRecorder()

	origPool := db.Pool
	db.Pool = &MockDB{
		ExecFunc: func(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
			return pgconn.NewCommandTag("UPDATE 0"), nil
		},
	}
	defer func() { db.Pool = origPool }()

	HandleMdmEvent(w, req)

	if w.Code != http.StatusServiceUnavailable {
		t.Errorf("expected status 503, got %d", w.Code)
	}
}

func TestHandleMdmEventAcceptsValidPayloadAboveLegacyLimit(t *testing.T) {
	oldKey := nanomdmWebhookKey
	nanomdmWebhookKey = "secret"
	defer func() { nanomdmWebhookKey = oldKey }()

	body := `{"topic":"mdm.Connect","checkin_event":{"enrollment_id":"missing-udid"},"padding":"` + strings.Repeat("x", 70*1024) + `"}`
	req := httptest.NewRequest(http.MethodPost, "/api/mdm/event", bodyFromString(body))
	mdmWebhookSig(req, body, "secret")
	w := httptest.NewRecorder()
	origPool := db.Pool
	db.Pool = &MockDB{}
	defer func() { db.Pool = origPool }()

	HandleMdmEvent(w, req)
	if w.Code == http.StatusRequestEntityTooLarge {
		t.Fatalf("valid webhook above 64 KiB was rejected by the legacy body limit")
	}
}

func TestHandleMdmEventRejectsPayloadAboveFourMiB(t *testing.T) {
	oldKey := nanomdmWebhookKey
	nanomdmWebhookKey = "secret"
	defer func() { nanomdmWebhookKey = oldKey }()

	body := strings.Repeat("x", int(maxNanoWebhookBody)+1)
	req := httptest.NewRequest(http.MethodPost, "/api/mdm/event", bodyFromString(body))
	mdmWebhookSig(req, body, "secret")
	w := httptest.NewRecorder()
	HandleMdmEvent(w, req)
	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized webhook status = %d, want 413", w.Code)
	}
}

func TestHandleMdmEventEmptyEnrollmentID(t *testing.T) {
	oldKey := nanomdmWebhookKey
	nanomdmWebhookKey = "secret"
	defer func() { nanomdmWebhookKey = oldKey }()

	body := `{"topic":"mdm.Connect","acknowledge_event":{"enrollment_id":""}}`
	req := httptest.NewRequest(http.MethodPost, "/api/mdm/event", bodyFromString(body))
	mdmWebhookSig(req, body, "secret")
	w := httptest.NewRecorder()

	HandleMdmEvent(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("expected status 400 for empty enrollment_id, got %d", w.Code)
	}
}

func TestHandleMdmEventUnknownTopic(t *testing.T) {
	oldKey := nanomdmWebhookKey
	nanomdmWebhookKey = "secret"
	defer func() { nanomdmWebhookKey = oldKey }()

	body := `{"topic":"mdm.Unknown","enrollment_id":"test-udid"}`
	req := httptest.NewRequest(http.MethodPost, "/api/mdm/event", bodyFromString(body))
	mdmWebhookSig(req, body, "secret")
	w := httptest.NewRecorder()

	mock := &MockDB{}
	origPool := db.Pool
	db.Pool = mock
	defer func() { db.Pool = origPool }()

	HandleMdmEvent(w, req)

	if w.Code != http.StatusOK {
		t.Errorf("expected status 200 for unknown topic, got %d", w.Code)
	}
}

func TestHandleAuthenticateConsumesReservedTokenAtomically(t *testing.T) {
	preDeviceID := uuid.New()
	studentID := uuid.New()
	certPEM := identityCertFor(t, preDeviceID)
	consumeCalls := 0

	origPool := db.Pool
	origNanoPool := db.NanoMDMPool
	defer func() {
		db.Pool = origPool
		db.NanoMDMPool = origNanoPool
	}()
	db.NanoMDMPool = &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			if !strings.Contains(sql, "FROM devices") || strings.Contains(sql, "nano_devices") {
				t.Errorf("unexpected NanoMDM certificate query: %s", sql)
			}
			return &MockRow{ScanFunc: func(dest ...any) error {
				*dest[0].(*string) = certPEM
				return nil
			}}
		},
	}
	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			consumeCalls++
			for _, required := range []string{
				"reserved_at IS NOT NULL",
				"used_at IS NULL",
				"FOR UPDATE",
				"INSERT INTO devices",
				"UPDATE enrollment_tokens",
			} {
				if !strings.Contains(sql, required) {
					t.Errorf("atomic consume query missing %q", required)
				}
			}
			return &MockRow{ScanFunc: func(dest ...any) error {
				if consumeCalls > 1 {
					return &SimpleError{msg: "reservation already consumed"}
				}
				*dest[0].(*uuid.UUID) = studentID
				return nil
			}}
		},
	}

	if err := handleAuthenticate(context.Background(), "test-udid"); err != nil {
		t.Fatalf("first Authenticate should consume the reservation: %v", err)
	}
	if err := handleAuthenticate(context.Background(), "test-udid"); err == nil {
		t.Fatal("second Authenticate should reject the consumed reservation")
	}
	if consumeCalls != 2 {
		t.Fatalf("expected one consume attempt per Authenticate, got %d", consumeCalls)
	}
}

func TestHandleAuthenticateReEnrollWithExistingDevice(t *testing.T) {
	preDeviceID := uuid.New()
	studentID := uuid.New()
	certPEM := identityCertFor(t, preDeviceID)

	origPool := db.Pool
	origNanoPool := db.NanoMDMPool
	defer func() {
		db.Pool = origPool
		db.NanoMDMPool = origNanoPool
	}()
	db.NanoMDMPool = &MockDB{
		queryRowScanFn: func(dest ...any) error {
			*dest[0].(*string) = certPEM
			return nil
		},
	}
	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			// Token is still eligible (unused) and a device row already exists.
			// The query must consume the token and return student_id regardless
			// of the ON CONFLICT DO NOTHING on the devices insert.
			if !strings.Contains(sql, "ON CONFLICT DO NOTHING") {
				t.Errorf("consume query should ensure device via ON CONFLICT DO NOTHING: %s", sql)
			}
			return &MockRow{ScanFunc: func(dest ...any) error {
				*dest[0].(*uuid.UUID) = studentID
				return nil
			}}
		},
	}

	if err := handleAuthenticate(context.Background(), "test-udid"); err != nil {
		t.Fatalf("Authenticate should allow re-enrollment of an existing device: %v", err)
	}
}

func TestHandleInternalDeviceLockInvalidID(t *testing.T) {
	origKey := internalApiKey
	internalApiKey = "test-internal-key"
	defer func() { internalApiKey = origKey }()

	r := chi.NewRouter()
	r.Post("/internal/device/{id}/lock", HandleInternalDeviceLock)

	req := httptest.NewRequest(http.MethodPost, "/internal/device/not-a-uuid/lock", nil)
	req.Header.Set("X-Internal-Key", "test-internal-key")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("expected status 400, got %d", w.Code)
	}
}

func TestHandleInternalDeviceLockDeviceNotFound(t *testing.T) {
	origKey := internalApiKey
	internalApiKey = "test-internal-key"
	defer func() { internalApiKey = origKey }()

	mock := &MockDB{
		queryRowScanFn: func(dest ...any) error {
			return &SimpleError{msg: "no rows"}
		},
	}
	origPool := db.Pool
	db.Pool = mock
	defer func() { db.Pool = origPool }()

	oldAPIURL := nanomdmApiUrl
	nanomdmApiUrl = "http://127.0.0.1:9999"
	defer func() { nanomdmApiUrl = oldAPIURL }()
	_ = os.Setenv("NANOMDM_API_KEY", "test-key")
	defer func() { _ = os.Unsetenv("NANOMDM_API_KEY") }()
	nanomdmApiKey = "test-key"

	r := chi.NewRouter()
	r.Post("/internal/device/{id}/lock", HandleInternalDeviceLock)

	deviceID := uuid.New()
	req := httptest.NewRequest(http.MethodPost, "/internal/device/"+deviceID.String()+"/lock", nil)
	req.Header.Set("X-Internal-Key", "test-internal-key")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusNotFound {
		t.Errorf("expected status 404, got %d", w.Code)
	}
}

func TestHandleInternalDeviceLock_iOS_EnqueueContract(t *testing.T) {
	origKey := internalApiKey
	internalApiKey = "test-internal-key"
	defer func() { internalApiKey = origKey }()

	// Fake NanoMDM asserting POST /v1/enqueue/{udid} with an XML DeviceLock
	// command plist body (NanoMDM v0.9.0 enqueue contract).
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("expected POST, got %s", r.Method)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if r.URL.Path != "/v1/enqueue/udi-ios" {
			t.Errorf("unexpected enqueue path: %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{
			"<string>DeviceLock</string>",
			"<key>Command</key>",
			"<key>CommandUUID</key>",
		} {
			if !bytes.Contains(body, []byte(want)) {
				t.Errorf("DeviceLock plist body missing %q: %s", want, body)
			}
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	oldURL := nanomdmApiUrl
	oldKey := nanomdmApiKey
	nanomdmApiUrl = srv.URL
	nanomdmApiKey = "test-key"
	defer func() {
		nanomdmApiUrl = oldURL
		nanomdmApiKey = oldKey
	}()

	oldPool := db.Pool
	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			if strings.Contains(sql, "SELECT EXISTS") {
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(*bool) = false
					return nil
				}}
			}
			return &MockRow{ScanFunc: func(dest ...any) error {
				*dest[0].(*string) = "udi-ios"
				*dest[1].(*string) = "ios"
				*dest[2].(**string) = nil
				return nil
			}}
		},
	}
	defer func() { db.Pool = oldPool }()

	r := chi.NewRouter()
	r.Post("/internal/device/{id}/lock", HandleInternalDeviceLock)

	deviceID := uuid.New()
	req := httptest.NewRequest(http.MethodPost, "/internal/device/"+deviceID.String()+"/lock", nil)
	req.Header.Set("X-Internal-Key", "test-internal-key")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Errorf("expected status 200, got %d", w.Code)
	}
}

func TestHandleInternalDeviceUnlockInvalidID(t *testing.T) {
	origKey := internalApiKey
	internalApiKey = "test-internal-key"
	defer func() { internalApiKey = origKey }()

	r := chi.NewRouter()
	r.Post("/internal/device/{id}/unlock", HandleInternalDeviceUnlock)

	req := httptest.NewRequest(http.MethodPost, "/internal/device/not-a-uuid/unlock", nil)
	req.Header.Set("X-Internal-Key", "test-internal-key")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("expected status 400, got %d", w.Code)
	}
}

func TestHandleInternalDeviceUnlockDeviceNotFound(t *testing.T) {
	origKey := internalApiKey
	internalApiKey = "test-internal-key"
	defer func() { internalApiKey = origKey }()

	mock := &MockDB{
		queryRowScanFn: func(dest ...any) error {
			return &SimpleError{msg: "no rows"}
		},
	}
	origPool := db.Pool
	db.Pool = mock
	defer func() { db.Pool = origPool }()

	r := chi.NewRouter()
	r.Post("/internal/device/{id}/unlock", HandleInternalDeviceUnlock)

	deviceID := uuid.New()
	req := httptest.NewRequest(http.MethodPost, "/internal/device/"+deviceID.String()+"/unlock", nil)
	req.Header.Set("X-Internal-Key", "test-internal-key")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Errorf("expected status 200 when device not found, got %d", w.Code)
	}
}

func TestMdmEventEnrollmentIDFallsBackToNestedIdentifiers(t *testing.T) {
	checkin := MdmEvent{
		CheckinEvent: &MdmEnrollmentEvent{UDID: "checkin-udid"},
	}
	if got := checkin.enrollmentID(); got != "checkin-udid" {
		t.Fatalf("expected check-in UDID fallback, got %q", got)
	}

	ack := MdmEvent{
		AcknowledgeEvent: &MdmAcknowledgeInfo{
			IDs: &struct {
				ID string `json:"id"`
			}{ID: "nested-enrollment"},
		},
	}
	if got := ack.enrollmentID(); got != "nested-enrollment" {
		t.Fatalf("expected acknowledge ids.id fallback, got %q", got)
	}
}
