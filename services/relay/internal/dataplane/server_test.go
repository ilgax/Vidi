package dataplane

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"relay/internal/activity"
	"relay/internal/policycache"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	masque "github.com/quic-go/masque-go"
	"github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/http3"
	"github.com/yosida95/uritemplate/v3"
)

type testAuth struct{ reject bool }

// waitForAccounting polls the asynchronous proxy counters until the exact
// totals are observed. It never relaxes the equality requirement; it only
// stops the client's read completion from racing the server-side copy loop.
func waitForAccounting(t *testing.T, s *Server, upload, download uint64) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for (s.UploadBytes.Load() != upload || s.DownloadBytes.Load() != download) &&
		time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if s.UploadBytes.Load() != upload || s.DownloadBytes.Load() != download {
		t.Fatalf(
			"accounting mismatch: uploaded=%d downloaded=%d",
			s.UploadBytes.Load(),
			s.DownloadBytes.Load(),
		)
	}
}

func (a testAuth) Ready() bool { return true }
func (a testAuth) Authenticate(context.Context, *http.Request) (Identity, error) {
	if a.reject {
		return Identity{}, ErrAuthenticationUnavailable
	}
	return Identity{uuid.MustParse("1ebd89cc-d4a7-4568-b4fa-dd6b7ac0e299")}, nil
}
func fixture(t *testing.T, auth Authenticator, idle time.Duration) (*Server, *tls.Config, string, *activity.Tracker) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cert := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour), IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, _ := x509.ParseCertificate(der)
	roots := x509.NewCertPool()
	roots.AddCert(leaf)
	listener, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	config := DefaultConfig()
	config.Endpoint = "https://" + listener.LocalAddr().String() + "/.well-known/masque/udp/{target_host}/{target_port}/"
	config.PermitPrivateDestinations = true
	config.IdleTimeout = idle
	config.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
	if mtls, ok := auth.(*MTLSAuthenticator); ok {
		config.TLS = mtls.TLSConfig(config.TLS.Certificates[0])
	}
	tracker := activity.New(64, 256, 1)
	server, err := New(config, auth, policycache.New(nil), tracker)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { defer close(done); _ = server.Serve(listener) }()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		_ = server.Shutdown(ctx)
		_ = listener.Close()
		<-done
	})
	return server, &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS13, NextProtos: []string{http3.NextProtoH3}}, listener.LocalAddr().String(), tracker
}
func awaitIdle(t *testing.T, s *Server) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if s.Active() == 0 {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("leaked %d flows", s.Active())
}
func TestTCPForwardingAndCancellation(t *testing.T) {
	for _, address := range []string{"127.0.0.1:0", "[::1]:0"} {
		t.Run(address, func(t *testing.T) {
			echo, err := net.Listen("tcp", address)
			if err != nil {
				t.Skipf("loopback unavailable: %v", err)
			}
			defer func() { _ = echo.Close() }()
			go func() {
				c, e := echo.Accept()
				if e == nil {
					defer func() { _ = c.Close() }()
					_, _ = io.Copy(c, c)
				}
			}()
			s, tlsConfig, relay, tracker := authenticatedFixture(t, time.Second)
			conn, err := quic.DialAddr(t.Context(), relay, tlsConfig, &quic.Config{EnableDatagrams: true})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = conn.CloseWithError(0, "") }()
			transport := &http3.Transport{EnableDatagrams: true}
			defer func() { _ = transport.Close() }()
			stream, err := transport.NewClientConn(conn).OpenRequestStream(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			req, _ := http.NewRequest(http.MethodConnect, "https://"+echo.Addr().String(), nil)
			if err = stream.SendRequestHeader(req); err != nil {
				t.Fatal(err)
			}
			response, err := stream.ReadResponse()
			if err != nil {
				t.Fatal(err)
			}
			if response.StatusCode != 200 {
				t.Fatal(response.StatusCode)
			}
			for i := 0; i < 3; i++ {
				if _, err = stream.Write([]byte("hello")); err != nil {
					t.Fatal(err)
				}
				buf := make([]byte, 5)
				if _, err = io.ReadFull(stream, buf); err != nil {
					t.Fatal(err)
				}
				if string(buf) != "hello" {
					t.Fatal("echo mismatch")
				}
				tracker.Flush(time.Now())
			}
			waitForAccounting(t, s, 15, 15)
			if tracker.Dropped.Load() == 0 {
				t.Fatal("full telemetry queue did not drop")
			}
			stream.CancelRead(0)
			stream.CancelWrite(0)
			awaitIdle(t, s)
		})
	}
}
func TestUDPForwardingAndIdleCleanup(t *testing.T) {
	for _, address := range []string{"127.0.0.1:0", "[::1]:0"} {
		t.Run(address, func(t *testing.T) {
			addr, _ := net.ResolveUDPAddr("udp", address)
			echo, err := net.ListenUDP("udp", addr)
			if err != nil {
				t.Skipf("loopback unavailable: %v", err)
			}
			defer func() { _ = echo.Close() }()
			go func() {
				buf := make([]byte, 1500)
				for {
					n, peer, e := echo.ReadFromUDP(buf)
					if e != nil {
						return
					}
					_, _ = echo.WriteToUDP(buf[:n], peer)
				}
			}()
			s, tlsConfig, relay, _ := authenticatedFixture(t, 200*time.Millisecond)
			client := &masque.Transport{TLSClientConfig: tlsConfig}
			request, err := masque.NewRequest(t.Context(), uritemplate.MustNew("https://"+relay+"/.well-known/masque/udp/{target_host}/{target_port}/"), echo.LocalAddr().String())
			if err != nil {
				t.Fatal(err)
			}
			flow, response, err := client.Dial(request)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = flow.Close() }()
			if response.StatusCode != 200 {
				t.Fatal(response.StatusCode)
			}
			_ = flow.SetDeadline(time.Now().Add(2 * time.Second))
			_, err = flow.WriteTo([]byte("datagram"), echo.LocalAddr())
			if err != nil {
				t.Fatal(err)
			}
			buf := make([]byte, 1500)
			n, _, err := flow.ReadFrom(buf)
			if err != nil {
				t.Fatal(err)
			}
			if string(buf[:n]) != "datagram" {
				t.Fatal("echo mismatch")
			}
			awaitIdle(t, s)
			waitForAccounting(t, s, 8, 8)
		})
	}
}
func TestProductionAdapterCannotListen(t *testing.T) {
	s, err := New(DefaultConfig(), UnconfiguredAuthenticator{}, policycache.New(nil), activity.New(1, 1, 1))
	if err != nil {
		t.Fatal(err)
	}
	if s.Ready() || s.Serve(nil) != ErrAuthenticationUnavailable {
		t.Fatal("auth gate opened")
	}
}
func TestUnverifiedIdentityNeverForwards(t *testing.T) {
	var logs synchronizedBuffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	defer slog.SetDefault(old)
	s, tlsConfig, relay, _ := fixture(t, testAuth{true}, time.Second)
	conn, err := quic.DialAddr(t.Context(), relay, tlsConfig, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.CloseWithError(0, "") }()
	transport := &http3.Transport{}
	defer func() { _ = transport.Close() }()
	stream, err := transport.NewClientConn(conn).OpenRequestStream(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest(http.MethodConnect, "https://127.0.0.1:9", nil)
	claim := uuid.NewString()
	req.Header.Set("X-Device-ID", claim)
	req.Header.Set("Proxy-Authorization", "secret-must-not-be-logged")
	if err = stream.SendRequestHeader(req); err != nil {
		t.Fatal(err)
	}
	response, err := stream.ReadResponse()
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(logs.Copy(), []byte(claim)) || bytes.Contains(logs.Copy(), []byte("secret-must-not-be-logged")) {
		t.Fatal("unverified claim or secret logged")
	}
	if response.StatusCode != 407 || s.Accepted.Load() != 0 {
		t.Fatal("unauthenticated flow allowed")
	}
}

func TestPolicyDenialBeforeDestinationLookup(t *testing.T) {
	s, tlsConfig, relay, _ := fixture(t, testAuth{}, time.Second)
	cache := s.policy.(*policycache.Cache)
	cache.Install(policycache.Snapshot{"1ebd89cc-d4a7-4568-b4fa-dd6b7ac0e299": {Rules: map[string]policycache.Rule{"blocked.invalid": {Action: "block"}}}}, time.Now())
	cache.Failed() // last-known-good must still deny during a backend outage
	conn, err := quic.DialAddr(t.Context(), relay, tlsConfig, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.CloseWithError(0, "") }()
	transport := &http3.Transport{}
	defer func() { _ = transport.Close() }()
	stream, err := transport.NewClientConn(conn).OpenRequestStream(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	request, _ := http.NewRequest(http.MethodConnect, "https://sub.blocked.invalid:443", nil)
	if err = stream.SendRequestHeader(request); err != nil {
		t.Fatal(err)
	}
	response, err := stream.ReadResponse()
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != 403 || s.Denied.Load() != 1 || s.Accepted.Load() != 0 {
		t.Fatal("policy denied target was dialed")
	}
	awaitIdle(t, s)
}

func TestLimitsRejectPrivateDestinationsAndBoundFlowState(t *testing.T) {
	s, err := New(DefaultConfig(), testAuth{}, policycache.New(nil), activity.New(1, 1, 1))
	if err != nil {
		t.Fatal(err)
	}
	id := uuid.New()
	for i := 0; i < s.config.PerDeviceFlows; i++ {
		if !s.acquire(id) {
			t.Fatal("unexpected capacity")
		}
	}
	if s.acquire(id) {
		t.Fatal("unbounded per-device state")
	}
	for i := 0; i < s.config.PerDeviceFlows; i++ {
		s.release(id)
	}
	if len(s.devices) != 0 || s.Active() != 0 {
		t.Fatal("state leaked")
	}
	for _, raw := range []string{"127.0.0.1", "::1", "10.0.0.1", "::ffff:192.168.1.1", "169.254.169.254", "fe80::1", "ff02::1", "224.0.0.1", "100.100.100.200", "64:ff9b::a00:1"} {
		ip, err := netip.ParseAddr(raw)
		if err != nil {
			t.Fatal(err)
		}
		if publicDestination(ip.Unmap()) {
			t.Fatal("private destination accepted", raw)
		}
	}
	if !publicDestination(netip.MustParseAddr("1.1.1.1")) {
		t.Fatal("public destination rejected")
	}
}

type synchronizedBuffer struct {
	mu   sync.Mutex
	data bytes.Buffer
}

func (b *synchronizedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.data.Write(p)
}
func (b *synchronizedBuffer) Copy() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]byte(nil), b.data.Bytes()...)
}

func TestDefaultConfigUsesCanonicalVidiRelayEndpoint(t *testing.T) {
	const want = "https://relay.vidi.ilgax.dev/.well-known/masque/udp/{target_host}/{target_port}/"
	if got := DefaultConfig().Endpoint; got != want {
		t.Fatalf("DefaultConfig().Endpoint = %q, want %q", got, want)
	}
}

func TestConnectUDPAcceptsTheDefaultPortInAuthority(t *testing.T) {
	template := uritemplate.MustNew(DefaultConfig().Endpoint)
	for _, authority := range []string{"relay.vidi.ilgax.dev", "relay.vidi.ilgax.dev:443"} {
		target, err := url.ParseRequestURI("https://" + authority + "/.well-known/masque/udp/192.0.2.1/443/")
		if err != nil {
			t.Fatal(err)
		}
		target.Host = templateAuthority(target.Host)
		r := &http.Request{Method: http.MethodConnect, Proto: "connect-udp", Host: templateAuthority(authority), URL: target, Header: http.Header{}}
		request, err := masque.ParseProxyRequest(r, template)
		if err != nil || request.Target != "192.0.2.1:443" {
			t.Fatalf("%s: %v %+v", authority, err, request)
		}
	}
	for authority, want := range map[string]string{"relay.vidi.ilgax.dev:8443": "relay.vidi.ilgax.dev:8443", "[::1]:443": "[::1]:443"} {
		if got := templateAuthority(authority); got != want {
			t.Fatalf("%s: got %s", authority, got)
		}
	}
}
