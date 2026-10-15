// Relay owns the production H3/QUIC listener. Missing trust, TLS or database
// infrastructure fails startup visibly; usage is decided by Core's runtime.
package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"dns/categorydata"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"relay/internal/activity"
	"relay/internal/backend"
	"relay/internal/dataplane"
	"relay/internal/policycache"
	"relay/internal/statefile"
	"relay/internal/upstream"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"relay/internal/transport"
)

func monitor(dns *upstream.Checker, servers ...*dataplane.Server) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// No request logger, URL capture, Sentry, or forwarding on this listener.
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		switch r.URL.Path {
		case "/livez":
			w.WriteHeader(http.StatusOK)
		case "/readyz":
			if len(servers) > 0 && servers[0].Ready() {
				w.WriteHeader(http.StatusOK)
				return
			}
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, transport.Blocker+"\n")
		case "/servingz":
			// Whether devices can actually use Relay right now: listener up,
			// authorization usable (fresh or retained) and names resolvable.
			// Core removes Relay profiles when this stays false.
			if len(servers) > 0 && servers[0].Serving() && dns != nil && dns.Healthy() {
				w.WriteHeader(http.StatusOK)
				return
			}
			w.WriteHeader(http.StatusServiceUnavailable)
		case "/upstreamz":
			// Separate from readiness: restarting Relay cannot fix the resolver.
			if dns != nil && dns.Healthy() {
				w.WriteHeader(http.StatusOK)
				return
			}
			w.WriteHeader(http.StatusServiceUnavailable)
		case "/metrics":
			w.Header().Set("Content-Type", "text/plain; version=0.0.4")
			_, _ = fmt.Fprintf(w, "vidi_relay_udp_receive_buffer_bytes %d\nvidi_relay_udp_send_buffer_bytes %d\n", listenerReceiveBuffer.Load(), listenerSendBuffer.Load())
			if dns != nil {
				_, _ = fmt.Fprintf(w, "vidi_relay_upstream_dns_ok %d\nvidi_relay_upstream_dns_failures_total %d\n", boolInt(dns.Healthy()), dns.Failures.Load())
			}
			if len(servers) > 0 {
				_, _ = io.WriteString(w, servers[0].Metrics())
				return
			}
			_, _ = io.WriteString(w, "# Relay dataplane metrics unavailable\n")
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
}

func main() {
	if len(os.Args) == 2 && os.Args[1] == "--healthcheck" {
		// Process liveness is not enough: the dataplane must report ready with
		// fresh authorization snapshots before deployment accepts this container.
		client := &http.Client{Timeout: 2 * time.Second}
		for _, path := range []string{"/livez", "/readyz"} {
			resp, err := client.Get("http://127.0.0.1:8090" + path)
			if err != nil {
				os.Exit(1)
			}
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				os.Exit(1)
			}
		}
		return
	}
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	// Upstream masque-go uses the standard logger for stream errors. Suppress
	// those unstructured diagnostics; our counters/events contain no request data.
	log.SetOutput(io.Discard)
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer cancel()
	// Last known good snapshots survive restarts, so a Relay on its own host
	// can start and keep serving while the main server is down.
	state := statefile.Open(os.Getenv("RELAY_STATE_DIRECTORY"))
	auth, authStop, err := productionAuth(ctx, state)
	if err != nil {
		// reason carries only fixed, secret-free classification strings.
		slog.Error("Relay authentication initialization failed", "service", "relay", "event_type", "relay.authentication_unavailable", "reason", err.Error())
		os.Exit(1)
	}
	defer authStop()
	relay, stop, err := startRelay(ctx, auth, state)
	if err != nil {
		slog.Error("Relay initialization failed", "service", "relay", "event_type", "relay.start_failed", "reason", err.Error())
		os.Exit(1)
	}
	defer stop()
	dns := upstream.New(net.DefaultResolver)
	go dns.Run(ctx)
	server := &http.Server{Addr: ":8090", Handler: monitor(dns, relay), ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 4096}
	go func() {
		<-ctx.Done()
		shutdown, done := context.WithTimeout(context.Background(), 5*time.Second)
		defer done()
		_ = server.Shutdown(shutdown)
	}()
	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		slog.Error("Relay monitor unavailable", "service", "relay", "event_type", "relay.monitor_failed")
		os.Exit(1)
	}
}

// relayTLSFiles prefers the versioned generation pointer written by the
// certificate helper and falls back to the flat pair for a pre-generation
// deployment. A present but unusable pointer never silently falls back: startup
// fails visibly instead of serving stale certificate material.
func relayTLSFiles(root string) (string, string) {
	current := filepath.Join(root, "current")
	if _, err := os.Lstat(current); err == nil {
		return filepath.Join(current, "fullchain.pem"), filepath.Join(current, "privkey.pem")
	}
	return filepath.Join(root, "fullchain.pem"), filepath.Join(root, "privkey.pem")
}

// The production adapter verifies dedicated Relay certificates and bounded current-device authorization.
// The process is always the real dataplane: TLS, the H3/QUIC listener, policy
// and telemetry workers, and authorization snapshots are required infrastructure.
func startRelay(ctx context.Context, auth *dataplane.MTLSAuthenticator, state *statefile.Dir) (*dataplane.Server, func(), error) {
	if auth == nil {
		return nil, func() {}, errors.New("production mTLS adapter required")
	}
	workerCtx, cancel := context.WithCancel(ctx)
	var workers sync.WaitGroup
	// Track every flow the dataplane may admit, or busy iPads lose activity rows.
	tracker := activity.New(dataplane.DefaultConfig().MaxFlows, 16384, 32)
	var classifier policycache.Classifier
	if index, err := categorydata.OpenIndex("/app/data/categories.db", "/app/data/manifest.json"); err == nil {
		classifier = index
	}
	cache := policycache.New(classifier)
	if saved, _, err := statefile.Load[policycache.Snapshot](state, "policy"); err == nil {
		// Serve the saved rules as last known good until the backend answers.
		cache.Install(saved, time.Now())
		cache.Failed()
	}
	tracker.PolicyState = cache.State
	config := dataplane.DefaultConfig()
	certificate, privateKey := relayTLSFiles("/run/relay-tls")
	cert, err := tls.LoadX509KeyPair(certificate, privateKey)
	if err != nil {
		cancel()
		return nil, func() {}, errors.New("public relay TLS unavailable")
	}
	config.TLS = auth.TLSConfig(cert)
	relay, err := dataplane.New(config, auth, cache, tracker)
	if err != nil {
		cancel()
		return nil, func() {}, err
	}
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		cancel()
		return nil, func() {}, errors.New("relay database unavailable")
	}
	poolConfig, e := pgxpool.ParseConfig(dsn)
	if e != nil {
		cancel()
		return nil, func() {}, errors.New("invalid relay database configuration")
	}
	poolConfig.MaxConns = 3
	poolConfig.MinConns = 0
	poolConfig.ConnConfig.RuntimeParams["application_name"] = "vidi-relay"
	pool, e := pgxpool.NewWithConfig(workerCtx, poolConfig)
	if e != nil {
		cancel()
		return nil, func() {}, errors.New("relay database unavailable")
	}
	workers.Add(2)
	go func() { defer workers.Done(); backend.RunPolicy(workerCtx, pool, cache, state) }()
	go func() { defer workers.Done(); backend.RunTelemetry(workerCtx, pool, tracker) }()
	workers.Add(1)
	go func() {
		defer workers.Done()
		sample := time.NewTicker(time.Second)
		flush := time.NewTicker(10 * time.Second)
		defer sample.Stop()
		defer flush.Stop()
		for {
			select {
			case <-workerCtx.Done():
				return
			case at := <-sample.C:
				tracker.Sample(at)
			case at := <-flush.C:
				tracker.Flush(at)
			}
		}
	}()
	stop := func() {
		shutdown, done := context.WithTimeout(context.Background(), 5*time.Second)
		_ = relay.Shutdown(shutdown)
		done()
		cancel()
		workers.Wait()
		pool.Close()
		if closer, ok := classifier.(interface{ Close() error }); ok {
			_ = closer.Close()
		}
	}
	listener, e := net.ListenPacket("udp", ":8443")
	if e != nil {
		stop()
		return nil, func() {}, errors.New("relay listener unavailable")
	}
	sizeListenerBuffers(listener)
	workers.Add(1)
	go func() {
		defer workers.Done()
		defer func() { _ = listener.Close() }()
		if e := relay.Serve(listener); e != nil && workerCtx.Err() == nil {
			slog.Error("Relay listener stopped", "service", "relay", "event_type", "relay.transport_failed")
		}
	}()
	return relay, stop, nil
}

// Production always initializes the real adapter. Missing CA trust, database
// connectivity or authorization initialization fails startup visibly; no
// rollout switch can downgrade Relay to a process that only serves health.
func productionAuth(ctx context.Context, state *statefile.Dir) (*dataplane.MTLSAuthenticator, func(), error) {
	pem, err := os.ReadFile("/run/relay-auth/ca.pem")
	if err != nil {
		return nil, func() {}, errors.New("relay trust unavailable")
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(pem) {
		return nil, func() {}, errors.New("relay trust invalid")
	}
	config, err := pgxpool.ParseConfig(os.Getenv("DATABASE_URL"))
	if err != nil {
		return nil, func() {}, errors.New("relay authorization backend invalid")
	}
	config.MaxConns = 1
	config.MinConns = 0
	config.ConnConfig.RuntimeParams["application_name"] = "vidi-relay-auth"
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, func() {}, errors.New("relay authorization backend unavailable")
	}
	auth := dataplane.NewMTLSAuthenticator(roots)
	initial, cancel := context.WithTimeout(ctx, 5*time.Second)
	err = backend.RefreshAuthorization(initial, pool, auth)
	cancel()
	if err != nil {
		// Start from the saved snapshot, keeping its original confirmation
		// time so the retain window is never extended by restarting.
		entries, at, loadErr := statefile.Load[[]dataplane.Authorization](state, "authorization")
		if loadErr != nil || time.Since(at) >= dataplane.AuthorizationRetainAge || auth.Replace(entries, at) != nil {
			pool.Close()
			return nil, func() {}, err
		}
		slog.Warn("Relay started from saved authorization", "service", "relay", "event_type", "relay.authorization_from_disk")
	}
	worker, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); backend.RunAuthorization(worker, pool, auth, state) }()
	return auth, func() { stop(); <-done; pool.Close() }, nil
}

// One UDP socket carries every iPad's QUIC connection. quic-go wants about
// 7 MiB of socket buffer; with the kernel default (about 208 KiB) bursts from
// several iPads overflow it, packets are dropped and every connected iPad
// slows down. The container cannot raise the limit itself, so the host needs
// net.core.rmem_max/wmem_max raised (docs/ios-network-relay.md).
const desiredListenerBuffer = 7 << 20

var listenerReceiveBuffer, listenerSendBuffer atomic.Int64

func sizeListenerBuffers(listener net.PacketConn) {
	udp, ok := listener.(*net.UDPConn)
	if !ok {
		return
	}
	_ = udp.SetReadBuffer(desiredListenerBuffer)
	_ = udp.SetWriteBuffer(desiredListenerBuffer)
	raw, err := udp.SyscallConn()
	if err != nil {
		return
	}
	var receive, send int
	_ = raw.Control(func(fd uintptr) {
		// Linux reports double the requested size to account for bookkeeping.
		receive, _ = syscall.GetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_RCVBUF)
		send, _ = syscall.GetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_SNDBUF)
	})
	listenerReceiveBuffer.Store(int64(receive))
	listenerSendBuffer.Store(int64(send))
	if receive < desiredListenerBuffer || send < desiredListenerBuffer {
		slog.Warn("Relay UDP buffers are too small; raise net.core.rmem_max and wmem_max on the host", "service", "relay", "event_type", "relay.udp_buffers_small", "receive_bytes", receive, "send_bytes", send, "wanted_bytes", desiredListenerBuffer)
	}
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}
