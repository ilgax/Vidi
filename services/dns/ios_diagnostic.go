package main

import (
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"codeberg.org/miekg/dns"
)

const (
	iosDNSDiagnosticTokenEnv = "IOS_DNS_DIAGNOSTIC_TOKEN"
	iosDNSDiagnosticAddr     = ":8054"
	iosDNSDiagnosticPrefix   = "/dns-diagnostic/"
	iosDNSDiagnosticSuffix   = "/dns-query"
)

var (
	iosDNSDiagnosticLimiter = newTokenBucketLimiter(50, 200)
	iosDNSDiagnosticForward = forwardUpstream
)

func iosDNSDiagnosticTokenFromPath(path string) (string, bool) {
	if !strings.HasPrefix(path, iosDNSDiagnosticPrefix) || !strings.HasSuffix(path, iosDNSDiagnosticSuffix) {
		return "", false
	}
	token := strings.TrimSuffix(strings.TrimPrefix(path, iosDNSDiagnosticPrefix), iosDNSDiagnosticSuffix)
	if token == "" || strings.Contains(token, "/") {
		return "", false
	}
	return token, true
}

func iosDNSDiagnosticAuthorized(path string) bool {
	configured := strings.TrimSpace(os.Getenv(iosDNSDiagnosticTokenEnv))
	if len(configured) < 32 {
		return false
	}
	provided, ok := iosDNSDiagnosticTokenFromPath(path)
	if !ok || len(provided) != len(configured) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(provided), []byte(configured)) == 1
}

func iosDNSDiagnosticCertificateState(r *http.Request) (verify string, present bool, fingerprint string) {
	verify = strings.TrimSpace(r.Header.Get("X-Vidi-Client-Verify"))
	present = strings.TrimSpace(r.Header.Get("X-Vidi-Client-Cert")) != ""
	fingerprint = strings.TrimSpace(r.Header.Get("X-Vidi-Client-Fingerprint"))
	if verify == "" {
		verify = "NONE"
	}
	return verify, present, fingerprint
}

func handleIOSDNSDiagnostic(w http.ResponseWriter, r *http.Request) {
	// The diagnostic path is a bearer capability. Return 404 for disabled,
	// malformed, or incorrect tokens so this temporary resolver is invisible
	// unless the caller already holds the profile URL.
	if !iosDNSDiagnosticAuthorized(r.URL.Path) {
		http.NotFound(w, r)
		return
	}

	clientIP := getClientIP(r)
	if !iosDNSDiagnosticLimiter.allow("ios-dns-diagnostic:" + clientIP) {
		http.Error(w, http.StatusText(http.StatusTooManyRequests), http.StatusTooManyRequests)
		return
	}

	body, status, err := readDNSMessage(r)
	if err != nil {
		http.Error(w, err.Error(), status)
		return
	}

	msg := new(dns.Msg)
	msg.Data = body
	if err := msg.Unpack(); err != nil {
		http.Error(w, "invalid dns message", http.StatusBadRequest)
		return
	}
	if len(msg.Question) != 1 {
		http.Error(w, "exactly one question is required", http.StatusBadRequest)
		return
	}

	domain, ok := normalizeDNSName(msg.Question[0].Header().Name)
	if !ok {
		http.Error(w, "invalid dns question name", http.StatusBadRequest)
		return
	}

	verify, certPresent, fingerprint := iosDNSDiagnosticCertificateState(r)
	slog.Info(
		"iOS DNS diagnostic request",
		"client_ip", clientIP,
		"method", r.Method,
		"domain", domain,
		"client_cert_verify", verify,
		"client_cert_present", certPresent,
		"client_cert_fingerprint", fingerprint,
	)

	// This endpoint intentionally bypasses Vidi policy, device authentication,
	// DNS activity state, Core logging, WebSocket telemetry, and the shared DNS
	// response cache. It exists only to answer whether Apple's system resolver
	// activates the profile and whether it presents PayloadCertificateUUID.
	reply, err := iosDNSDiagnosticForward(msg)
	if err != nil {
		slog.Error("iOS DNS diagnostic upstream error", "domain", domain, "err", err)
		http.Error(w, "upstream error", http.StatusBadGateway)
		return
	}
	if reply == nil {
		http.Error(w, "empty upstream response", http.StatusBadGateway)
		return
	}
	if err := reply.Pack(); err != nil {
		http.Error(w, "pack error", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/dns-message")
	_, _ = w.Write(reply.Data)
}

func startIOSDNSDiagnosticServer() {
	configured := strings.TrimSpace(os.Getenv(iosDNSDiagnosticTokenEnv))
	if configured == "" {
		return
	}
	if len(configured) < 32 {
		slog.Error("iOS DNS diagnostic disabled", "err", fmt.Errorf("%s must be at least 32 characters", iosDNSDiagnosticTokenEnv))
		return
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/", handleIOSDNSDiagnostic)
	server := &http.Server{
		Addr:              iosDNSDiagnosticAddr,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	go func() {
		slog.Info("iOS DNS diagnostic endpoint enabled", "addr", iosDNSDiagnosticAddr)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			// The primary DNS service remains authoritative. A diagnostic-listener
			// failure must be visible, but must not take production DNS down.
			slog.Error("iOS DNS diagnostic server failed", "err", err)
		}
	}()
}

func init() {
	// Keep the harness completely dormant unless an operator explicitly places
	// an ephemeral bearer token in the DNS service environment and recreates it.
	startIOSDNSDiagnosticServer()
}
