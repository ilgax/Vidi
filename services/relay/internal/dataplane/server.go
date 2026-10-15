package dataplane

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"dns/categorydata"
	"relay/internal/activity"
	"relay/internal/policycache"

	"github.com/google/uuid"
	masque "github.com/quic-go/masque-go"
	"github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/http3"
	"github.com/yosida95/uritemplate/v3"
)

type Policy interface {
	Decide(string, string) policycache.Decision
	State() string
}
type Config struct {
	Endpoint                              string
	TLS                                   *tls.Config
	MaxFlows, PerDeviceFlows, MaxSessions int
	IdleTimeout, MaxLifetime              time.Duration
	// Private destinations are only permitted by explicit embedding in test labs;
	// the production executable exposes no environment switch for this option.
	PermitPrivateDestinations bool
}

func DefaultConfig() Config {
	return Config{Endpoint: "https://relay.vidi.ilgax.dev/.well-known/masque/udp/{target_host}/{target_port}/", MaxFlows: 4096, PerDeviceFlows: 256, MaxSessions: 512, IdleTimeout: 5 * time.Minute, MaxLifetime: 24 * time.Hour}
}

type Server struct {
	config                                                              Config
	auth                                                                Authenticator
	policy                                                              Policy
	tracker                                                             *activity.Tracker
	template                                                            *uritemplate.Template
	server                                                              *http3.Server
	proxy                                                               masque.Proxy
	mu                                                                  sync.Mutex
	devices                                                             map[uuid.UUID]int
	active                                                              int
	closing                                                             bool
	cancel                                                              context.CancelFunc
	ctx                                                                 context.Context
	Accepted, Denied, Rejected, Unreachable, UploadBytes, DownloadBytes atomic.Uint64
	DatagramDrops, CapacityRejected                                     atomic.Uint64
	sessions                                                            atomic.Int64
	serving                                                             atomic.Bool
}

func New(config Config, auth Authenticator, policy Policy, tracker *activity.Tracker) (*Server, error) {
	if auth == nil || policy == nil || tracker == nil || config.MaxFlows < 1 || config.MaxFlows > 16384 || config.PerDeviceFlows < 1 || config.PerDeviceFlows > config.MaxFlows || config.MaxSessions < 1 || config.MaxSessions > 4096 || config.IdleTimeout <= 0 || config.MaxLifetime <= 0 {
		return nil, errors.New("invalid relay configuration")
	}
	template, err := uritemplate.New(config.Endpoint)
	if err != nil {
		return nil, errors.New("invalid relay endpoint")
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &Server{config: config, auth: auth, policy: policy, tracker: tracker, template: template, devices: map[uuid.UUID]int{}, ctx: ctx, cancel: cancel}
	s.server = &http3.Server{TLSConfig: config.TLS, QUICConfig: &quic.Config{EnableDatagrams: true, Allow0RTT: false, MaxIncomingStreams: int64(config.PerDeviceFlows), MaxIdleTimeout: 2 * time.Minute, InitialStreamReceiveWindow: 64 << 10, MaxStreamReceiveWindow: 256 << 10, InitialConnectionReceiveWindow: 256 << 10, MaxConnectionReceiveWindow: 1 << 20, MaxIncomingUniStreams: 8}, EnableDatagrams: true, MaxHeaderBytes: 8192, Handler: s,
		ConnContext: func(ctx context.Context, conn *quic.Conn) context.Context {
			if s.sessions.Add(1) > int64(config.MaxSessions) {
				s.sessions.Add(-1)
				_ = conn.CloseWithError(0, "capacity")
				return ctx
			}
			context.AfterFunc(conn.Context(), func() { s.sessions.Add(-1) })
			return ctx
		}}
	return s, nil
}
func (s *Server) Ready() bool { return s.auth.Ready() && s.serving.Load() }

// usable is implemented by authenticators that keep a last known good
// snapshot past readiness, so Relay can start during a backend outage.
type usable interface{ Usable() bool }

// Serving reports whether the listener is up and still authorizing devices,
// including from a retained snapshot while the backend is unreachable.
func (s *Server) Serving() bool {
	if u, ok := s.auth.(usable); ok {
		return u.Usable() && s.serving.Load()
	}
	return s.Ready()
}

func (s *Server) Serve(conn net.PacketConn) error {
	if u, ok := s.auth.(usable); ok && !u.Usable() || !ok && !s.auth.Ready() {
		return ErrAuthenticationUnavailable
	}
	if s.config.TLS == nil {
		return errors.New("relay TLS is required")
	}
	s.serving.Store(true)
	defer s.serving.Store(false)
	return s.server.Serve(conn)
}
func (s *Server) Shutdown(ctx context.Context) error {
	s.mu.Lock()
	s.closing = true
	s.serving.Store(false)
	s.mu.Unlock()
	err := s.server.Shutdown(ctx)
	s.cancel() // bounded graceful period ended; close remaining forwarding sockets
	_ = s.proxy.Close()
	_ = s.server.Close()
	s.tracker.Flush(time.Now())
	return err
}
func (s *Server) acquire(id uuid.UUID) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing || s.active >= s.config.MaxFlows || s.devices[id] >= s.config.PerDeviceFlows {
		return false
	}
	s.active++
	s.devices[id]++
	return true
}
func (s *Server) release(id uuid.UUID) {
	s.mu.Lock()
	s.active--
	s.devices[id]--
	if s.devices[id] == 0 {
		delete(s.devices, id)
	}
	s.mu.Unlock()
}
func (s *Server) Active() int { s.mu.Lock(); defer s.mu.Unlock(); return s.active }
func (s *Server) diagnostic(id uuid.UUID, kind, reason string, count uint64) {
	// Diagnostic sampling is bounded without per-claim or destination maps.
	if count != 1 && count%1024 != 0 {
		return
	}
	args := []any{"service", "relay", "event_type", kind, "reason", reason}
	if id != uuid.Nil {
		args = append(args, "device_id", id.String())
	}
	slog.Info("Relay diagnostic", args...)
}
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodConnect || r.ProtoMajor != 3 {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if r.TLS == nil || !r.TLS.HandshakeComplete {
		w.WriteHeader(http.StatusTooEarly)
		return
	}
	identity, err := s.auth.Authenticate(r.Context(), r)
	if err != nil || identity.Device == uuid.Nil {
		s.diagnostic(uuid.Nil, "relay.auth_rejected", "unverified", s.Rejected.Add(1))
		if !s.auth.Ready() {
			w.WriteHeader(http.StatusServiceUnavailable)
		} else {
			w.WriteHeader(http.StatusProxyAuthRequired)
		}
		return
	}
	if !s.acquire(identity.Device) {
		s.diagnostic(identity.Device, "relay.capacity_rejected", "flows", s.CapacityRejected.Add(1))
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	defer s.release(identity.Device)
	ctx, cancel := context.WithTimeout(r.Context(), s.config.MaxLifetime)
	defer cancel()
	stop := context.AfterFunc(s.ctx, cancel)
	defer stop()
	target := r.Host
	transport := "tcp"
	var udpRequest *masque.ProxyRequest
	if r.Proto == "connect-udp" {
		transport = "udp"
		r.Host = templateAuthority(r.Host)
		if r.URL != nil {
			r.URL.Host = templateAuthority(r.URL.Host)
		}
		udpRequest, err = masque.ParseProxyRequest(r, s.template)
		if err != nil {
			w.WriteHeader(400)
			return
		}
		target = udpRequest.Target
	} else if r.Proto != "HTTP/3.0" && r.Proto != "HTTP/3" {
		w.WriteHeader(501)
		return
	}
	host, port, err := net.SplitHostPort(target)
	if err != nil {
		w.WriteHeader(400)
		return
	}
	p, err := strconv.Atoi(port)
	if err != nil || p < 1 || p > 65535 {
		w.WriteHeader(400)
		return
	}
	hostname := ""
	ip, ipErr := netip.ParseAddr(host)
	if ipErr != nil {
		hostname, err = categorydata.NormalizeDomain(host)
		if err != nil {
			w.WriteHeader(400)
			return
		}
		host = hostname
	} else {
		ip = ip.Unmap()
		host = ip.String()
	}
	decision := s.policy.Decide(identity.Device.String(), host)
	destination := activity.Destination{Device: identity.Device.String(), Hostname: hostname, Transport: transport, Decision: "allow", Reason: decision.Reason, PolicyState: decision.State}
	if ipErr == nil {
		destination.IP = ip.String()
	}
	if !decision.Allowed {
		destination.Decision = "deny"
		flow := s.tracker.Start(destination, time.Now())
		s.tracker.End(flow, time.Now())
		s.diagnostic(identity.Device, "relay.blocked", decision.Reason, s.Denied.Add(1))
		w.WriteHeader(http.StatusForbidden)
		return
	}
	resolveCtx, resolveCancel := context.WithTimeout(ctx, 10*time.Second)
	defer resolveCancel()
	addresses := []netip.Addr{ip}
	if ipErr != nil {
		addresses, err = net.DefaultResolver.LookupNetIP(resolveCtx, "ip", host)
		if err != nil {
			// A broken container resolver fails every hostname while IP-only
			// traffic keeps working; keep that visible in logs and metrics.
			s.diagnostic(identity.Device, "relay.destination_unreachable", "resolve", s.Unreachable.Add(1))
			w.WriteHeader(502)
			return
		}
	}
	var remote net.Conn
	for _, addr := range addresses[:min(len(addresses), 8)] {
		addr = addr.Unmap()
		if !s.config.PermitPrivateDestinations && !publicDestination(addr) {
			continue
		}
		remote, err = (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext(resolveCtx, transport, net.JoinHostPort(addr.String(), port))
		if err == nil {
			destination.IP = addr.String()
			break
		}
	}
	if remote == nil {
		s.diagnostic(identity.Device, "relay.destination_unreachable", "dial", s.Unreachable.Add(1))
		w.WriteHeader(502)
		return
	}
	defer func() { _ = remote.Close() }()
	flow := s.tracker.Start(destination, time.Now())
	defer func() { s.tracker.End(flow, time.Now()) }()
	s.diagnostic(identity.Device, "relay.authenticated", decision.State, s.Accepted.Add(1))
	var last atomic.Int64
	last.Store(time.Now().UnixNano())
	count := func(upload bool, n int) {
		if n <= 0 {
			return
		}
		last.Store(time.Now().UnixNano())
		if upload {
			s.UploadBytes.Add(uint64(n))
			if flow != nil {
				flow.Upload(n)
			}
		} else {
			s.DownloadBytes.Add(uint64(n))
			if flow != nil {
				flow.Download(n)
			}
		}
	}
	// The watchdog bounds idle sockets independently of backend/telemetry state.
	done := make(chan struct{})
	defer close(done)
	go func() {
		timer := time.NewTicker(min(s.config.IdleTimeout/2, time.Second*5))
		defer timer.Stop()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				_ = remote.Close()
				return
			case now := <-timer.C:
				_, authErr := s.auth.Authenticate(ctx, r)
				if authErr != nil || now.Sub(time.Unix(0, last.Load())) >= s.config.IdleTimeout {
					cancel()
					_ = remote.Close()
					return
				}
			}
		}
	}()
	if transport == "udp" {
		s.forwardUDP(ctx, w, udpRequest, remote, count)
		return
	}
	s.forwardTCP(ctx, w, remote, count)
}

// templateAuthority drops an explicit default HTTPS port from :authority.
// masque-go compares the authority and URL to the template verbatim, so a
// client sending "relay.vidi.ilgax.dev:443" would otherwise get a 400.
func templateAuthority(authority string) string {
	if host, port, err := net.SplitHostPort(authority); err == nil && port == "443" && !strings.Contains(host, ":") {
		return host
	}
	return authority
}

// nonPublicPrefixes are globally-unicast ranges that still reach internal
// infrastructure: carrier-grade NAT / shared address space (cloud metadata and
// overlay networks) and the NAT64 prefix, which embeds any IPv4 address.
var nonPublicPrefixes = []netip.Prefix{
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("64:ff9b::/96"),
}

func publicDestination(ip netip.Addr) bool {
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
		return false
	}
	for _, prefix := range nonPublicPrefixes {
		if prefix.Contains(ip) {
			return false
		}
	}
	return true
}

type countedWriter struct {
	io.Writer
	count func(int)
}

func (w countedWriter) Write(b []byte) (int, error) {
	n, err := w.Writer.Write(b)
	w.count(n)
	return n, err
}
func (s *Server) forwardTCP(ctx context.Context, w http.ResponseWriter, remote net.Conn, count func(bool, int)) {
	w.WriteHeader(200)
	stream := w.(http3.HTTPStreamer).HTTPStream()
	stop := context.AfterFunc(ctx, func() {
		_ = remote.Close()
		stream.CancelRead(quic.StreamErrorCode(http3.ErrCodeNoError))
		stream.CancelWrite(quic.StreamErrorCode(http3.ErrCodeNoError))
	})
	defer stop()
	defer stream.CancelRead(quic.StreamErrorCode(http3.ErrCodeNoError))
	defer func() { _ = stream.Close() }()
	var group sync.WaitGroup
	group.Add(1)
	go func() {
		defer group.Done()
		_, _ = io.Copy(countedWriter{remote, func(n int) { count(true, n) }}, stream)
		if tcp, ok := remote.(*net.TCPConn); ok {
			_ = tcp.CloseWrite()
		}
	}()
	_, _ = io.Copy(countedWriter{stream, func(n int) { count(false, n) }}, remote)
	_ = stream.Close()
	stream.CancelRead(quic.StreamErrorCode(http3.ErrCodeNoError))
	_ = remote.Close()
	group.Wait()
}

// udpFlowBuffer is requested per forwarding socket; the kernel caps it at
// net.core.rmem_max/wmem_max (about 208 KiB by default).
const udpFlowBuffer = 256 << 10

// masque-go deliberately owns all MASQUE/HTTP datagram framing. Its concrete
// UDP socket API is adapted with a loopback bridge for periodic byte accounting,
// bounded cancellation and timeouts. The extra socket/copy cost is explicit.
func (s *Server) forwardUDP(ctx context.Context, w http.ResponseWriter, request *masque.ProxyRequest, remote net.Conn, count func(bool, int)) {
	bridge, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		w.WriteHeader(503)
		return
	}
	defer func() { _ = bridge.Close() }()
	local, err := net.DialUDP("udp4", nil, bridge.LocalAddr().(*net.UDPAddr))
	if err != nil {
		w.WriteHeader(503)
		return
	}
	defer func() { _ = local.Close() }()
	// QUIC downloads (YouTube, Google, Instagram) arrive in bursts. Buffers
	// smaller than the kernel default drop those bursts whenever this process
	// is briefly descheduled, and the inner QUIC connection then slows down.
	_ = bridge.SetReadBuffer(udpFlowBuffer)
	_ = bridge.SetWriteBuffer(udpFlowBuffer)
	_ = local.SetReadBuffer(udpFlowBuffer)
	_ = local.SetWriteBuffer(udpFlowBuffer)
	if udp, ok := remote.(*net.UDPConn); ok {
		_ = udp.SetReadBuffer(udpFlowBuffer)
		_ = udp.SetWriteBuffer(udpFlowBuffer)
	}
	peer := local.LocalAddr().(*net.UDPAddr)
	w.Header().Set("Capsule-Protocol", "?1")
	stream := w.(http3.HTTPStreamer).HTTPStream()
	closeAll := func() {
		_ = bridge.Close()
		_ = local.Close()
		_ = remote.Close()
		stream.CancelRead(quic.StreamErrorCode(http3.ErrCodeNoError))
		stream.CancelWrite(quic.StreamErrorCode(http3.ErrCodeNoError))
	}
	stop := context.AfterFunc(ctx, closeAll)
	defer stop()
	var group sync.WaitGroup
	group.Add(2)
	go func() {
		defer group.Done()
		defer closeAll()
		buffer := make([]byte, 1501)
		for {
			n, from, e := bridge.ReadFromUDP(buffer)
			if e != nil {
				return
			}
			if !from.IP.Equal(peer.IP) || from.Port != peer.Port || n > 1500 {
				continue
			}
			sent, e := remote.Write(buffer[:n])
			count(true, sent)
			if e != nil {
				return
			}
		}
	}()
	go func() {
		defer group.Done()
		defer closeAll()
		buffer := make([]byte, 1501)
		for {
			n, e := remote.Read(buffer)
			if e != nil {
				return
			}
			if n > 1500 {
				s.DatagramDrops.Add(1)
				continue
			}
			sent, e := bridge.WriteToUDP(buffer[:n], peer)
			count(false, sent)
			if e != nil {
				return
			}
		}
	}()
	_ = s.proxy.ProxyConnectedSocket(w, request, local)
	closeAll()
	group.Wait()
}
func (s *Server) Metrics() string {
	authorization := ""
	if auth, ok := s.auth.(*MTLSAuthenticator); ok {
		authorization = fmt.Sprintf("vidi_relay_authorized_devices %d\n", auth.AuthorizedDevices())
	}
	return authorization + fmt.Sprintf("vidi_relay_ready %d\nvidi_relay_active_flows %d\nvidi_relay_accepted_total %d\nvidi_relay_denied_total %d\nvidi_relay_auth_rejected_total %d\nvidi_relay_destination_unreachable_total %d\nvidi_relay_uploaded_bytes_total %d\nvidi_relay_downloaded_bytes_total %d\nvidi_relay_telemetry_dropped_total %d\nvidi_relay_policy_degraded %d\nvidi_relay_udp_dropped_total %d\nvidi_relay_capacity_rejected_total %d\nvidi_relay_sessions %d\n", boolInt(s.Ready()), s.Active(), s.Accepted.Load(), s.Denied.Load(), s.Rejected.Load(), s.Unreachable.Load(), s.UploadBytes.Load(), s.DownloadBytes.Load(), s.tracker.Dropped.Load(), boolInt(s.policy.State() != "healthy"), s.DatagramDrops.Load(), s.CapacityRejected.Load(), s.sessions.Load())
}
func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}
