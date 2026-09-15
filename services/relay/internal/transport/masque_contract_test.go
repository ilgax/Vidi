package transport

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"time"

	masque "github.com/quic-go/masque-go"
	"github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/http3"
	"github.com/yosida95/uritemplate/v3"
)

// This is a regression contract for the precise rollout blocker, not an HTTP/2
// implementation. Even a successfully parsed target cannot make an HTTP/2
// ResponseWriter satisfy masque-go's unconditional HTTP/3 stream assertion.
func TestPinnedMASQUECannotProxyHTTP2UDP(t *testing.T) {
	if CheckDelivery() == nil {
		t.Fatal("incomplete transport must not allow profile delivery")
	}
	conn, err := net.DialUDP("udp", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 9})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	writer := httptest.NewRecorder()
	if _, ok := any(writer).(http3.HTTPStreamer); ok {
		t.Fatal("test requires a non-HTTP/3 response writer")
	}
	var recovered any
	func() {
		defer func() { recovered = recover() }()
		proxy := &masque.Proxy{}
		_ = proxy.ProxyConnectedSocket(writer, &masque.ProxyRequest{Target: "127.0.0.1:9"}, conn)
	}()
	if recovered == nil {
		t.Fatal("library contract changed; re-audit HTTP/2 UDP and capsule support")
	}
	assertion, ok := recovered.(*runtime.TypeAssertionError)
	if !ok || !strings.Contains(assertion.Error(), "http3.HTTPStreamer") {
		t.Fatalf("unexpected library failure: %T", recovered)
	}
}

// An actual UDP echo over a local TLS/QUIC HTTP/3 connection establishes what
// the maintained library DOES support. This is not physical-iPad acceptance.
func TestPinnedMASQUEHTTP3UDPEcho(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cert := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour),
		IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(leaf)
	echo, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	echoDone := make(chan struct{})
	go func() {
		defer close(echoDone)
		buf := make([]byte, 1500)
		n, addr, readErr := echo.ReadFromUDP(buf)
		if readErr == nil {
			_, _ = echo.WriteToUDP(buf[:n], addr)
		}
	}()
	defer func() { _ = echo.Close(); <-echoDone }()
	listener, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = listener.Close() }()
	template := uritemplate.MustNew("https://" + listener.LocalAddr().String() + "/.well-known/masque/udp/{target_host}/{target_port}/")
	proxy := &masque.Proxy{}
	defer func() { _ = proxy.Close() }()
	server := &http3.Server{TLSConfig: &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}, MinVersion: tls.VersionTLS13, NextProtos: []string{http3.NextProtoH3}},
		QUICConfig: &quic.Config{EnableDatagrams: true}, EnableDatagrams: true,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			parsed, parseErr := masque.ParseProxyRequest(r, template)
			if parseErr != nil {
				w.WriteHeader(400)
				return
			}
			// The fixture cannot forward to arbitrary destinations.
			if parsed.Target != echo.LocalAddr().String() {
				w.WriteHeader(403)
				return
			}
			_ = proxy.Proxy(w, parsed)
		})}
	serverDone := make(chan struct{})
	go func() { defer close(serverDone); _ = server.Serve(listener) }()
	defer func() { _ = server.Close(); <-serverDone }()
	request, err := masque.NewRequest(ctx, template, echo.LocalAddr().String())
	if err != nil {
		t.Fatal(err)
	}
	client := &masque.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS13, NextProtos: []string{http3.NextProtoH3}}}
	flow, response, err := client.Dial(request)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = flow.Close() }()
	if response.StatusCode != 200 {
		t.Fatal("CONNECT-UDP rejected")
	}
	_ = flow.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := flow.WriteTo([]byte("relay-contract"), echo.LocalAddr()); err != nil {
		t.Fatal(err)
	}
	buffer := make([]byte, 1500)
	n, _, err := flow.ReadFrom(buffer)
	if err != nil {
		t.Fatal(err)
	}
	if string(buffer[:n]) != "relay-contract" {
		t.Fatal("UDP echo mismatch")
	}
}
