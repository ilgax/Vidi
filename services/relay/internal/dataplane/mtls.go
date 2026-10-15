package dataplane

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

var ErrClientCertificate = errors.New("relay client authorization rejected")

// AuthorizationMaxAge bounds readiness: an older snapshot means backend
// refreshes are failing, so health checks go red and alerts fire.
const AuthorizationMaxAge = 2 * time.Minute

// AuthorizationRetainAge bounds how long the last known good snapshot keeps
// authorizing devices while the backend is unreachable. Revocations are written
// to the same database, so a database outage cannot hide a newer revocation,
// and strict-Relay devices keep their internet through restarts and outages.
const AuthorizationRetainAge = 24 * time.Hour
const MaxAuthorizations = 50000

type Authorization struct {
	Device, Generation, Identity uuid.UUID
	Fingerprint                  string
}

// MTLSAuthenticator verifies the certificate AND an immutable, bounded snapshot
// of current enrollment authorization. No database or network call is on-path.
// Auth freshness fails closed after AuthorizationRetainAge, independently of
// policy's fail-open behavior. Unknown or revoked certificates never pass.
type MTLSAuthenticator struct {
	roots   *x509.CertPool
	mu      sync.RWMutex
	current map[string]Authorization
	loaded  time.Time
	// verified remembers leaf certificates whose chain already verified
	// against roots, with the window that chain is valid for. Every CONNECT
	// stream and every open flow's 5 s watchdog re-authenticates, and full
	// chain verification on each of those calls costs Relay real CPU.
	verifiedMu sync.Mutex
	verified   map[[32]byte]validity
}

type validity struct{ notBefore, notAfter time.Time }

// maxVerified bounds the verification cache; it is cleared when full.
const maxVerified = 2 * MaxAuthorizations

func NewMTLSAuthenticator(roots *x509.CertPool) *MTLSAuthenticator {
	return &MTLSAuthenticator{roots: roots}
}
func (a *MTLSAuthenticator) Replace(entries []Authorization, at time.Time) error {
	if len(entries) > MaxAuthorizations {
		return ErrClientCertificate
	}
	next := make(map[string]Authorization, len(entries))
	devices := map[uuid.UUID]bool{}
	for _, e := range entries {
		hash, err := hex.DecodeString(e.Fingerprint)
		if err != nil || len(hash) != 32 || e.Device == uuid.Nil || e.Generation == uuid.Nil || e.Identity == uuid.Nil || devices[e.Device] {
			return ErrClientCertificate
		}
		if _, ok := next[e.Fingerprint]; ok {
			return ErrClientCertificate
		}
		next[e.Fingerprint] = e
		devices[e.Device] = true
	}
	a.mu.Lock()
	a.current = next
	a.loaded = at
	a.mu.Unlock()
	return nil
}
func (a *MTLSAuthenticator) Ready() bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	age := time.Since(a.loaded)
	return a.roots != nil && a.current != nil && age >= 0 && age < AuthorizationMaxAge
}

// Usable reports whether the snapshot still authorizes devices: true through
// a backend outage until AuthorizationRetainAge, while Ready is already false.
func (a *MTLSAuthenticator) Usable() bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	age := time.Since(a.loaded)
	return a.roots != nil && a.current != nil && age >= 0 && age < AuthorizationRetainAge
}

// Snapshot returns a copy of the current entries and when the backend
// confirmed them, for persisting the last known good state.
func (a *MTLSAuthenticator) Snapshot() ([]Authorization, time.Time) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	entries := make([]Authorization, 0, len(a.current))
	for _, e := range a.current {
		entries = append(entries, e)
	}
	return entries, a.loaded
}
func (a *MTLSAuthenticator) TLSConfig(server tls.Certificate) *tls.Config {
	return &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{server}, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: a.roots, SessionTicketsDisabled: true,
		VerifyConnection: func(state tls.ConnectionState) error { _, err := a.authenticate(&state); return err }}
}
func (a *MTLSAuthenticator) Authenticate(_ context.Context, r *http.Request) (Identity, error) {
	if r == nil || r.TLS == nil || !r.TLS.HandshakeComplete {
		return Identity{}, ErrClientCertificate
	}
	return a.authenticate(r.TLS)
}
func (a *MTLSAuthenticator) authenticate(state *tls.ConnectionState) (Identity, error) {
	if a.roots == nil || state == nil || len(state.PeerCertificates) == 0 {
		return Identity{}, ErrClientCertificate
	}
	cert := state.PeerCertificates[0]
	if cert == nil || cert.IsCA || len(cert.ExtKeyUsage) != 1 || cert.ExtKeyUsage[0] != x509.ExtKeyUsageClientAuth || len(cert.UnknownExtKeyUsage) != 0 || cert.KeyUsage != x509.KeyUsageDigitalSignature || len(cert.URIs) != 1 || len(cert.DNSNames) != 0 || len(cert.IPAddresses) != 0 || len(cert.EmailAddresses) != 0 {
		return Identity{}, ErrClientCertificate
	}
	sum := sha256.Sum256(cert.Raw)
	if !a.chainVerified(sum, time.Now()) {
		intermediates := x509.NewCertPool()
		for _, c := range state.PeerCertificates[1:] {
			if c == nil {
				return Identity{}, ErrClientCertificate
			}
			intermediates.AddCert(c)
		}
		chains, err := cert.Verify(x509.VerifyOptions{Roots: a.roots, Intermediates: intermediates, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}})
		if err != nil {
			return Identity{}, ErrClientCertificate
		}
		a.rememberChain(sum, chains)
	}
	fingerprint := hex.EncodeToString(sum[:])
	a.mu.RLock()
	e, ok := a.current[fingerprint]
	age := time.Since(a.loaded)
	a.mu.RUnlock()
	if !ok || age < 0 || age >= AuthorizationRetainAge {
		return Identity{}, ErrClientCertificate
	}
	uri := cert.URIs[0]
	if uri == nil || uri.String() != "vidi-relay://"+e.Device.String()+"/"+e.Generation.String()+"/"+e.Identity.String() || cert.Subject.CommonName != "vidi-relay:"+e.Identity.String() || strings.Contains(uri.String(), "%") {
		return Identity{}, ErrClientCertificate
	}
	return Identity{Device: e.Device}, nil
}

func (a *MTLSAuthenticator) chainVerified(sum [32]byte, now time.Time) bool {
	a.verifiedMu.Lock()
	defer a.verifiedMu.Unlock()
	v, ok := a.verified[sum]
	return ok && !now.Before(v.notBefore) && now.Before(v.notAfter)
}

// rememberChain caches the narrowest validity window of any verified chain,
// so an expiring intermediate or root still forces a fresh verification.
func (a *MTLSAuthenticator) rememberChain(sum [32]byte, chains [][]*x509.Certificate) {
	if len(chains) == 0 {
		return
	}
	v := validity{}
	for _, c := range chains[0] {
		if v.notBefore.IsZero() || c.NotBefore.After(v.notBefore) {
			v.notBefore = c.NotBefore
		}
		if v.notAfter.IsZero() || c.NotAfter.Before(v.notAfter) {
			v.notAfter = c.NotAfter
		}
	}
	a.verifiedMu.Lock()
	defer a.verifiedMu.Unlock()
	if a.verified == nil || len(a.verified) >= maxVerified {
		a.verified = map[[32]byte]validity{}
	}
	a.verified[sum] = v
}

// AuthorizedDevices is a safe aggregate for operational visibility, never an
// identity listing. Expired snapshots report zero usable authorizations.
func (a *MTLSAuthenticator) AuthorizedDevices() int {
	a.mu.RLock()
	defer a.mu.RUnlock()
	age := time.Since(a.loaded)
	if age < 0 || age >= AuthorizationRetainAge {
		return 0
	}
	return len(a.current)
}
