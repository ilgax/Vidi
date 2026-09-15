// Relay currently runs only an isolated readiness monitor. It must not be
// advertised to iPads: the transport audit is blocked. See the runbook.
package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"relay/internal/transport"
)

func monitor() http.Handler {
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
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, transport.Blocker+"\n")
		case "/metrics":
			w.Header().Set("Content-Type", "text/plain; version=0.0.4")
			_, _ = io.WriteString(w, "# HELP vidi_relay_delivery_ready Whether Relay can be installed safely.\n# TYPE vidi_relay_delivery_ready gauge\nvidi_relay_delivery_ready 0\n")
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
}

func main() {
	if len(os.Args) == 2 && os.Args[1] == "--healthcheck" {
		client := &http.Client{Timeout: 2 * time.Second}
		resp, err := client.Get("http://127.0.0.1:8090/livez")
		if err != nil {
			os.Exit(1)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			os.Exit(1)
		}
		return
	}
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	if flag := strings.TrimSpace(os.Getenv("RELAY_ENABLED")); flag != "" && flag != "false" {
		slog.Error("Relay activation refused", "service", "relay", "event_type", "relay.rollout_blocked", "reason", transport.Blocker)
		os.Exit(1)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer cancel()
	server := &http.Server{Addr: ":8090", Handler: monitor(), ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 4096}
	go func() {
		<-ctx.Done()
		shutdown, done := context.WithTimeout(context.Background(), 5*time.Second)
		defer done()
		_ = server.Shutdown(shutdown)
	}()
	slog.Warn("Relay rollout blocked", "service", "relay", "event_type", "relay.rollout_blocked", "reason", transport.Blocker)
	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		slog.Error("Relay monitor unavailable", "service", "relay", "event_type", "relay.monitor_failed")
		os.Exit(1)
	}
}
