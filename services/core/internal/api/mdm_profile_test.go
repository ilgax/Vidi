package api

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"fmt"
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

func resetMdmProfileEnv() {
	_ = os.Setenv("CA_CERT_PEM", "")
	_ = os.Setenv("CA_KEY_PEM", "")
	_ = os.Setenv("CA_CERT_PATH", "")
	_ = os.Setenv("CA_KEY_PATH", "")
	_ = os.Setenv("DNS_DOMAIN", "dns.test.local")
	_ = os.Setenv("MDM_SERVER_URL", "https://mdm.test.local")
	_ = os.Setenv("MDM_PUSH_TOPIC", "com.apple.mgmt.External.test")
	caCertPEM = ""
	caKeyPEM = ""
	dnsDomain = os.Getenv("DNS_DOMAIN")
	mdmServerURL = os.Getenv("MDM_SERVER_URL")
	mdmPushTopic = os.Getenv("MDM_PUSH_TOPIC")
}

func generateTestCA() (certPEM, keyPEM string, err error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return "", "", err
	}

	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject: pkix.Name{
			CommonName:   "Vidi Test CA",
			Organization: []string{"Vidi Test"},
		},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(365 * 24 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}

	certDER, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return "", "", err
	}

	certPEM = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certDER}))
	keyBytes, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return "", "", err
	}
	keyPEM = string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyBytes}))

	return certPEM, keyPEM, nil
}

func TestP12PasswordFor(t *testing.T) {
	t.Parallel()

	_ = os.Setenv("SECRET_KEY", "test-secret-key")
	id := "a1b2c3d4-e5f6-7890-abcd-ef1234567890"
	got := p12PasswordFor(id)
	if got == id || got == "a1b2c3d4e5f67890abcdef1234567890" {
		t.Errorf("p12PasswordFor should be HMAC-derived, not plain UUID: got %q", got)
	}
	if len(got) != 64 {
		t.Errorf("p12PasswordFor should be 64 hex chars (SHA-256): got %d", len(got))
	}

	got2 := p12PasswordFor(id)
	if got != got2 {
		t.Errorf("p12PasswordFor must be deterministic: %q != %q", got, got2)
	}
}

func TestGetProfileStrings_En(t *testing.T) {
	t.Parallel()

	s := getProfileStrings("en")
	if s.mdmDisplayName != "Device Management" {
		t.Errorf("expected English MDM display name")
	}
}

func TestGetProfileStrings_Tr(t *testing.T) {
	t.Parallel()

	s := getProfileStrings("tr")
	if s.mdmDisplayName != "Cihaz Yönetimi" {
		t.Errorf("expected Turkish MDM display name, got %q", s.mdmDisplayName)
	}
}

func TestMdmPushTopicStr_Empty(t *testing.T) {
	t.Parallel()

	original := mdmPushTopic
	defer func() { mdmPushTopic = original }()
	mdmPushTopic = ""
	got := mdmPushTopicStr()
	if got != "" {
		t.Errorf("expected empty string, got %q", got)
	}
}

func TestMdmPushTopicStr_Set(t *testing.T) {
	original := mdmPushTopic
	defer func() { mdmPushTopic = original }()
	mdmPushTopic = "com.apple.mgmt.External.test"
	got := mdmPushTopicStr()
	if !strings.Contains(got, "Topic") || !strings.Contains(got, mdmPushTopic) {
		t.Errorf("expected Topic key, got %q", got)
	}
}

func TestGenerateDeviceP12(t *testing.T) {
	certPEM, keyPEM, err := generateTestCA()
	if err != nil {
		t.Fatalf("failed to generate test CA: %v", err)
	}

	originalCert := caCertPEM
	originalKey := caKeyPEM
	defer func() { caCertPEM = originalCert; caKeyPEM = originalKey }()
	caCertPEM = certPEM
	caKeyPEM = keyPEM

	preDeviceID := uuid.New()
	p12Bytes, err := generateDeviceP12(preDeviceID)
	if err != nil {
		t.Fatalf("generateDeviceP12 failed: %v", err)
	}
	if len(p12Bytes) == 0 {
		t.Fatal("expected non-empty P12 output")
	}
}

func TestGenerateDeviceP12_NoCA(t *testing.T) {
	originalCert := caCertPEM
	originalKey := caKeyPEM
	defer func() { caCertPEM = originalCert; caKeyPEM = originalKey }()
	caCertPEM = ""
	caKeyPEM = ""

	_, err := generateDeviceP12(uuid.New())
	if err == nil {
		t.Fatal("expected error when CA not configured")
	}
}

func TestGenerateDeviceP12_BadPEM(t *testing.T) {
	originalCert := caCertPEM
	originalKey := caKeyPEM
	defer func() { caCertPEM = originalCert; caKeyPEM = originalKey }()
	caCertPEM = "not-valid-pem"
	caKeyPEM = "not-valid-pem"

	_, err := generateDeviceP12(uuid.New())
	if err == nil {
		t.Fatal("expected error with invalid PEM")
	}
}

func TestGenerateProfileXML(t *testing.T) {
	resetMdmProfileEnv()

	preDeviceID := uuid.New()
	studentName := "Test Student"
	identityP12 := []byte("fake-p12-data")

	xml := generateProfileXML(preDeviceID, studentName, identityP12, "en")

	checks := []string{
		"<?xml version=\"1.0\"",
		"Configuration",
		"com.apple.mdm",
		"com.apple.dnsSettings.managed",
		"com.apple.security.pkcs12",
		"Test Student",
		dnsDomain,
		mdmServerURL,
		base64.StdEncoding.EncodeToString(identityP12),
	}
	for _, check := range checks {
		if !strings.Contains(xml, check) {
			t.Errorf("profile XML missing: %q", check)
		}
	}

	// NanoMDM authenticates devices by the TLS identity certificate forwarded
	// through X-Ssl-Client-Cert (-cert-header), so the com.apple.mdm payload
	// must not request signed MDM messages.
	if strings.Contains(xml, "<key>SignMessage</key>") {
		t.Errorf("profile XML must not contain SignMessage when NanoMDM uses -cert-header")
	}

	// The MDM enrollment payload references the identity certificate payload.
	if !strings.Contains(xml, "<key>IdentityCertificateUUID</key>") {
		t.Errorf("profile XML missing IdentityCertificateUUID reference")
	}

	// The push topic is emitted when configured.
	if !strings.Contains(xml, "<key>Topic</key>") ||
		!strings.Contains(xml, "com.apple.mgmt.External.test") {
		t.Errorf("profile XML missing configured MDM push Topic")
	}
}

func TestGenerateProfileXML_MobileconfigStructure(t *testing.T) {
	resetMdmProfileEnv()

	var profile struct {
		PayloadType    string
		PayloadVersion any
		PayloadContent []map[string]any
	}
	if err := plistUnmarshal([]byte(generateProfileXML(uuid.New(), "Test Student", []byte("fake-p12-data"), "en")), &profile); err != nil {
		t.Fatalf("profile XML is not a plist: %v", err)
	}
	if profile.PayloadType != "Configuration" || fmt.Sprint(profile.PayloadVersion) != "1" {
		t.Fatalf("unexpected configuration metadata: type=%q version=%v", profile.PayloadType, profile.PayloadVersion)
	}
	if len(profile.PayloadContent) != 3 {
		t.Fatalf("expected exactly three Apple payloads, got %d", len(profile.PayloadContent))
	}

	var mdm, dns, identity map[string]any
	for _, payload := range profile.PayloadContent {
		switch payload["PayloadType"] {
		case "com.apple.mdm":
			mdm = payload
		case "com.apple.dnsSettings.managed":
			dns = payload
		case "com.apple.security.pkcs12":
			identity = payload
		}
		if fmt.Sprint(payload["PayloadVersion"]) != "1" {
			t.Errorf("payload %v has non-Apple PayloadVersion: %v", payload["PayloadType"], payload["PayloadVersion"])
		}
	}
	if mdm == nil || dns == nil || identity == nil {
		t.Fatalf("profile is missing one of MDM, DNS, and PKCS#12 payloads")
	}

	p12UUID, ok := identity["PayloadUUID"].(string)
	if !ok || p12UUID == "" {
		t.Fatal("PKCS#12 payload has no UUID")
	}
	if mdm["IdentityCertificateUUID"] != p12UUID {
		t.Fatalf("MDM identity reference = %v, want %s", mdm["IdentityCertificateUUID"], p12UUID)
	}
	dnsSettings, ok := dns["DNSSettings"].(map[string]any)
	if !ok {
		t.Fatalf("DNS payload has no DNSSettings dictionary: %#v", dns["DNSSettings"])
	}
	if dnsSettings["DNSProtocol"] != "HTTPS" || dnsSettings["ServerURL"] != "https://mdm.test.local/dns-query" {
		t.Fatalf("unexpected Managed DoH settings: %#v", dnsSettings)
	}
	if dnsSettings["PayloadCertificateUUID"] != p12UUID {
		t.Fatalf("DNS certificate reference = %v, want %s", dnsSettings["PayloadCertificateUUID"], p12UUID)
	}
	for _, forbidden := range []string{"ServerName", "HTTPExtraHeaders"} {
		if _, exists := dnsSettings[forbidden]; exists {
			t.Fatalf("HTTPS DNSSettings must not contain %s", forbidden)
		}
	}
}

func TestGenerateProfileXMLEscapesStudentName(t *testing.T) {
	resetMdmProfileEnv()

	profile := generateProfileXML(uuid.New(), "R&D <Admin>", []byte("fake-p12-data"), "en")

	if !strings.Contains(profile, "R&amp;D &lt;Admin&gt;") {
		t.Fatalf("profile XML did not escape student name: %s", profile)
	}
	if strings.Contains(profile, "R&D <Admin>") {
		t.Fatal("profile XML contains raw student name")
	}
}

func TestHandleMdmProfile_InvalidToken(t *testing.T) {
	resetMdmProfileEnv()

	originalPool := db.Pool
	defer func() { db.Pool = originalPool }()
	db.Pool = &MockDB{
		queryRowScanFns: []func(dest ...any) error{
			func(dest ...any) error {
				return &SimpleError{msg: "not found"}
			},
		},
	}

	req := httptest.NewRequest(http.MethodGet, "/api/mdm/profile/invalid-token", nil)
	req.Header.Set("Accept-Language", "en")
	w := httptest.NewRecorder()

	HandleMdmProfile(w, req)

	if w.Code != http.StatusNotFound {
		t.Errorf("expected 404, got %d", w.Code)
	}
}

func TestHandleMdmProfile_TokenExpired(t *testing.T) {
	resetMdmProfileEnv()

	originalPool := db.Pool
	defer func() { db.Pool = originalPool }()
	db.Pool = &MockDB{
		queryRowScanFns: []func(dest ...any) error{
			func(dest ...any) error {
				past := time.Now().Add(-1 * time.Hour)
				*(dest[3].(*time.Time)) = past
				return nil
			},
		},
	}

	req := httptest.NewRequest(http.MethodGet, "/api/mdm/profile/expired-token", nil)
	w := httptest.NewRecorder()

	HandleMdmProfile(w, req)

	if w.Code != http.StatusGone {
		t.Errorf("expected 410 for expired token, got %d", w.Code)
	}
}

func TestHandleMdmProfile_TokenAlreadyUsed(t *testing.T) {
	resetMdmProfileEnv()

	originalPool := db.Pool
	defer func() { db.Pool = originalPool }()
	db.Pool = &MockDB{
		queryRowScanFns: []func(dest ...any) error{
			func(dest ...any) error {
				now := time.Now()
				*(dest[2].(**time.Time)) = &now
				return nil
			},
		},
	}

	req := httptest.NewRequest(http.MethodGet, "/api/mdm/profile/used-token", nil)
	w := httptest.NewRecorder()

	HandleMdmProfile(w, req)

	if w.Code != http.StatusConflict {
		t.Errorf("expected 409, got %d", w.Code)
	}
}

func TestHandleMdmProfile_CANotConfigured(t *testing.T) {
	resetMdmProfileEnv()
	originalCert := caCertPEM
	originalKey := caKeyPEM
	defer func() { caCertPEM = originalCert; caKeyPEM = originalKey }()
	caCertPEM = ""
	caKeyPEM = ""

	originalPool := db.Pool
	defer func() { db.Pool = originalPool }()
	db.Pool = &MockDB{
		queryRowScanFn: func(dest ...any) error {
			*(dest[3].(*time.Time)) = time.Now().Add(1 * time.Hour)
			return nil
		},
		ExecFunc: func(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error) {
			return pgconn.NewCommandTag("UPDATE 0"), nil
		},
	}

	req := httptest.NewRequest(http.MethodGet, "/api/mdm/profile/valid-token", nil)
	w := httptest.NewRecorder()

	HandleMdmProfile(w, req)

	if w.Code != http.StatusServiceUnavailable {
		t.Errorf("expected 503 when CA unconfigured, got %d", w.Code)
	}
}

func TestHandleMdmProfile_MissingPushTopicFailsClosed(t *testing.T) {
	resetMdmProfileEnv()
	originalTopic := mdmPushTopic
	defer func() { mdmPushTopic = originalTopic }()
	mdmPushTopic = ""

	originalPool := db.Pool
	defer func() { db.Pool = originalPool }()
	db.Pool = &MockDB{
		queryRowScanFn: func(dest ...any) error {
			*(dest[3].(*time.Time)) = time.Now().Add(1 * time.Hour)
			return nil
		},
	}

	req := httptest.NewRequest(http.MethodGet, "/api/mdm/profile/valid-token", nil)
	w := httptest.NewRecorder()

	HandleMdmProfile(w, req)

	if w.Code != http.StatusServiceUnavailable {
		t.Errorf("expected 503 when MDM_PUSH_TOPIC unset, got %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "MDM push topic is not configured") {
		t.Errorf("expected clear caller-facing message, got %q", w.Body.String())
	}
}

func TestHandleMdmProfile_RetryUsesStableReservation(t *testing.T) {
	resetMdmProfileEnv()

	tokenID := uuid.New()
	studentID := uuid.New()
	preDeviceID := uuid.New()
	identityP12 := []byte("stable-identity")
	expiresAt := time.Now().Add(time.Hour)

	originalPool := db.Pool
	defer func() { db.Pool = originalPool }()
	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			switch {
			case strings.Contains(sql, "FROM enrollment_tokens WHERE token"):
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(*uuid.UUID) = tokenID
					*dest[1].(*uuid.UUID) = studentID
					*dest[3].(*time.Time) = expiresAt
					*dest[4].(*uuid.UUID) = preDeviceID
					*dest[5].(*[]byte) = identityP12
					return nil
				}}
			case strings.Contains(sql, "UPDATE enrollment_tokens"):
				if !strings.Contains(sql, "reserved_at = COALESCE") ||
					!strings.Contains(sql, "used_at IS NULL") {
					t.Errorf("reservation update is not atomic: %s", sql)
				}
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(*uuid.UUID) = preDeviceID
					*dest[1].(*[]byte) = identityP12
					return nil
				}}
			case strings.Contains(sql, "SELECT COALESCE(name"):
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(*string) = "Test Student"
					return nil
				}}
			default:
				return &MockRow{ScanFunc: func(_ ...any) error {
					return &SimpleError{msg: "unexpected query"}
				}}
			}
		},
	}

	router := chi.NewRouter()
	router.Get("/api/mdm/profile/{token}", HandleMdmProfile)
	for attempt := 0; attempt < 2; attempt++ {
		req := httptest.NewRequest(http.MethodGet, "/api/mdm/profile/retry-token", nil)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("attempt %d: expected 200, got %d", attempt+1, w.Code)
		}
		for _, stableValue := range []string{
			base64.StdEncoding.EncodeToString(identityP12),
			"<key>PayloadCertificateUUID</key>",
		} {
			if !strings.Contains(w.Body.String(), stableValue) {
				t.Fatalf("attempt %d: profile missing stable identity value", attempt+1)
			}
		}
	}
}

func TestHandleMdmProfile_LanguageDetection(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name              string
		acceptLang        string
		expectedSubstring string
	}{
		{"turkish", "tr-TR,tr;q=0.9", "Cihaz"},
		{"english", "en-US,en;q=0.9", "Device Management"},
		{"default", "", "Device Management"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			lang := "en"
			if strings.Contains(strings.ToLower(tt.acceptLang), "tr") {
				lang = "tr"
			}
			s := getProfileStrings(lang)
			if !strings.Contains(s.mdmDisplayName, tt.expectedSubstring) {
				t.Errorf("lang=%q: expected %q, got %q", lang, tt.expectedSubstring, s.mdmDisplayName)
			}
		})
	}
}
