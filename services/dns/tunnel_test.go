package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestParseTunnelTarget(t *testing.T) {
	cases := []struct {
		host, port string
		wantHost   string
		wantPort   int
		ok         bool
	}{
		{"www.YouTube.com.", "443", "www.youtube.com", 443, true},
		{"example.com", "80", "example.com", 80, true},
		{"[2606:4700::1111]", "443", "2606:4700::1111", 443, true},
		{"1.1.1.1", "443", "1.1.1.1", 443, true},
		{"example.com", "22", "", 0, false},
		{"example.com", "", "", 0, false},
		{"", "443", "", 0, false},
		{"bad host", "443", "", 0, false},
		{strings.Repeat("a", 254), "443", "", 0, false},
	}
	for _, tc := range cases {
		host, port, err := parseTunnelTarget(tc.host, tc.port)
		if (err == nil) != tc.ok || host != tc.wantHost || port != tc.wantPort {
			t.Errorf("parseTunnelTarget(%q, %q) = %q, %d, %v", tc.host, tc.port, host, port, err)
		}
	}
}

func TestPublicTunnelAddress(t *testing.T) {
	for _, raw := range []string{"127.0.0.1", "10.1.2.3", "172.18.0.5", "192.168.1.1", "169.254.169.254",
		"100.64.0.1", "0.0.0.0", "0.1.2.3", "255.255.255.255", "224.0.0.1", "::1", "fd00::1", "fe80::1", "::"} {
		if publicTunnelAddress(net.ParseIP(raw)) {
			t.Errorf("%s must not be reachable through the tunnel", raw)
		}
	}
	for _, raw := range []string{"142.250.185.78", "1.1.1.1", "2606:4700::1111"} {
		if !publicTunnelAddress(net.ParseIP(raw)) {
			t.Errorf("%s should be reachable through the tunnel", raw)
		}
	}
}

func TestResolveTunnelTargetRejectsMixedPrivateAnswers(t *testing.T) {
	old := tunnelResolve
	t.Cleanup(func() { tunnelResolve = old })
	tunnelResolve = func(context.Context, string) ([]net.IPAddr, error) {
		return []net.IPAddr{{IP: net.ParseIP("142.250.185.78")}, {IP: net.ParseIP("172.18.0.2")}}, nil
	}
	if _, err := resolveTunnelTarget(context.Background(), "rebind.example"); !errors.Is(err, errTunnelPrivate) {
		t.Fatalf("mixed answer err = %v, want private rejection", err)
	}
	tunnelResolve = func(context.Context, string) ([]net.IPAddr, error) {
		return []net.IPAddr{{IP: net.ParseIP("2606:4700::1111")}, {IP: net.ParseIP("1.1.1.1")}}, nil
	}
	ip, err := resolveTunnelTarget(context.Background(), "one.example")
	if err != nil || ip.String() != "1.1.1.1" {
		t.Fatalf("resolve = %v, %v; want IPv4 preferred", ip, err)
	}
}

func TestAcquireTunnelSlotCapsPerDevice(t *testing.T) {
	oldMax := tunnelMaxPerDevice
	tunnelMaxPerDevice = 2
	t.Cleanup(func() { tunnelMaxPerDevice = oldMax })
	first, ok1 := acquireTunnelSlot("cap-device")
	second, ok2 := acquireTunnelSlot("cap-device")
	_, ok3 := acquireTunnelSlot("cap-device")
	if !ok1 || !ok2 || ok3 {
		t.Fatalf("slots = %v %v %v, want true true false", ok1, ok2, ok3)
	}
	first()
	first() // releasing twice must not free a second slot
	if _, ok := acquireTunnelSlot("cap-device"); !ok {
		t.Fatal("released slot was not reusable")
	}
	if _, ok := acquireTunnelSlot("cap-device"); ok {
		t.Fatal("double release freed an extra slot")
	}
	second()
}

// tunnelTestServer routes every dial to a local echo server and installs a
// policy that blocks blocked.example for the test device.
func tunnelTestServer(t *testing.T) (*httptest.Server, *int) {
	t.Helper()
	echo, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = echo.Close() })
	go func() {
		for {
			conn, err := echo.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer func() { _ = c.Close() }()
				buffer := make([]byte, 1024)
				for {
					n, err := c.Read(buffer)
					if n > 0 {
						_, _ = c.Write([]byte(strings.ToUpper(string(buffer[:n]))))
					}
					if err != nil {
						return
					}
				}
			}(conn)
		}
	}()

	dials := 0
	oldAuth, oldResolve, oldDial := tunnelAuthenticate, tunnelResolve, tunnelDial
	tunnelAuthenticate = func(r *http.Request) (string, error) {
		if r.Header.Get("X-Device-ID") != "good-token" {
			return "", errAuthInvalidToken
		}
		return "tunnel-device", nil
	}
	tunnelResolve = func(context.Context, string) ([]net.IPAddr, error) {
		return []net.IPAddr{{IP: net.ParseIP("142.250.185.78")}}, nil
	}
	tunnelDial = func(ctx context.Context, address string) (net.Conn, error) {
		dials++
		if address != "142.250.185.78:443" {
			t.Errorf("dialed %s, want the resolved public address", address)
		}
		return (&net.Dialer{}).DialContext(ctx, "tcp", echo.Addr().String())
	}
	policyMu.Lock()
	oldPolicy := activePolicy
	activePolicy = &policySnapshot{devices: map[string]devicePolicy{
		"tunnel-device": {rules: map[string]domainRule{"blocked.example": {action: "block"}}},
	}}
	policyMu.Unlock()
	t.Cleanup(func() {
		tunnelAuthenticate, tunnelResolve, tunnelDial = oldAuth, oldResolve, oldDial
		policyMu.Lock()
		activePolicy = oldPolicy
		policyMu.Unlock()
	})

	server := httptest.NewServer(credentialSafeHandler(http.NotFoundHandler()))
	t.Cleanup(server.Close)
	return server, &dials
}

func dialTestTunnel(server *httptest.Server, token, host string) (*websocket.Conn, *http.Response, error) {
	header := http.Header{}
	header.Set("X-Device-ID", token)
	header.Set(tunnelHostHeader, host)
	header.Set(tunnelPortHeader, "443")
	url := "ws" + strings.TrimPrefix(server.URL, "http") + tunnelPath
	return websocket.DefaultDialer.Dial(url, header)
}

func TestTunnelCarriesBytesBothWays(t *testing.T) {
	server, dials := tunnelTestServer(t)
	conn, _, err := dialTestTunnel(server, "good-token", "www.youtube.com")
	if err != nil {
		t.Fatalf("dial tunnel: %v", err)
	}
	defer func() { _ = conn.Close() }()
	if err := conn.WriteMessage(websocket.BinaryMessage, []byte("hello")); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	_, payload, err := conn.ReadMessage()
	if err != nil || string(payload) != "HELLO" {
		t.Fatalf("echo = %q, %v", payload, err)
	}
	if *dials != 1 {
		t.Fatalf("dials = %d, want 1", *dials)
	}
}

func TestTunnelRejectsBlockedHostsAndBadTokens(t *testing.T) {
	server, dials := tunnelTestServer(t)
	if _, resp, err := dialTestTunnel(server, "good-token", "www.blocked.example"); err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("blocked host response = %v, %v; want 403", resp, err)
	}
	if _, resp, err := dialTestTunnel(server, "bad-token", "www.youtube.com"); err == nil || resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("bad token response = %v, %v; want 401", resp, err)
	}
	if *dials != 0 {
		t.Fatalf("rejected tunnels dialed %d times", *dials)
	}
}

func TestTunnelRequiresWebSocket(t *testing.T) {
	server, _ := tunnelTestServer(t)
	resp, err := http.Get(server.URL + tunnelPath)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("plain GET status = %d, want 400", resp.StatusCode)
	}
	resp, err = http.Get(server.URL + tunnelPath + "?host=x")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("query string status = %d, want 404", resp.StatusCode)
	}

}
