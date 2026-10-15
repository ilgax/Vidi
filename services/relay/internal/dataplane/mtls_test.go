package dataplane

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"math/big"
	"net/http"
	"net/url"
	"relay/internal/activity"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/quic-go/quic-go/http3"
)

func authFixture(t *testing.T, mutate func(*x509.Certificate)) (*MTLSAuthenticator, tls.Certificate, Authorization) {
	t.Helper()
	now := time.Now()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Vidi Relay Issuing CA"}, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, ca, ca, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	ca, err = x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	entry := Authorization{Device: uuid.New(), Generation: uuid.New(), Identity: uuid.New()}
	binding := &url.URL{Scheme: "vidi-relay", Host: entry.Device.String(), Path: "/" + entry.Generation.String() + "/" + entry.Identity.String()}
	cert := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "vidi-relay:" + entry.Identity.String()}, NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour / 2), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, URIs: []*url.URL{binding}}
	if mutate != nil {
		mutate(cert)
	}
	raw, err := x509.CreateCertificate(rand.Reader, cert, ca, &leafKey.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(raw)
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256(raw)
	entry.Fingerprint = hex.EncodeToString(hash[:])
	roots := x509.NewCertPool()
	roots.AddCert(ca)
	auth := NewMTLSAuthenticator(roots)
	if err = auth.Replace([]Authorization{entry}, time.Now()); err != nil {
		t.Fatal(err)
	}
	return auth, tls.Certificate{Certificate: [][]byte{raw}, PrivateKey: leafKey, Leaf: leaf}, entry
}
func authenticatedFixture(t *testing.T, idle time.Duration) (*Server, *tls.Config, string, *activity.Tracker) {
	auth, cert, _ := authFixture(t, nil)
	server, client, address, tracker := fixture(t, auth, idle)
	client.Certificates = []tls.Certificate{cert}
	return server, client, address, tracker
}
func TestMTLSCertificateValidation(t *testing.T) {
	for name, mutate := range map[string]func(*x509.Certificate){"valid": nil, "expired": func(c *x509.Certificate) { c.NotAfter = time.Now().Add(-time.Second) }, "future": func(c *x509.Certificate) { c.NotBefore = time.Now().Add(time.Minute) }, "binding": func(c *x509.Certificate) { c.URIs[0].Host = uuid.NewString() }, "cn": func(c *x509.Certificate) { c.Subject.CommonName = uuid.NewString() }, "server_eku": func(c *x509.Certificate) { c.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth} }, "extra_san": func(c *x509.Certificate) { c.DNSNames = []string{"example.com"} }} {
		t.Run(name, func(t *testing.T) {
			auth, cert, entry := authFixture(t, mutate)
			r := &http.Request{TLS: &tls.ConnectionState{HandshakeComplete: true, PeerCertificates: []*x509.Certificate{cert.Leaf}}}
			identity, err := auth.Authenticate(context.Background(), r)
			if name == "valid" {
				if err != nil || identity.Device != entry.Device {
					t.Fatal("valid rejected", err)
				}
				for range 4 {
					if _, err = auth.Authenticate(context.Background(), r); err != nil {
						t.Fatal("repeat rejected", err)
					}
				}
			} else if err == nil {
				t.Fatal("invalid certificate accepted")
			}
		})
	}
	auth, cert, entry := authFixture(t, nil)
	r := &http.Request{TLS: &tls.ConnectionState{HandshakeComplete: true, PeerCertificates: []*x509.Certificate{cert.Leaf}}}
	other, _, _ := authFixture(t, nil)
	if _, err := other.Authenticate(context.Background(), r); err == nil {
		t.Fatal("wrong CA accepted")
	}
	for name, entries := range map[string][]Authorization{"removed": {}, "disabled": {}, "rotated": {{Device: entry.Device, Generation: entry.Generation, Identity: uuid.New(), Fingerprint: entry.Fingerprint}}, "reenrolled": {{Device: entry.Device, Generation: uuid.New(), Identity: entry.Identity, Fingerprint: entry.Fingerprint}}} {
		t.Run(name, func(t *testing.T) {
			if err := auth.Replace(entries, time.Now()); err != nil {
				t.Fatal(err)
			}
			if _, err := auth.Authenticate(context.Background(), r); err == nil {
				t.Fatal("revoked accepted")
			}
		})
	}
	// A backend outage turns readiness red but keeps the last known good
	// snapshot authorizing devices until the retain window ends.
	if err := auth.Replace([]Authorization{entry}, time.Now().Add(-AuthorizationMaxAge)); err != nil {
		t.Fatal(err)
	}
	if auth.Ready() {
		t.Fatal("stale snapshot ready")
	}
	if _, err := auth.Authenticate(context.Background(), r); err != nil {
		t.Fatal("last known good snapshot rejected during a backend outage")
	}
	if auth.AuthorizedDevices() != 1 {
		t.Fatal("retained snapshot must still count its devices")
	}
	if err := auth.Replace([]Authorization{entry}, time.Now().Add(-AuthorizationRetainAge)); err != nil {
		t.Fatal(err)
	}
	if _, err := auth.Authenticate(context.Background(), r); err == nil {
		t.Fatal("expired snapshot accepted")
	}
	if auth.AuthorizedDevices() != 0 {
		t.Fatal("expired snapshot must report zero devices")
	}
	for _, request := range []*http.Request{{}, {TLS: &tls.ConnectionState{}}, {TLS: &tls.ConnectionState{HandshakeComplete: true, PeerCertificates: []*x509.Certificate{nil}}}} {
		if _, err := auth.Authenticate(context.Background(), request); err == nil {
			t.Fatal("missing certificate accepted")
		}
	}
}

// An empty authorization snapshot is a valid production state while the global
// Relay runtime is disabled. Readiness is about infrastructure, not device count.
func TestMTLSEmptyAuthorizationSnapshotIsReady(t *testing.T) {
	auth := NewMTLSAuthenticator(x509.NewCertPool())
	if err := auth.Replace(nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	if !auth.Ready() {
		t.Fatal("empty authorization snapshot must be ready")
	}
	if got := auth.AuthorizedDevices(); got != 0 {
		t.Fatalf("authorized devices: %d", got)
	}
}

func TestMTLSHandshakeAndRepeatedSessions(t *testing.T) {
	auth, certificate, _ := authFixture(t, nil)
	_, config, address, _ := fixture(t, auth, time.Second)
	for _, present := range []bool{false, true, true} {
		clientConfig := config.Clone()
		if present {
			clientConfig.Certificates = []tls.Certificate{certificate}
		}
		transport := &http3.Transport{TLSClientConfig: clientConfig}
		request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://"+address+"/", nil)
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("X-Device-ID", uuid.NewString())
		response, err := transport.RoundTrip(request)
		if !present && err == nil {
			_ = response.Body.Close()
			t.Fatal("missing certificate reached application")
		}
		if present {
			if err != nil {
				t.Fatal(err)
			}
			_ = response.Body.Close()
			if response.StatusCode != http.StatusMethodNotAllowed {
				t.Fatal("authenticated session did not reach H3 handler")
			}
		}
		_ = transport.Close()
	}
}

func TestMTLSSnapshotConcurrentReplacement(t *testing.T) {
	auth, certificate, entry := authFixture(t, nil)
	request := &http.Request{TLS: &tls.ConnectionState{HandshakeComplete: true, PeerCertificates: []*x509.Certificate{certificate.Leaf}}}
	var group sync.WaitGroup
	for range 8 {
		group.Go(func() {
			for range 40 {
				_, _ = auth.Authenticate(context.Background(), request)
				_ = auth.Replace([]Authorization{entry}, time.Now())
				_ = auth.Ready()
				_ = auth.AuthorizedDevices()
			}
		})
	}
	group.Wait()
	if err := auth.Replace([]Authorization{entry, entry}, time.Now()); err == nil {
		t.Fatal("duplicate identity accepted")
	}
	if err := auth.Replace(make([]Authorization, MaxAuthorizations+1), time.Now()); err == nil {
		t.Fatal("unbounded snapshot accepted")
	}
}

// A restart during a backend outage starts from the saved snapshot: not
// ready, but still usable until the retain window ends.
func TestMTLSRetainedSnapshotIsUsableButNotReady(t *testing.T) {
	auth := NewMTLSAuthenticator(x509.NewCertPool())
	entry := Authorization{Device: uuid.New(), Generation: uuid.New(), Identity: uuid.New(), Fingerprint: "abababababababababababababababababababababababababababababababab"}
	if err := auth.Replace([]Authorization{entry}, time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if auth.Ready() || !auth.Usable() {
		t.Fatal("an hour-old snapshot must be usable but not ready")
	}
	entries, at := auth.Snapshot()
	if len(entries) != 1 || entries[0] != entry || time.Since(at) < time.Hour {
		t.Fatal("snapshot must return entries with their confirmation time")
	}
	if err := auth.Replace(entries, time.Now().Add(-AuthorizationRetainAge)); err != nil {
		t.Fatal(err)
	}
	if auth.Usable() {
		t.Fatal("expired snapshot must not be usable")
	}
}

func TestMTLSVerificationCacheNeverOutlivesAuthorizationOrValidity(t *testing.T) {
	auth, cert, entry := authFixture(t, nil)
	r := &http.Request{TLS: &tls.ConnectionState{HandshakeComplete: true, PeerCertificates: []*x509.Certificate{cert.Leaf}}}
	if _, err := auth.Authenticate(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(cert.Leaf.Raw)
	if !auth.chainVerified(sum, time.Now()) {
		t.Fatal("verified chain not cached")
	}
	if auth.chainVerified(sum, cert.Leaf.NotAfter) || auth.chainVerified(sum, cert.Leaf.NotBefore.Add(-time.Second)) {
		t.Fatal("cache used outside the certificate validity")
	}
	if err := auth.Replace(nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := auth.Authenticate(context.Background(), r); err == nil {
		t.Fatal("cached chain bypassed revocation")
	}
	if err := auth.Replace([]Authorization{entry}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := auth.Authenticate(context.Background(), r); err != nil {
		t.Fatal(err)
	}
}
