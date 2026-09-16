package api

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"encoding/xml"
	"fmt"
	"log/slog"
	"math/big"
	"net/http"
	"os"
	"strings"
	"time"

	"core/internal/db"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/smallstep/pkcs7"
	"software.sslmate.com/src/go-pkcs12"
)

var (
	caCertPEM, caKeyPEM string
	dnsDomain           = os.Getenv("DNS_DOMAIN")
	mdmServerURL        = os.Getenv("MDM_SERVER_URL")
	mdmPushTopic        = os.Getenv("MDM_PUSH_TOPIC")
)

func init() {
	caCertPEM = loadCA()
	caKeyPEM = loadCAKey()
}

func loadCA() string {
	// Try file paths
	for _, path := range []string{
		os.Getenv("CA_CERT_PATH"),
		"vidi_ca.crt",
		"/app/vidi_ca.crt",
	} {
		if path != "" {
			if data, err := os.ReadFile(path); err == nil {
				return string(data)
			}
		}
	}
	// Try base64 env var
	if b64 := os.Getenv("CA_CERT_PEM"); b64 != "" {
		if data, err := base64.StdEncoding.DecodeString(b64); err == nil {
			return string(data)
		}
		return b64
	}
	return ""
}

func loadCAKey() string {
	for _, path := range []string{
		os.Getenv("CA_KEY_PATH"),
		"vidi_ca.key",
		"/app/vidi_ca.key",
	} {
		if path != "" {
			if data, err := os.ReadFile(path); err == nil {
				return string(data)
			}
		}
	}
	if b64 := os.Getenv("CA_KEY_PEM"); b64 != "" {
		if data, err := base64.StdEncoding.DecodeString(b64); err == nil {
			return string(data)
		}
		return b64
	}
	return ""
}

func HandleMdmProfile(w http.ResponseWriter, r *http.Request) {
	token := chi.URLParam(r, "token")
	ctx := r.Context()

	// 1. Look up enrollment token
	var tokenID, preDeviceID uuid.UUID
	var studentID uuid.UUID
	var usedAt *time.Time
	var expiresAt time.Time
	var identityP12 []byte
	var targetPlatform *string
	var dnsSnapshot []byte

	err := db.Pool.QueryRow(ctx,
		`SELECT id, student_id, used_at, expires_at, pre_device_id, identity_p12, target_platform, ios_dns_config
		 FROM enrollment_tokens WHERE token = $1
		   AND EXISTS (
			 SELECT 1 FROM users
			 WHERE users.id = enrollment_tokens.student_id
			   AND users.role = 'student'
			   AND users.is_active = TRUE
		   )`, token,
	).Scan(&tokenID, &studentID, &usedAt, &expiresAt, &preDeviceID, &identityP12, &targetPlatform, &dnsSnapshot)
	if err != nil {
		http.Error(w, "invalid enrollment token", http.StatusNotFound)
		return
	}

	if targetPlatform != nil && *targetPlatform != "ios" {
		http.Error(w, "token is not for iOS enrollment", http.StatusForbidden)
		return
	}

	now := time.Now()

	if usedAt != nil {
		http.Error(w, "enrollment token has already been used", http.StatusConflict)
		return
	}

	if expiresAt.Before(now) {
		http.Error(w, "enrollment token has expired", http.StatusGone)
		return
	}

	// Fail closed for MDM: a com.apple.mdm payload without a Topic is not a
	// valid enrollable profile on iOS, so never hand out a silently-degraded
	// combined profile. DNS-only installs are intentionally unsupported; the
	// profile remains one combined artifact that requires the push topic.
	if mdmPushTopic == "" {
		slog.Error("mdm profile: MDM_PUSH_TOPIC unset, refusing MDM-bearing profile", "token_id", tokenID)
		http.Error(w, "MDM push topic is not configured; MDM enrollment is unavailable", http.StatusServiceUnavailable)
		return
	}

	dnsConfig, configErr := decodeIOSDNSConfig(dnsSnapshot)
	if configErr != nil {
		slog.Error("mdm profile: invalid DNS snapshot", "token_id", tokenID)
		http.Error(w, "enrollment DNS configuration is unavailable", http.StatusServiceUnavailable)
		return
	}

	// 2. Generate a candidate identity when none exists. The conditional update
	// below makes the first writer authoritative and returns that stable identity
	// to concurrent/retry requests.
	candidateDeviceID := preDeviceID
	if candidateDeviceID == uuid.Nil {
		candidateDeviceID = uuid.New()
	}
	candidateP12 := identityP12
	if len(identityP12) == 0 {
		if caCertPEM == "" || caKeyPEM == "" {
			slog.Error("mdm profile: CA not configured")
			http.Error(w, "CA not configured", http.StatusServiceUnavailable)
			return
		}
		p12Bytes, err := generateDeviceP12(candidateDeviceID)
		if err != nil {
			slog.Error("mdm profile: failed to generate P12", "err", err)
			http.Error(w, "failed to generate device identity certificate", http.StatusServiceUnavailable)
			return
		}
		candidateP12 = p12Bytes
	}

	if err := db.Pool.QueryRow(ctx,
		`UPDATE enrollment_tokens
			 SET pre_device_id = COALESCE(pre_device_id, $2),
			     identity_p12 = COALESCE(identity_p12, $3),
			     reserved_at = COALESCE(reserved_at, $4)
		 WHERE id = $1 AND used_at IS NULL AND expires_at > $4
		   AND EXISTS (
			 SELECT 1 FROM users
			 WHERE users.id = enrollment_tokens.student_id
			   AND users.role = 'student'
			   AND users.is_active = TRUE
		   )
		 RETURNING pre_device_id, identity_p12`,
		tokenID, candidateDeviceID, candidateP12, now,
	).Scan(&preDeviceID, &identityP12); err != nil {
		slog.Warn("mdm profile: token reservation lost", "token_id", tokenID, "err", err)
		http.Error(w, "enrollment token is no longer available", http.StatusConflict)
		return
	}

	if dnsConfig.AuthMode == "url_credential_v2" {
		secret, credentialErr := reserveDNSCredential(ctx, tokenID, preDeviceID)
		if credentialErr != nil {
			slog.Error("DNS credential reservation failed", "device_id", preDeviceID)
			http.Error(w, "DNS credential is unavailable", http.StatusServiceUnavailable)
			return
		}
		if dnsConfig.ServerURL == nil {
			http.Error(w, "DNS public URL is unavailable", http.StatusServiceUnavailable)
			return
		}
		endpoint := strings.TrimRight(*dnsConfig.ServerURL, "/") + "/" + preDeviceID.String() + "/" + secret
		dnsConfig.ServerURL = &endpoint
		RecordBlackbox(ctx, preDeviceID, "enrollment", "dns.credential_issued", "info", map[string]any{"enrollment_token_id": tokenID.String()})
	}

	// 3. Get student name
	var studentName string
	if err := db.Pool.QueryRow(ctx,
		"SELECT COALESCE(name, 'Unknown') FROM users WHERE id = $1", studentID,
	).Scan(&studentName); err != nil {
		slog.Warn("mdm profile: failed to get student name", "student_id", studentID, "err", err)
		studentName = "Unknown"
	}

	// 4. Detect language
	lang := "en"
	if acceptLang := r.Header.Get("Accept-Language"); strings.Contains(strings.ToLower(acceptLang), "tr") {
		lang = "tr"
	}

	// 5. Generate .mobileconfig profile
	profileXML := generateProfileXMLWithDNS(preDeviceID, studentName, identityP12, lang, dnsConfig)
	RecordBlackbox(ctx, preDeviceID, "enrollment", "identity.available", "info", map[string]any{"enrollment_token_id": tokenID.String()})
	RecordBlackbox(ctx, preDeviceID, "enrollment", "profile.generated", "info", map[string]any{"enrollment_token_id": tokenID.String(), "identity_linked": dnsConfig.IncludeIdentity})
	profileBody := []byte(profileXML)
	if profileSigningRequired() {
		profileBody, err = signConfigurationProfile(profileBody)
		if err != nil {
			slog.Error("mdm profile: failed to sign configuration profile", "err", err)
			RecordBlackbox(ctx, preDeviceID, "enrollment", "profile.signing_failed", "error", map[string]any{"enrollment_token_id": tokenID.String()})
			http.Error(w, "profile signing is unavailable", http.StatusServiceUnavailable)
			return
		}
		RecordBlackbox(ctx, preDeviceID, "enrollment", "profile.signed", "info", map[string]any{"enrollment_token_id": tokenID.String()})
	}

	manifest, manifestErr := generatedBootstrapManifest([]byte(profileXML), profileBody, profileSigningRequired())
	if manifestErr != nil {
		http.Error(w, "profile expectation unavailable", http.StatusServiceUnavailable)
		return
	}
	metadata, _ := json.Marshal(manifest)
	// Freeze the exact manifest served on the first successful download. A signing
	// rotation during retries cannot silently rewrite the enrollment expectation.
	var stored []byte
	if err := db.Pool.QueryRow(ctx, `UPDATE enrollment_tokens SET ios_bootstrap_manifest=COALESCE(ios_bootstrap_manifest,$2::jsonb) WHERE id=$1 AND used_at IS NULL RETURNING ios_bootstrap_manifest`, tokenID, metadata).Scan(&stored); err != nil {
		http.Error(w, "profile expectation unavailable", http.StatusServiceUnavailable)
		return
	}
	var previous profileManifest
	decodeErr := json.Unmarshal(stored, &previous)
	previousMetadata, _ := json.Marshal(previous)
	if decodeErr != nil || !bytes.Equal(previousMetadata, metadata) {
		http.Error(w, "enrollment profile manifest changed; create a new enrollment token", http.StatusConflict)
		return
	}

	slog.Info("profile response prepared", "service", "core", "event_type", "profile.prepared", "enrollment_token_id", tokenID, "student_id", studentID, "device_id", preDeviceID)

	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/x-apple-aspen-config")
	w.Header().Set("Content-Disposition", `attachment; filename="vidi.mobileconfig"`)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(profileBody)
}

func generateDeviceP12(preDeviceID uuid.UUID) ([]byte, error) {
	// Parse CA
	caCertBlock, _ := pem.Decode([]byte(caCertPEM))
	if caCertBlock == nil {
		return nil, fmt.Errorf("failed to decode CA certificate PEM")
	}
	caCert, err := x509.ParseCertificate(caCertBlock.Bytes)
	if err != nil {
		return nil, fmt.Errorf("failed to parse CA certificate: %w", err)
	}

	caKeyBlock, _ := pem.Decode([]byte(caKeyPEM))
	if caKeyBlock == nil {
		return nil, fmt.Errorf("failed to decode CA key PEM")
	}
	caKey, err := x509.ParsePKCS8PrivateKey(caKeyBlock.Bytes)
	if err != nil {
		// Try PKCS1
		caKey, err = x509.ParsePKCS1PrivateKey(caKeyBlock.Bytes)
		if err != nil {
			return nil, fmt.Errorf("failed to parse CA private key: %w", err)
		}
	}
	caRSAKey, ok := caKey.(*rsa.PrivateKey)
	if !ok {
		return nil, fmt.Errorf("CA key is not RSA")
	}

	// Generate device key
	deviceKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, fmt.Errorf("failed to generate device key: %w", err)
	}

	// Build certificate
	now := time.Now()
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, fmt.Errorf("failed to generate serial: %w", err)
	}

	template := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName:   preDeviceID.String(),
			Organization: []string{"Vidi"},
		},
		NotBefore:             now,
		NotAfter:              now.AddDate(10, 0, 0),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
		BasicConstraintsValid: true,
		IsCA:                  false,
	}

	certDER, err := x509.CreateCertificate(rand.Reader, template, caCert, &deviceKey.PublicKey, caRSAKey)
	if err != nil {
		return nil, fmt.Errorf("failed to sign certificate: %w", err)
	}

	cert, err := x509.ParseCertificate(certDER)
	if err != nil {
		return nil, fmt.Errorf("failed to parse signed cert: %w", err)
	}

	// Serialize as PKCS#12
	p12Password := p12PasswordFor(preDeviceID.String())

	p12Bytes, err := pkcs12.Legacy.Encode(deviceKey, cert, nil, p12Password)
	if err != nil {
		return nil, fmt.Errorf("failed to encode PKCS12: %w", err)
	}

	return p12Bytes, nil
}

const (
	defaultProfileSignerCertPath = "/app/profile-signer/fullchain.pem"
	defaultProfileSignerKeyPath  = "/app/profile-signer/privkey.pem"
)

func profileSigningRequired() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("MDM_PROFILE_SIGNING_REQUIRED"))) {
	case "false":
		return false
	default:
		return true
	}
}

func profileSignerPath(envName, defaultPath string) string {
	if path := strings.TrimSpace(os.Getenv(envName)); path != "" {
		return path
	}
	return defaultPath
}

func signConfigurationProfile(profile []byte) ([]byte, error) {
	certPath := profileSignerPath("MDM_PROFILE_SIGN_CERT_PATH", defaultProfileSignerCertPath)
	keyPath := profileSignerPath("MDM_PROFILE_SIGN_KEY_PATH", defaultProfileSignerKeyPath)

	certPEM, err := os.ReadFile(certPath)
	if err != nil {
		return nil, fmt.Errorf("read profile signer certificate: %w", err)
	}
	certificates, err := parseProfileSignerCertificates(certPEM)
	if err != nil {
		return nil, err
	}
	keyPEM, err := os.ReadFile(keyPath)
	if err != nil {
		return nil, fmt.Errorf("read profile signer private key: %w", err)
	}
	privateKey, err := parseProfileSignerPrivateKey(keyPEM)
	if err != nil {
		return nil, err
	}

	leaf := certificates[0]
	intermediates := profileSignerIntermediates(certificates[1:])
	now := time.Now()
	if now.Before(leaf.NotBefore) || !now.Before(leaf.NotAfter) {
		return nil, fmt.Errorf("profile signer certificate is not currently valid")
	}
	for _, intermediate := range intermediates {
		if now.Before(intermediate.NotBefore) || !now.Before(intermediate.NotAfter) {
			return nil, fmt.Errorf("profile signer intermediate certificate is not currently valid")
		}
	}
	if err := profileSignerKeyMatches(leaf, privateKey); err != nil {
		return nil, err
	}

	signedData, err := pkcs7.NewSignedData(profile)
	if err != nil {
		return nil, fmt.Errorf("initialize CMS signed data: %w", err)
	}
	signedData.SetDigestAlgorithm(pkcs7.OIDDigestAlgorithmSHA256)
	if err := signedData.AddSignerChain(leaf, privateKey, intermediates, pkcs7.SignerInfoConfig{}); err != nil {
		return nil, fmt.Errorf("add CMS signer: %w", err)
	}
	signed, err := signedData.Finish()
	if err != nil {
		return nil, fmt.Errorf("finish CMS signed data: %w", err)
	}
	return signed, nil
}

func parseProfileSignerCertificates(certPEM []byte) ([]*x509.Certificate, error) {
	var certificates []*x509.Certificate
	remaining := certPEM
	for len(remaining) > 0 {
		block, rest := pem.Decode(remaining)
		if block == nil {
			if strings.TrimSpace(string(remaining)) != "" {
				return nil, fmt.Errorf("profile signer certificate file contains invalid PEM")
			}
			break
		}
		remaining = rest
		if block.Type != "CERTIFICATE" {
			continue
		}
		certificate, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("parse profile signer certificate: %w", err)
		}
		certificates = append(certificates, certificate)
	}
	if len(certificates) == 0 {
		return nil, fmt.Errorf("profile signer certificate file contains no certificates")
	}
	return certificates, nil
}

func parseProfileSignerPrivateKey(keyPEM []byte) (crypto.PrivateKey, error) {
	block, _ := pem.Decode(keyPEM)
	if block == nil {
		return nil, fmt.Errorf("profile signer private key is not PEM encoded")
	}

	if privateKey, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		return supportedProfileSignerKey(privateKey)
	}
	if privateKey, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return privateKey, nil
	}
	if privateKey, err := x509.ParseECPrivateKey(block.Bytes); err == nil {
		return privateKey, nil
	}
	return nil, fmt.Errorf("profile signer private key uses an unsupported encoding")
}

func supportedProfileSignerKey(privateKey crypto.PrivateKey) (crypto.PrivateKey, error) {
	switch privateKey.(type) {
	case *rsa.PrivateKey, *ecdsa.PrivateKey:
		return privateKey, nil
	default:
		return nil, fmt.Errorf("profile signer private key type %T is unsupported", privateKey)
	}
}

func profileSignerIntermediates(certificates []*x509.Certificate) []*x509.Certificate {
	intermediates := make([]*x509.Certificate, 0, len(certificates))
	for _, certificate := range certificates {
		if certificate.IsCA && certificate.CheckSignatureFrom(certificate) == nil {
			continue
		}
		intermediates = append(intermediates, certificate)
	}
	return intermediates
}

func profileSignerKeyMatches(certificate *x509.Certificate, privateKey crypto.PrivateKey) error {
	signer, ok := privateKey.(crypto.Signer)
	if !ok {
		return fmt.Errorf("profile signer private key does not implement crypto.Signer")
	}
	certificatePublicKey, err := x509.MarshalPKIXPublicKey(certificate.PublicKey)
	if err != nil {
		return fmt.Errorf("marshal profile signer certificate public key: %w", err)
	}
	privatePublicKey, err := x509.MarshalPKIXPublicKey(signer.Public())
	if err != nil {
		return fmt.Errorf("marshal profile signer private key public key: %w", err)
	}
	if !bytes.Equal(certificatePublicKey, privatePublicKey) {
		return fmt.Errorf("profile signer certificate and private key do not match")
	}
	return nil
}

func p12PasswordFor(preDeviceID string) string {
	mac := hmac.New(sha256.New, []byte(jwtSecret()))
	mac.Write([]byte(preDeviceID))
	return fmt.Sprintf("%x", mac.Sum(nil))
}

// ── Profile XML Generation ────────────────────────────────────────────────────

type profileStrings struct {
	mdmDisplayName      string
	mdmDescription      string
	profileDisplayName  string
	profileDescription  string
	dnsDisplayName      string
	dnsDescription      string
	identityDisplayName string
	identityDescription string
}

func getProfileStrings(lang string) profileStrings {
	if lang == "tr" {
		return profileStrings{
			mdmDisplayName:      "Cihaz Yönetimi",
			mdmDescription:      "Cihazı uzaktan izleme için kaydeder.",
			profileDisplayName:  "Vidi — %s",
			profileDescription:  "Öğrenci cihazı izleme servisi. Bu profilin kaldırılması eğitmeninize anında bildirim gönderir.",
			dnsDisplayName:      "İzleme DNS",
			dnsDescription:      "Cihaz DNS trafiğini izleme sunucusu üzerinden yönlendirir.",
			identityDisplayName: "Cihaz Kimliği",
			identityDescription: "İzleme kimlik doğrulaması için sertifika.",
		}
	}
	return profileStrings{
		mdmDisplayName:      "Device Management",
		mdmDescription:      "Enrolls the device for remote monitoring.",
		profileDisplayName:  "Vidi — %s",
		profileDescription:  "Student device monitoring service. Removing this profile immediately alerts your teacher.",
		dnsDisplayName:      "Monitoring DNS",
		dnsDescription:      "Routes device DNS through the monitoring server.",
		identityDisplayName: "Device Identity",
		identityDescription: "Identity certificate for monitoring authentication.",
	}
}

func generateProfileXMLWithDNS(preDeviceID uuid.UUID, studentName string, identityP12 []byte, lang string, config IOSDNSConfig) string {
	s := getProfileStrings(lang)

	// Stable UUIDs keep identity references and DNS payloads identical on retries.
	profileUUID := uuid.NewSHA1(preDeviceID, []byte("vidi-profile"))
	dnsPayloadUUID := uuid.NewSHA1(preDeviceID, []byte("vidi-dns"))
	p12PayloadUUID := uuid.NewSHA1(preDeviceID, []byte("vidi-identity"))
	mdmPayloadUUID := uuid.NewSHA1(preDeviceID, []byte("vidi-mdm"))

	preDeviceIDStr := preDeviceID.String()
	mdmURL := fmt.Sprintf("%s/mdm", strings.TrimRight(mdmServerURL, "/"))
	p12Password := p12PasswordFor(preDeviceIDStr)

	mdmPayload := fmt.Sprintf(`		<dict>
			<key>PayloadType</key>
			<string>com.apple.mdm</string>
			<key>PayloadVersion</key>
			<integer>1</integer>
			<key>PayloadIdentifier</key>
			<string>%[1]s.vidi.mdm.%[2]s</string>
			<key>PayloadUUID</key>
			<string>%[2]s</string>
			<key>PayloadDisplayName</key>
			<string>%[3]s</string>
			<key>PayloadDescription</key>
			<string>%[4]s</string>
			<key>ServerURL</key>
			<string>%[5]s</string>
			<key>CheckInURL</key>
			<string>%[5]s</string>
			<key>IdentityCertificateUUID</key>
			<string>%[6]s</string>
			<key>CheckOutWhenRemoved</key>
			<true/>
			<key>AccessRights</key>
			<integer>8191</integer>%[7]s
		</dict>`,
		dnsDomain, mdmPayloadUUID.String(), s.mdmDisplayName, s.mdmDescription,
		mdmURL, p12PayloadUUID.String(), mdmPushTopicStr())

	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>PayloadType</key>
	<string>Configuration</string>
	<key>PayloadVersion</key>
	<integer>1</integer>
	<key>PayloadIdentifier</key>
	<string>%[1]s.vidi.profile.%[2]s</string>
	<key>PayloadUUID</key>
	<string>%[2]s</string>
	<key>PayloadDisplayName</key>
	<string>%[3]s</string>
	<key>PayloadDescription</key>
	<string>%[4]s</string>
	<key>PayloadOrganization</key>
	<string>Vidi</string>
	<key>PayloadScope</key>
	<string>System</string>
	<key>PayloadRemovalDisallowed</key>
	<false/>
	<key>PayloadContent</key>
	<array>
%[11]s
		<dict>
			<key>PayloadType</key>
			<string>com.apple.security.pkcs12</string>
			<key>PayloadVersion</key>
			<integer>1</integer>
			<key>PayloadIdentifier</key>
			<string>%[1]s.vidi.identity.%[5]s</string>
			<key>PayloadUUID</key>
			<string>%[5]s</string>
			<key>PayloadDisplayName</key>
			<string>%[6]s</string>
			<key>PayloadDescription</key>
			<string>%[7]s</string>
			<key>PayloadContent</key>
			<data>%[8]s</data>
			<key>Password</key>
			<string>%[9]s</string>
		</dict>
 %[10]s
	</array>
</dict>
</plist>`,
		dnsDomain,
		profileUUID.String(),
		escapeXML(fmt.Sprintf(s.profileDisplayName, studentName)),
		s.profileDescription,
		p12PayloadUUID.String(),
		s.identityDisplayName,
		s.identityDescription,
		base64.StdEncoding.EncodeToString(identityP12),
		p12Password,
		mdmPayload,
		buildDNSPayload(config, dnsPayloadUUID, p12PayloadUUID, s),
	)
}

func escapeXML(value string) string {
	var escaped strings.Builder
	_ = xml.EscapeText(&escaped, []byte(value))
	return escaped.String()
}

func mdmPushTopicStr() string {
	if mdmPushTopic != "" {
		return fmt.Sprintf("\n\t\t\t<key>Topic</key>\n\t\t\t<string>%s</string>", mdmPushTopic)
	}
	return ""
}
