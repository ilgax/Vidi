package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"time"

	"codeberg.org/miekg/dns"
	"codeberg.org/miekg/dns/dnsutil"
)

// Exercise the configured resolver without starting policy, database or log
// workers. This proves a bounded DNS-over-HTTPS exchange, not provider identity.
func resolverPreflight(endpoint string, transport http.RoundTripper) error {
	parsed, err := url.Parse(endpoint)
	if err != nil || parsed.Scheme != "https" || parsed.Hostname() == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return fmt.Errorf("invalid HTTPS resolver configuration")
	}
	query := new(dns.Msg)
	dnsutil.SetQuestion(query, ".", dns.TypeNS)
	if err := query.Pack(); err != nil {
		return fmt.Errorf("resolver probe could not be prepared")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(query.Data))
	if err != nil {
		return fmt.Errorf("invalid resolver request")
	}
	request.Header.Set("Content-Type", "application/dns-message")
	request.Header.Set("Accept", "application/dns-message")
	client := &http.Client{
		Transport:     transport,
		Timeout:       5 * time.Second,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse },
	}
	response, err := client.Do(request)
	if err != nil {
		return fmt.Errorf("resolver TLS or connection check failed")
	}
	defer func() { _ = response.Body.Close() }()
	mediaType, _, _ := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if response.StatusCode != http.StatusOK || mediaType != "application/dns-message" {
		return fmt.Errorf("resolver did not return a DNS response")
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, 65536))
	if err != nil || len(body) > 65535 {
		return fmt.Errorf("resolver response exceeds protocol limits")
	}
	reply := &dns.Msg{Data: body}
	if err := reply.Unpack(); err != nil || !reply.Response || reply.ID != query.ID || reply.Opcode != query.Opcode || reply.Rcode != dns.RcodeSuccess || len(reply.Question) != 1 || len(reply.Answer) == 0 {
		return fmt.Errorf("resolver response could not be verified")
	}
	if !strings.EqualFold(reply.Question[0].Header().Name, query.Question[0].Header().Name) || reply.Question[0].Header().Class != dns.ClassINET || dns.RRToType(reply.Question[0]) != dns.TypeNS {
		return fmt.Errorf("resolver question did not match")
	}
	return nil
}
