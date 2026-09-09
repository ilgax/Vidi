package main

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"codeberg.org/miekg/dns"
	"codeberg.org/miekg/dns/dnsutil"
)

func clientCertificateHeader(t *testing.T, commonName string) string {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: bigOne,
		Subject:      pkix.Name{CommonName: commonName},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return url.PathEscape(string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})))
}

var bigOne = func() *big.Int {
	return big.NewInt(1)
}()

func packedDNSQuery(t *testing.T) []byte {
	t.Helper()
	msg := new(dns.Msg)
	dnsutil.SetQuestion(msg, dnsutil.Fqdn("example.com"), dns.TypeA)
	if err := msg.Pack(); err != nil {
		t.Fatal(err)
	}
	return append([]byte(nil), msg.Data...)
}

func TestVerifiedClientCertificateDeviceID(t *testing.T) {
	id := "c64ec066-3df5-4082-8bb9-8a016a4772f1"
	req := httptest.NewRequest(http.MethodGet, "/dns-query", nil)
	req.Header.Set("X-Vidi-Client-Verify", "SUCCESS")
	req.Header.Set("X-Vidi-Client-Cert", clientCertificateHeader(t, id))

	got, present, err := verifiedClientCertificateDeviceID(req)
	if err != nil || !present || got != id {
		t.Fatalf("verified certificate auth = (%q, %t, %v), want (%q, true, nil)", got, present, err, id)
	}
}

func TestVerifiedClientCertificateRejectsMissingVerification(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/dns-query", nil)
	req.Header.Set("X-Vidi-Client-Cert", clientCertificateHeader(t, "c64ec066-3df5-4082-8bb9-8a016a4772f1"))

	_, present, err := verifiedClientCertificateDeviceID(req)
	if !present || err == nil {
		t.Fatalf("missing verification should reject certificate headers: present=%t err=%v", present, err)
	}
}

func TestVerifiedClientCertificateRejectsInvalidAndNonUUID(t *testing.T) {
	for _, tc := range []struct {
		name string
		cert string
	}{
		{name: "invalid pem", cert: "%ZZ"},
		{name: "non UUID CN", cert: clientCertificateHeader(t, "student-1")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/dns-query", nil)
			req.Header.Set("X-Vidi-Client-Verify", "SUCCESS")
			req.Header.Set("X-Vidi-Client-Cert", tc.cert)
			_, present, err := verifiedClientCertificateDeviceID(req)
			if !present || err == nil {
				t.Fatalf("certificate should be rejected: present=%t err=%v", present, err)
			}
		})
	}
}

func TestReadDNSMessageGETAndPOSTAreEquivalent(t *testing.T) {
	body := packedDNSQuery(t)
	get := httptest.NewRequest(http.MethodGet, "/dns-query?dns="+base64.RawURLEncoding.EncodeToString(body), nil)
	post := httptest.NewRequest(http.MethodPost, "/dns-query", strings.NewReader(string(body)))
	post.Header.Set("Content-Type", "application/dns-message")

	gotGET, _, err := readDNSMessage(get)
	if err != nil {
		t.Fatalf("GET decode failed: %v", err)
	}
	gotPOST, _, err := readDNSMessage(post)
	if err != nil {
		t.Fatalf("POST decode failed: %v", err)
	}
	if string(gotGET) != string(gotPOST) {
		t.Fatal("GET and POST did not produce the same DNS message")
	}
}

func TestReadDNSMessageRejectsMalformedMissingAndOversizedGET(t *testing.T) {
	for _, rawURL := range []string{"/dns-query", "/dns-query?dns=%%%", "/dns-query?dns=abc&extra=1"} {
		req := httptest.NewRequest(http.MethodGet, rawURL, nil)
		_, status, err := readDNSMessage(req)
		if err == nil || status != http.StatusBadRequest {
			t.Errorf("readDNSMessage(%q) = status %d err %v, want 400", rawURL, status, err)
		}
	}
	oversized := base64.RawURLEncoding.EncodeToString(make([]byte, maxDNSMessageSize+1))
	req := httptest.NewRequest(http.MethodGet, "/dns-query?dns="+oversized, nil)
	_, status, err := readDNSMessage(req)
	if err == nil || status != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized GET = status %d err %v, want 413", status, err)
	}
}

func TestHandleDoH_MTLSCanary(t *testing.T) {
	upURL, upClose := mockUpstream(t)
	defer upClose()
	oldUpstream := upstream
	upstream = upURL
	defer func() { upstream = oldUpstream }()
	oldPool := dbPool
	dbPool = nil
	defer func() { dbPool = oldPool }()

	body := packedDNSQuery(t)
	req := httptest.NewRequest(http.MethodGet, "/dns-query?dns="+base64.RawURLEncoding.EncodeToString(body), nil)
	req.Header.Set("X-Vidi-Client-Verify", "SUCCESS")
	req.Header.Set("X-Vidi-Client-Cert", clientCertificateHeader(t, testDeviceUUID))
	req.Header.Set(dnsProxyAuthHeader, testProxyAuthKey)

	w := httptest.NewRecorder()
	handleDoH(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("mTLS DoH request = %d, want 200: %s", w.Code, w.Body.String())
	}
}

func TestAuthenticateDoH_RequiredMTLSDoesNotFallBackToToken(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/dns-query", nil)
	req.Header.Set(mtlsRequiredHeader, "1")
	req.Header.Set("X-Device-ID", "v1."+testDeviceUUID+".not-a-real-signature")

	if _, err := authenticateDoH(req); err == nil || !strings.Contains(err.Error(), "certificate") {
		t.Fatalf("required mTLS request should fail closed before token auth: %v", err)
	}
}
