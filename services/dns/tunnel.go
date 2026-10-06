package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
)

// Full-tunnel mode: the Android app runs a local HTTP proxy and carries each
// proxied connection to this endpoint as one WebSocket of raw bytes. The
// device authenticates with the same signed token as DoH, the target host is
// checked against the device's DNS policy and logged as DNS activity, and only
// public addresses on web ports are dialed.

const (
	tunnelPath       = "/tunnel"
	tunnelHostHeader = "X-Vidi-Tunnel-Host"
	tunnelPortHeader = "X-Vidi-Tunnel-Port"
	tunnelBufferSize = 32 * 1024
)

var (
	tunnelIdleTimeout  = 5 * time.Minute
	tunnelDialTimeout  = 10 * time.Second
	tunnelWriteTimeout = 30 * time.Second

	tunnelAllowedPorts = map[int]bool{80: true, 443: true}

	// Opening a connection is cheap for a browser and it opens many; the
	// budget is generous while still capping a leaked token.
	tunnelLimiter            = newTokenBucketLimiter(5, 120)
	tunnelMaxPerDevice int64 = 96
	tunnelMaxTotal     int64 = 2048

	tunnelActiveTotal atomic.Int64
	tunnelActiveByDev sync.Map // device ID -> *atomic.Int64

	tunnelUpgrader = websocket.Upgrader{
		ReadBufferSize:   tunnelBufferSize,
		WriteBufferSize:  tunnelBufferSize,
		HandshakeTimeout: 10 * time.Second,
		// Native clients only; there is no browser origin to check.
		CheckOrigin: func(*http.Request) bool { return true },
	}

	// Overridable in tests.
	tunnelResolve = func(ctx context.Context, host string) ([]net.IPAddr, error) {
		return net.DefaultResolver.LookupIPAddr(ctx, host)
	}
	tunnelDial = func(ctx context.Context, address string) (net.Conn, error) {
		dialer := net.Dialer{Timeout: tunnelDialTimeout, KeepAlive: 30 * time.Second}
		return dialer.DialContext(ctx, "tcp", address)
	}
	tunnelAuthenticate = authenticateTunnel
)

var (
	errTunnelTarget  = errors.New("invalid tunnel target")
	errTunnelPrivate = errors.New("tunnel target is not a public address")
)

// authenticateTunnel accepts only the signed device token. The tunnel has its
// own rate limiter so browsing never consumes the device's DNS budget.
func authenticateTunnel(r *http.Request) (string, error) {
	rawHeader := strings.TrimSpace(r.Header.Get("X-Device-ID"))
	if rawHeader == "" {
		return "", errAuthMissingDeviceID
	}
	deviceID, err := verifyDeviceToken(rawHeader, os.Getenv("SECRET_KEY"), os.Getenv("SECRET_KEY_K1"))
	if err != nil {
		if !dohPreAuthLimiter.allow("preauth:" + getClientIP(r)) {
			return "", errAuthRateLimit
		}
		return "", errAuthInvalidToken
	}
	if !tunnelLimiter.allow(deviceID) {
		return "", errAuthRateLimit
	}
	authorized, authErr := deviceAuthorized(r.Context(), deviceID)
	if authErr != nil {
		return "", errAuthBackend
	}
	if !authorized {
		return "", errAuthDeviceRejected
	}
	return deviceID, nil
}

// parseTunnelTarget validates the requested host and port. IP literals are
// accepted; their policy check then only matches IP rules.
func parseTunnelTarget(rawHost, rawPort string) (string, int, error) {
	host := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(rawHost)), ".")
	host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	port, err := strconv.Atoi(strings.TrimSpace(rawPort))
	if err != nil || !tunnelAllowedPorts[port] || host == "" || len(host) > 253 {
		return "", 0, errTunnelTarget
	}
	if net.ParseIP(host) != nil {
		return host, port, nil
	}
	if _, ok := normalizeDNSName(host); !ok {
		return "", 0, errTunnelTarget
	}
	return host, port, nil
}

var cgnatBlock = &net.IPNet{IP: net.IPv4(100, 64, 0, 0), Mask: net.CIDRMask(10, 32)}

// publicTunnelAddress keeps the tunnel from reaching the server's own private
// networks (database, Core, Docker bridges) or anything that is not unicast.
func publicTunnelAddress(ip net.IP) bool {
	if ip == nil || ip.IsUnspecified() || ip.IsLoopback() || ip.IsPrivate() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsInterfaceLocalMulticast() ||
		ip.IsMulticast() || cgnatBlock.Contains(ip) {
		return false
	}
	if v4 := ip.To4(); v4 != nil {
		return v4[0] != 0 && !(v4[0] == 255 && v4[1] == 255 && v4[2] == 255 && v4[3] == 255)
	}
	return true
}

func resolveTunnelTarget(ctx context.Context, host string) (net.IP, error) {
	if ip := net.ParseIP(host); ip != nil {
		if !publicTunnelAddress(ip) {
			return nil, errTunnelPrivate
		}
		return ip, nil
	}
	addresses, err := tunnelResolve(ctx, host)
	if err != nil {
		return nil, err
	}
	var chosen net.IP
	for _, address := range addresses {
		if !publicTunnelAddress(address.IP) {
			// One private answer poisons the whole set: never pick a public
			// sibling of a name that also points inside the server.
			return nil, errTunnelPrivate
		}
		// Prefer IPv4: the production host may lack IPv6 egress.
		if chosen == nil || (chosen.To4() == nil && address.IP.To4() != nil) {
			chosen = address.IP
		}
	}
	if chosen == nil {
		return nil, errTunnelTarget
	}
	return chosen, nil
}

func acquireTunnelSlot(deviceID string) (func(), bool) {
	value, _ := tunnelActiveByDev.LoadOrStore(deviceID, new(atomic.Int64))
	perDevice := value.(*atomic.Int64)
	if perDevice.Add(1) > tunnelMaxPerDevice {
		perDevice.Add(-1)
		return nil, false
	}
	if tunnelActiveTotal.Add(1) > tunnelMaxTotal {
		tunnelActiveTotal.Add(-1)
		perDevice.Add(-1)
		return nil, false
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			tunnelActiveTotal.Add(-1)
			perDevice.Add(-1)
		})
	}, true
}

func tunnelAuthStatus(err error) int {
	switch {
	case errors.Is(err, errAuthMissingDeviceID):
		return http.StatusBadRequest
	case errors.Is(err, errAuthRateLimit):
		return http.StatusTooManyRequests
	case errors.Is(err, errAuthBackend):
		return http.StatusServiceUnavailable
	default:
		return http.StatusUnauthorized
	}
}

func handleTunnel(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet || !websocket.IsWebSocketUpgrade(r) {
		http.Error(w, "websocket upgrade required", http.StatusBadRequest)
		return
	}
	deviceID, err := tunnelAuthenticate(r)
	if err != nil {
		status := tunnelAuthStatus(err)
		http.Error(w, http.StatusText(status), status)
		return
	}
	host, port, err := parseTunnelTarget(r.Header.Get(tunnelHostHeader), r.Header.Get(tunnelPortHeader))
	if err != nil {
		http.Error(w, "invalid target", http.StatusBadRequest)
		return
	}

	clientIP := getClientIP(r)
	decision, err := evaluatePolicy(deviceID, host)
	if err != nil || validatePolicyDecision(decision) != nil {
		slog.Error("Tunnel policy evaluation failed closed", "event_type", "tunnel.policy_failed", "device_id", deviceID, "err", err)
		http.Error(w, "policy unavailable", http.StatusServiceUnavailable)
		return
	}
	// Proxied apps never resolve the name themselves, so the tunnel is where
	// the visit becomes DNS activity for the dashboard.
	queueDnsObservation(deviceID, host, clientIP, decision, nil)
	if decision.blocked {
		http.Error(w, "blocked", http.StatusForbidden)
		return
	}

	release, ok := acquireTunnelSlot(deviceID)
	if !ok {
		http.Error(w, http.StatusText(http.StatusTooManyRequests), http.StatusTooManyRequests)
		return
	}
	defer release()

	ctx, cancel := context.WithTimeout(r.Context(), tunnelDialTimeout)
	ip, err := resolveTunnelTarget(ctx, host)
	if err != nil {
		cancel()
		status := http.StatusBadGateway
		if errors.Is(err, errTunnelPrivate) {
			status = http.StatusForbidden
		}
		http.Error(w, http.StatusText(status), status)
		return
	}
	upstream, err := tunnelDial(ctx, net.JoinHostPort(ip.String(), strconv.Itoa(port)))
	cancel()
	if err != nil {
		http.Error(w, http.StatusText(http.StatusBadGateway), http.StatusBadGateway)
		return
	}
	defer upstream.Close()

	conn, err := tunnelUpgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	// The HTTP server's request deadlines survive the hijack; the tunnel
	// manages its own idle deadlines from here on.
	_ = conn.NetConn().SetDeadline(time.Time{})
	conn.SetReadLimit(tunnelBufferSize * 4)

	pipeTunnel(conn, upstream)
}

// pipeTunnel copies bytes both ways until either side closes or the
// connection idles out.
func pipeTunnel(conn *websocket.Conn, upstream net.Conn) {
	done := make(chan struct{}, 2)
	var closeOnce sync.Once
	closeBoth := func() {
		closeOnce.Do(func() {
			_ = upstream.Close()
			_ = conn.Close()
		})
	}

	// Client -> target.
	go func() {
		defer func() { done <- struct{}{} }()
		for {
			_ = conn.SetReadDeadline(time.Now().Add(tunnelIdleTimeout))
			messageType, payload, err := conn.ReadMessage()
			if err != nil {
				if tcp, ok := upstream.(*net.TCPConn); ok {
					_ = tcp.CloseWrite()
					return
				}
				closeBoth()
				return
			}
			if messageType != websocket.BinaryMessage || len(payload) == 0 {
				continue
			}
			_ = upstream.SetWriteDeadline(time.Now().Add(tunnelWriteTimeout))
			if _, err := upstream.Write(payload); err != nil {
				closeBoth()
				return
			}
		}
	}()

	// Target -> client.
	go func() {
		defer func() { done <- struct{}{} }()
		buffer := make([]byte, tunnelBufferSize)
		for {
			_ = upstream.SetReadDeadline(time.Now().Add(tunnelIdleTimeout))
			n, err := upstream.Read(buffer)
			if n > 0 {
				_ = conn.SetWriteDeadline(time.Now().Add(tunnelWriteTimeout))
				if writeErr := conn.WriteMessage(websocket.BinaryMessage, buffer[:n]); writeErr != nil {
					closeBoth()
					return
				}
			}
			if err != nil {
				if errors.Is(err, io.EOF) {
					_ = conn.SetWriteDeadline(time.Now().Add(tunnelWriteTimeout))
					_ = conn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""))
				}
				closeBoth()
				return
			}
		}
	}()

	<-done
	<-done
	closeBoth()
}
