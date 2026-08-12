package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"codeberg.org/miekg/dns"
	"codeberg.org/miekg/dns/dnsutil"
)

// probeQuery builds a raw DNS query for the reserved probe name.
func probeQuery(t *testing.T, name string, qtype uint16) []byte {
	t.Helper()
	msg := new(dns.Msg)
	dnsutil.SetQuestion(msg, dnsutil.Fqdn(name), qtype)
	if err := msg.Pack(); err != nil {
		t.Fatal(err)
	}
	return append([]byte(nil), msg.Data...)
}

// probeRequest builds a POST /dns-query carrying the raw payload with the
// probe header set.
func probeRequest(t *testing.T, body []byte, token string) *http.Request {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/dns-query", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/dns-message")
	if token != "" {
		req.Header.Set("X-Device-ID", token)
	}
	req.Header.Set(probeHeader, "1")
	return req
}

// installProbeLogSpy counts log writes carrying the reserved probe domain
// so tests can assert the probe itself never produces browsing logs. The
// swap happens through the delivery seam, but the background log worker may
// still be draining items queued by earlier tests in the same package; those
// carry ordinary user domains and are filtered out here so they cannot
// corrupt the probe assertion.
func installProbeLogSpy(t *testing.T) *int32 {
	t.Helper()
	var count int32
	oldSend := logSender.Load().(func(logPayload))
	logSender.Store(func(payload logPayload) {
		if payload.Domain == "vidi-health-check.invalid" {
			atomic.AddInt32(&count, 1)
		}
	})
	t.Cleanup(func() { logSender.Store(oldSend) })
	return &count
}

func TestDoHProbe_SuccessIs204AndNeverLogs(t *testing.T) {
	setBlocks(nil, nil)
	resetDedup()
	logSpy := installProbeLogSpy(t)

	upURL, upClose := mockUpstream(t)
	defer upClose()
	oldUpstream := upstream
	upstream = upURL
	defer func() { upstream = oldUpstream }()

	w := httptest.NewRecorder()
	handleDoH(w, probeRequest(t, probeQuery(t, "vidi-health-check.invalid.", dns.TypeA), testToken(testDeviceUUID)))

	if w.Code != http.StatusNoContent {
		t.Fatalf("probe = %d, want 204", w.Code)
	}
	if w.Body.Len() != 0 {
		t.Fatalf("probe must carry no DNS body, got %d bytes", w.Body.Len())
	}
	if got := atomic.LoadInt32(logSpy); got != 0 {
		t.Fatalf("probe must never create browsing logs, got %d writes", got)
	}
}

func TestDoHProbe_ExercisesUpstream(t *testing.T) {
	// Point upstream at a dead port: the probe must fail closed (502),
	// proving the upstream resolver dependency is part of the probed path.
	setBlocks(nil, nil)
	resetDedup()

	oldUpstream := upstream
	upstream = "http://127.0.0.1:1/dns-query"
	defer func() { upstream = oldUpstream }()

	w := httptest.NewRecorder()
	handleDoH(w, probeRequest(t, probeQuery(t, "vidi-health-check.invalid.", dns.TypeA), testToken(testDeviceUUID)))

	if w.Code != http.StatusBadGateway {
		t.Fatalf("probe with broken upstream = %d, want 502", w.Code)
	}
}

func TestDoHProbe_RejectsArbitraryQuery(t *testing.T) {
	setBlocks(nil, nil)
	resetDedup()

	upURL, upClose := mockUpstream(t)
	defer upClose()
	oldUpstream := upstream
	upstream = upURL
	defer func() { upstream = oldUpstream }()

	// A normal user query sneaking the probe header must be rejected.
	w := httptest.NewRecorder()
	handleDoH(w, probeRequest(t, packedDNSQuery(t), testToken(testDeviceUUID)))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("arbitrary query with probe header = %d, want 400", w.Code)
	}
}

func TestDoHProbe_RejectsWrongQType(t *testing.T) {
	setBlocks(nil, nil)
	resetDedup()

	w := httptest.NewRecorder()
	handleDoH(w, probeRequest(t, probeQuery(t, "vidi-health-check.invalid.", dns.TypeAAAA), testToken(testDeviceUUID)))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("probe with AAAA = %d, want 400", w.Code)
	}
}

func TestDoHProbe_RejectsWrongName(t *testing.T) {
	setBlocks(nil, nil)
	resetDedup()

	w := httptest.NewRecorder()
	handleDoH(w, probeRequest(t, probeQuery(t, "example.com.", dns.TypeA), testToken(testDeviceUUID)))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("probe with wrong name = %d, want 400", w.Code)
	}
}

func TestDoHProbe_RejectsTwoQuestions(t *testing.T) {
	setBlocks(nil, nil)
	resetDedup()

	msg := new(dns.Msg)
	dnsutil.SetQuestion(msg, dnsutil.Fqdn("vidi-health-check.invalid."), dns.TypeA)
	msg.Question = append(msg.Question, msg.Question[0])
	if err := msg.Pack(); err != nil {
		t.Fatal(err)
	}

	w := httptest.NewRecorder()
	handleDoH(w, probeRequest(t, append([]byte(nil), msg.Data...), testToken(testDeviceUUID)))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("probe with two questions = %d, want 400", w.Code)
	}
}

func TestDoHProbe_StillAuthenticates(t *testing.T) {
	w := httptest.NewRecorder()
	req := probeRequest(t, probeQuery(t, "vidi-health-check.invalid.", dns.TypeA), "garbage-token")
	handleDoH(w, req)
	// Probe must never bypass authentication: garbage signal => 401.
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("probe with invalid token = %d, want 401", w.Code)
	}
}

func TestDoHProbe_WithoutHeaderIsNormalQuery(t *testing.T) {
	setBlocks(nil, nil)
	resetDedup()

	upURL, upClose := mockUpstream(t)
	defer upClose()
	oldUpstream := upstream
	upstream = upURL
	defer func() { upstream = oldUpstream }()

	// The same exact reserved question WITHOUT the header is a normal query:
	// it resolves, logs, and returns the DNS body (must NOT be 204).
	req := dohRequest(t, mustProbeMsg(t), testToken(testDeviceUUID))
	req.Header.Set(probeHeader, "0") // explicitly off
	w := httptest.NewRecorder()
	handleDoH(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("reserved name without probe header = %d, want 200", w.Code)
	}
	if w.Body.Len() == 0 {
		t.Fatal("normal query must return a DNS body")
	}
}

func mustProbeMsg(t *testing.T) *dns.Msg {
	t.Helper()
	msg := new(dns.Msg)
	dnsutil.SetQuestion(msg, dnsutil.Fqdn("vidi-health-check.invalid."), dns.TypeA)
	if err := msg.Pack(); err != nil {
		t.Fatal(err)
	}
	return msg
}
