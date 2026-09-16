package api

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"core/internal/db"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/smallstep/pkcs7"
	"github.com/stretchr/testify/assert"
	"software.sslmate.com/src/go-pkcs12"
)

func resetMdmProfileEnv() {
	_ = os.Setenv("CA_CERT_PEM", "")
	_ = os.Setenv("CA_KEY_PEM", "")
	_ = os.Setenv("CA_CERT_PATH", "")
	_ = os.Setenv("CA_KEY_PATH", "")
	_ = os.Setenv("DNS_DOMAIN", "dns.test.local")
	_ = os.Setenv("MDM_SERVER_URL", "https://mdm.test.local")
	_ = os.Setenv("MDM_PUSH_TOPIC", "com.apple.mgmt.External.test")
	_ = os.Setenv("MDM_PROFILE_SIGNING_REQUIRED", "false")
	_ = os.Setenv("MDM_PROFILE_SIGN_CERT_PATH", "")
	_ = os.Setenv("MDM_PROFILE_SIGN_KEY_PATH", "")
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

type testProfileSigner struct {
	certPEM      string
	keyPEM       string
	root         *x509.Certificate
	intermediate *x509.Certificate
	leaf         *x509.Certificate
}

func generateTestProfileSigner(t *testing.T) testProfileSigner {
	t.Helper()
	now := time.Now().Add(-time.Hour)
	notAfter := time.Now().Add(365 * 24 * time.Hour)

	rootKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate profile signer root key: %v", err)
	}
	rootTemplate := &x509.Certificate{
		SerialNumber:          big.NewInt(101),
		Subject:               pkix.Name{CommonName: "Profile Test Root"},
		NotBefore:             now,
		NotAfter:              notAfter,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLen:            2,
	}
	rootDER, err := x509.CreateCertificate(rand.Reader, rootTemplate, rootTemplate, &rootKey.PublicKey, rootKey)
	if err != nil {
		t.Fatalf("create profile signer root: %v", err)
	}
	root, err := x509.ParseCertificate(rootDER)
	if err != nil {
		t.Fatalf("parse profile signer root: %v", err)
	}

	intermediateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate profile signer intermediate key: %v", err)
	}
	intermediateTemplate := &x509.Certificate{
		SerialNumber:          big.NewInt(102),
		Subject:               pkix.Name{CommonName: "Profile Test Intermediate"},
		NotBefore:             now,
		NotAfter:              notAfter,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLen:            1,
	}
	intermediateDER, err := x509.CreateCertificate(rand.Reader, intermediateTemplate, root, &intermediateKey.PublicKey, rootKey)
	if err != nil {
		t.Fatalf("create profile signer intermediate: %v", err)
	}
	intermediate, err := x509.ParseCertificate(intermediateDER)
	if err != nil {
		t.Fatalf("parse profile signer intermediate: %v", err)
	}

	leafKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate profile signer leaf key: %v", err)
	}
	leafTemplate := &x509.Certificate{
		SerialNumber:          big.NewInt(103),
		Subject:               pkix.Name{CommonName: "Profile Test Signer"},
		NotBefore:             now,
		NotAfter:              notAfter,
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageAny},
		BasicConstraintsValid: true,
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leafTemplate, intermediate, &leafKey.PublicKey, intermediateKey)
	if err != nil {
		t.Fatalf("create profile signer leaf: %v", err)
	}
	leaf, err := x509.ParseCertificate(leafDER)
	if err != nil {
		t.Fatalf("parse profile signer leaf: %v", err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(leafKey)
	if err != nil {
		t.Fatalf("marshal profile signer leaf key: %v", err)
	}

	return testProfileSigner{
		certPEM: strings.Join([]string{
			string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: leafDER})),
			string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: intermediateDER})),
			string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: rootDER})),
		}, ""),
		keyPEM:       string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})),
		root:         root,
		intermediate: intermediate,
		leaf:         leaf,
	}
}

func writeTestProfileSigner(t *testing.T, dir string, signer testProfileSigner) (certPath, keyPath string) {
	t.Helper()
	certPath = filepath.Join(dir, "fullchain.pem")
	keyPath = filepath.Join(dir, "privkey.pem")
	if err := os.WriteFile(certPath, []byte(signer.certPEM), 0600); err != nil {
		t.Fatalf("write profile signer certificate: %v", err)
	}
	if err := os.WriteFile(keyPath, []byte(signer.keyPEM), 0600); err != nil {
		t.Fatalf("write profile signer private key: %v", err)
	}
	return certPath, keyPath
}

func installTestProfileSigner(t *testing.T, signer testProfileSigner) (certPath, keyPath string) {
	t.Helper()
	certPath, keyPath = writeTestProfileSigner(t, t.TempDir(), signer)
	t.Setenv("MDM_PROFILE_SIGN_CERT_PATH", certPath)
	t.Setenv("MDM_PROFILE_SIGN_KEY_PATH", keyPath)
	t.Setenv("MDM_PROFILE_SIGNING_REQUIRED", "true")
	return certPath, keyPath
}

func installProfileHandlerDB(t *testing.T, preDeviceID uuid.UUID, identityP12 []byte) {
	t.Helper()
	originalPool := db.Pool
	t.Cleanup(func() { db.Pool = originalPool })
	tokenID := uuid.New()
	studentID := uuid.New()
	expiresAt := time.Now().Add(time.Hour)
	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, args ...any) pgx.Row {
			switch {
			case strings.Contains(sql, "FROM enrollment_tokens WHERE token"):
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(*uuid.UUID) = tokenID
					*dest[1].(*uuid.UUID) = studentID
					*dest[3].(*time.Time) = expiresAt
					*dest[4].(*uuid.UUID) = preDeviceID
					*dest[5].(*[]byte) = identityP12
					*dest[7].(*[]byte), _ = json.Marshal(legacyIOSDNSConfig())
					return nil
				}}
			case strings.Contains(sql, "SET ios_bootstrap_manifest"):
				return &MockRow{ScanFunc: func(dest ...any) error { *dest[0].(*[]byte) = args[1].([]byte); return nil }}
			case strings.Contains(sql, "UPDATE enrollment_tokens"):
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

func TestGenerateDeviceP12_LegacyDecodesAndPreservesIdentityContract(t *testing.T) {
	resetMdmProfileEnv()
	t.Setenv("SECRET_KEY", "test-secret-key")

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
	privateKey, deviceCert, err := pkcs12.Decode(p12Bytes, p12PasswordFor(preDeviceID.String()))
	if err != nil {
		t.Fatalf("legacy P12 did not decode with the generated password: %v", err)
	}
	deviceKey, ok := privateKey.(*rsa.PrivateKey)
	if !ok {
		t.Fatalf("decoded device key type = %T, want *rsa.PrivateKey", privateKey)
	}
	devicePublicKey, err := x509.MarshalPKIXPublicKey(&deviceKey.PublicKey)
	if err != nil {
		t.Fatalf("marshal decoded device key: %v", err)
	}
	certificatePublicKey, err := x509.MarshalPKIXPublicKey(deviceCert.PublicKey)
	if err != nil {
		t.Fatalf("marshal decoded device certificate key: %v", err)
	}
	if !bytes.Equal(devicePublicKey, certificatePublicKey) {
		t.Fatal("decoded P12 certificate and private key do not match")
	}
	caBlock, _ := pem.Decode([]byte(certPEM))
	caCert, err := x509.ParseCertificate(caBlock.Bytes)
	if err != nil {
		t.Fatalf("parse test CA: %v", err)
	}
	if err := deviceCert.CheckSignatureFrom(caCert); err != nil {
		t.Fatalf("decoded device certificate is not signed by the Vidi CA: %v", err)
	}
	if deviceCert.Subject.CommonName != preDeviceID.String() {
		t.Fatalf("device certificate common name = %q, want %q", deviceCert.Subject.CommonName, preDeviceID)
	}
	profile := generateProfileXML(preDeviceID, "Test Student", p12Bytes, "en")
	if !strings.Contains(profile, base64.StdEncoding.EncodeToString(p12Bytes)) {
		t.Fatal("profile does not embed the generated identity P12")
	}
	if !strings.Contains(profile, p12PasswordFor(preDeviceID.String())) {
		t.Fatal("profile password does not match p12PasswordFor(preDeviceID)")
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

func TestSignConfigurationProfile_PreservesAttachedProfileAndPayloads(t *testing.T) {
	resetMdmProfileEnv()
	signer := generateTestProfileSigner(t)
	installTestProfileSigner(t, signer)

	preDeviceID := uuid.New()
	profileXML := []byte(generateProfileXML(preDeviceID, "Test Student", []byte("identity-p12"), "en"))
	signed, err := signConfigurationProfile(profileXML)
	if err != nil {
		t.Fatalf("signConfigurationProfile failed: %v", err)
	}
	if bytes.Equal(signed, profileXML) || bytes.HasPrefix(signed, []byte("<?xml")) {
		t.Fatal("CMS output is raw unsigned XML")
	}

	parsed, err := pkcs7.Parse(signed)
	if err != nil {
		t.Fatalf("parse CMS profile: %v", err)
	}
	if !bytes.Equal(parsed.Content, profileXML) {
		t.Fatal("CMS content is not the exact generated mobileconfig XML")
	}
	if len(parsed.Certificates) != 2 {
		t.Fatalf("CMS certificate count = %d, want leaf plus intermediate without the trusted root", len(parsed.Certificates))
	}
	if !parsed.Certificates[0].Equal(signer.leaf) || !parsed.Certificates[1].Equal(signer.intermediate) {
		t.Fatal("CMS does not contain the signer and intermediate certificates in the expected order")
	}
	trustStore := x509.NewCertPool()
	trustStore.AddCert(signer.root)
	if err := parsed.VerifyWithChain(trustStore); err != nil {
		t.Fatalf("CMS signature or test trust chain verification failed: %v", err)
	}

	var profile struct {
		PayloadContent []map[string]any
	}
	if err := plistUnmarshal(parsed.Content, &profile); err != nil {
		t.Fatalf("extract CMS plist: %v", err)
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
	}
	if mdm == nil || dns == nil || identity == nil {
		t.Fatal("CMS content is missing one of the existing MDM, DNS, and PKCS#12 payloads")
	}
	p12UUID, ok := identity["PayloadUUID"].(string)
	if !ok || p12UUID == "" {
		t.Fatal("PKCS#12 payload UUID is missing")
	}
	if mdm["IdentityCertificateUUID"] != p12UUID {
		t.Fatalf("MDM IdentityCertificateUUID = %v, want %s", mdm["IdentityCertificateUUID"], p12UUID)
	}
	if mdm["Topic"] != mdmPushTopic || mdm["ServerURL"] != "https://mdm.test.local/mdm" ||
		mdm["CheckInURL"] != "https://mdm.test.local/mdm" || fmt.Sprint(mdm["AccessRights"]) != "8191" {
		t.Fatalf("MDM payload changed after CMS signing: %#v", mdm)
	}
	dnsSettings, ok := dns["DNSSettings"].(map[string]any)
	if !ok {
		t.Fatalf("DNSSettings is missing after CMS signing: %#v", dns["DNSSettings"])
	}
	if dnsSettings["ServerURL"] != "https://mdm.test.local/dns-query" || dnsSettings["PayloadCertificateUUID"] != p12UUID {
		t.Fatalf("DNS payload changed after CMS signing: %#v", dnsSettings)
	}
}

func TestParseProfileSignerPrivateKey_SupportsSEC1ECDSA(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate ECDSA key: %v", err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatalf("marshal SEC1 ECDSA key: %v", err)
	}
	parsed, err := parseProfileSignerPrivateKey(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}))
	if err != nil {
		t.Fatalf("parse SEC1 ECDSA key: %v", err)
	}
	if _, ok := parsed.(*ecdsa.PrivateKey); !ok {
		t.Fatalf("parsed ECDSA key type = %T", parsed)
	}
}

func TestHandleMdmProfile_ReturnsAttachedCMS(t *testing.T) {
	resetMdmProfileEnv()
	signer := generateTestProfileSigner(t)
	installTestProfileSigner(t, signer)
	installProfileHandlerDB(t, uuid.New(), []byte("stable-identity"))

	req := httptest.NewRequest(http.MethodGet, "/api/mdm/profile/signed-token", nil)
	w := httptest.NewRecorder()
	HandleMdmProfile(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if got := w.Header().Get("Content-Type"); got != "application/x-apple-aspen-config" {
		t.Fatalf("Content-Type = %q", got)
	}
	if bytes.HasPrefix(w.Body.Bytes(), []byte("<?xml")) {
		t.Fatal("handler returned raw unsigned XML")
	}
	parsed, err := pkcs7.Parse(w.Body.Bytes())
	if err != nil {
		t.Fatalf("parse handler CMS response: %v", err)
	}
	if !bytes.HasPrefix(parsed.Content, []byte("<?xml version=\"1.0\"")) {
		t.Fatal("handler CMS content is not the generated mobileconfig XML")
	}
	if !parsed.GetOnlySigner().Equal(signer.leaf) {
		t.Fatal("handler CMS response used the wrong signer certificate")
	}
}

func TestHandleMdmProfile_SigningFailuresFailClosed(t *testing.T) {
	tests := []struct {
		name  string
		setup func(t *testing.T, signer testProfileSigner)
	}{
		{
			name: "missing certificate",
			setup: func(t *testing.T, _ testProfileSigner) {
				t.Setenv("MDM_PROFILE_SIGN_CERT_PATH", filepath.Join(t.TempDir(), "missing-fullchain.pem"))
				t.Setenv("MDM_PROFILE_SIGN_KEY_PATH", filepath.Join(t.TempDir(), "missing-privkey.pem"))
			},
		},
		{
			name: "missing key",
			setup: func(t *testing.T, signer testProfileSigner) {
				certPath, _ := writeTestProfileSigner(t, t.TempDir(), signer)
				t.Setenv("MDM_PROFILE_SIGN_CERT_PATH", certPath)
				t.Setenv("MDM_PROFILE_SIGN_KEY_PATH", filepath.Join(t.TempDir(), "missing-privkey.pem"))
			},
		},
		{
			name: "mismatched key and certificate",
			setup: func(t *testing.T, signer testProfileSigner) {
				otherSigner := generateTestProfileSigner(t)
				certPath, _ := writeTestProfileSigner(t, t.TempDir(), signer)
				otherDir := t.TempDir()
				_, keyPath := writeTestProfileSigner(t, otherDir, otherSigner)
				t.Setenv("MDM_PROFILE_SIGN_CERT_PATH", certPath)
				t.Setenv("MDM_PROFILE_SIGN_KEY_PATH", keyPath)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetMdmProfileEnv()
			t.Setenv("MDM_PROFILE_SIGNING_REQUIRED", "true")
			signer := generateTestProfileSigner(t)
			tt.setup(t, signer)
			installProfileHandlerDB(t, uuid.New(), []byte("stable-identity"))

			req := httptest.NewRequest(http.MethodGet, "/api/mdm/profile/failing-token", nil)
			w := httptest.NewRecorder()
			HandleMdmProfile(w, req)

			if w.Code != http.StatusServiceUnavailable {
				t.Fatalf("expected 503, got %d: %s", w.Code, w.Body.String())
			}
			if strings.Contains(w.Body.String(), "<?xml") {
				t.Fatal("handler leaked an unsigned XML profile on signing failure")
			}
		})
	}
}

func TestSignConfigurationProfile_ReloadsReplacedSignerFiles(t *testing.T) {
	resetMdmProfileEnv()
	dir := t.TempDir()
	signerA := generateTestProfileSigner(t)
	signerB := generateTestProfileSigner(t)
	certPath, keyPath := writeTestProfileSigner(t, dir, signerA)
	t.Setenv("MDM_PROFILE_SIGN_CERT_PATH", certPath)
	t.Setenv("MDM_PROFILE_SIGN_KEY_PATH", keyPath)
	t.Setenv("MDM_PROFILE_SIGNING_REQUIRED", "true")

	profile := []byte("profile A")
	signedA, err := signConfigurationProfile(profile)
	if err != nil {
		t.Fatalf("sign with signer A: %v", err)
	}
	parsedA, err := pkcs7.Parse(signedA)
	if err != nil {
		t.Fatalf("parse signer A CMS: %v", err)
	}
	if !parsedA.GetOnlySigner().Equal(signerA.leaf) {
		t.Fatal("first profile did not use signer A")
	}

	writeTestProfileSigner(t, dir, signerB)
	signedB, err := signConfigurationProfile([]byte("profile B"))
	if err != nil {
		t.Fatalf("sign with replaced signer: %v", err)
	}
	parsedB, err := pkcs7.Parse(signedB)
	if err != nil {
		t.Fatalf("parse signer B CMS: %v", err)
	}
	if !parsedB.GetOnlySigner().Equal(signerB.leaf) {
		t.Fatal("profile signing did not reload the replaced signer files")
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

func TestHandleMdmProfile_TokenLookupRequiresActiveStudent(t *testing.T) {
	resetMdmProfileEnv()
	var query string
	originalPool := db.Pool
	t.Cleanup(func() { db.Pool = originalPool })
	db.Pool = &MockDB{QueryRowFunc: func(_ context.Context, sql string, args ...any) pgx.Row {
		query = sql
		return &MockRow{ScanFunc: func(_ ...any) error { return pgx.ErrNoRows }}
	}}

	req := httptest.NewRequest(http.MethodGet, "/api/mdm/profile/inactive-token", nil)
	w := httptest.NewRecorder()
	HandleMdmProfile(w, req)

	assert.Equal(t, http.StatusNotFound, w.Code)
	assert.Contains(t, query, "users.role = 'student'")
	assert.Contains(t, query, "users.is_active = TRUE")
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
			*dest[7].(*[]byte), _ = json.Marshal(legacyIOSDNSConfig())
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
			*dest[7].(*[]byte), _ = json.Marshal(legacyIOSDNSConfig())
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
		QueryRowFunc: func(_ context.Context, sql string, args ...any) pgx.Row {
			switch {
			case strings.Contains(sql, "FROM enrollment_tokens WHERE token"):
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(*uuid.UUID) = tokenID
					*dest[1].(*uuid.UUID) = studentID
					*dest[3].(*time.Time) = expiresAt
					*dest[4].(*uuid.UUID) = preDeviceID
					*dest[5].(*[]byte) = identityP12
					*dest[7].(*[]byte), _ = json.Marshal(legacyIOSDNSConfig())
					return nil
				}}
			case strings.Contains(sql, "SET ios_bootstrap_manifest"):
				return &MockRow{ScanFunc: func(dest ...any) error { *dest[0].(*[]byte) = args[1].([]byte); return nil }}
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

func generateProfileXML(preDeviceID uuid.UUID, studentName string, identityP12 []byte, lang string) string {
	return generateProfileXMLWithDNS(preDeviceID, studentName, identityP12, lang, legacyIOSDNSConfig())
}
