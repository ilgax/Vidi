package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"codeberg.org/miekg/dns"
	"codeberg.org/miekg/dns/dnsutil"
)

func TestResolverPreflight(t *testing.T) {
	for _, mode := range []string{"valid", "redirect", "http error", "html", "oversized", "wrong question", "server failure", "query echo", "invalid DNS"} {
		t.Run(mode, func(t *testing.T) {
			targetCalls := 0
			target := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { targetCalls++ }))
			defer target.Close()
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/dns-message" || r.Header.Get("Authorization") != "" {
					t.Error("unexpected probe request")
				}
				w.Header().Set("Content-Type", "application/dns-message")
				if mode == "redirect" {
					http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
					return
				}
				if mode == "http error" {
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
				if mode == "html" {
					w.Header().Set("Content-Type", "text/html")
					_, _ = w.Write([]byte("private-response-canary"))
					return
				}
				if mode == "oversized" {
					_, _ = w.Write([]byte(strings.Repeat("x", 65536)))
					return
				}
				if mode == "invalid DNS" {
					_, _ = w.Write([]byte("private-response-canary"))
					return
				}
				body, _ := io.ReadAll(r.Body)
				query := &dns.Msg{Data: body}
				if err := query.Unpack(); err != nil {
					t.Error(err)
					return
				}
				reply := new(dns.Msg)
				dnsutil.SetReply(reply, query)
				rr, err := dns.New(". 60 IN NS a.root-servers.net.")
				if err != nil {
					t.Error(err)
					return
				}
				reply.Answer = []dns.RR{rr}
				if mode == "wrong question" {
					reply.Question[0].Header().Name = "wrong.test."
				}
				if mode == "server failure" {
					reply.Rcode = dns.RcodeServerFailure
				}
				if mode == "query echo" {
					reply.Response = false
				}
				if err := reply.Pack(); err != nil {
					t.Error(err)
					return
				}
				_, _ = w.Write(reply.Data)
			}))
			defer server.Close()
			err := resolverPreflight(server.URL+"/dns-query", server.Client().Transport)
			if (err == nil) != (mode == "valid") {
				t.Fatalf("result=%v", err)
			}
			if err != nil && strings.Contains(err.Error(), "private-") {
				t.Fatal("response leaked")
			}
			if targetCalls != 0 {
				t.Fatal("followed resolver redirect")
			}
		})
	}
}

func TestDNSConfigurationPreflightProcess(t *testing.T) {
	if os.Getenv("VIDI_TEST_CONFIGURATION_PREFLIGHT") == "1" {
		os.Args = []string{"dns-proxy", "--configuration-preflight"}
		main()
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, binary, "-test.run=^TestDNSConfigurationPreflightProcess$")
	cmd.Env = []string{"VIDI_TEST_CONFIGURATION_PREFLIGHT=1", "DNS_UPSTREAM=http://private-invalid-canary"}
	output, err := cmd.CombinedOutput()
	if err == nil || ctx.Err() != nil || !strings.Contains(string(output), "invalid HTTPS resolver configuration") || strings.Contains(string(output), "private-") {
		t.Fatalf("preflight did not exit at the worker-free boundary: %v %s", err, output)
	}
}
