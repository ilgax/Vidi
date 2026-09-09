package main

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"codeberg.org/miekg/dns"
	"codeberg.org/miekg/dns/dnsutil"
	"codeberg.org/miekg/dns/rdata"
)

const testSecret = "test-secret-key-for-dns"
const testDeviceUUID = "c64ec066-3df5-4082-8bb9-8a016a4772f1"
const testProxyAuthKey = "test-dns-proxy-auth-key-with-32-bytes!!"

func init() {
	_ = os.Setenv("SECRET_KEY", testSecret)
	_ = os.Setenv("DNS_PROXY_AUTH_KEY", testProxyAuthKey)
	startLogWorker()
}

func TestValidateDNSProxyAuthKeyRequiresHighEntropyLength(t *testing.T) {
	if err := validateDNSProxyAuthKey("too-short"); err == nil {
		t.Fatal("short DNS proxy credentials must be rejected")
	}
	if err := validateDNSProxyAuthKey(testProxyAuthKey); err != nil {
		t.Fatalf("test DNS proxy credential rejected: %v", err)
	}
}

// testToken returns a valid v1 HMAC-signed token for the given device UUID.
func testToken(deviceUUID string) string {
	msg := fmt.Sprintf("v1.%s", deviceUUID)
	mac := hmac.New(sha256.New, []byte(testSecret))
	mac.Write([]byte(msg))
	return fmt.Sprintf("v1.%s.%s", deviceUUID, hex.EncodeToString(mac.Sum(nil)))
}

// TestVerifyDeviceToken_CanonicalFormat verifies that verifyDeviceToken
// accepts tokens generated with the canonical v1.<uuid>.<hmac> format
// using the same HMAC-SHA256 algorithm as the core security package.
// This guards against drift between the DNS and core implementations.
func TestVerifyDeviceToken_CanonicalFormat(t *testing.T) {
	token := testToken(testDeviceUUID)

	id, err := verifyDeviceToken(token, testSecret, "")
	if err != nil {
		t.Fatalf("verifyDeviceToken failed: %v", err)
	}
	if id != testDeviceUUID {
		t.Errorf("device ID mismatch: got=%s, want=%s", id, testDeviceUUID)
	}
}

func TestVerifyDeviceToken_FallbackSecret(t *testing.T) {
	fallback := "old-fallback-secret"
	token := testToken(testDeviceUUID)

	// Token was generated with testSecret; verify fallback also works
	oldToken := fmt.Sprintf("v1.%s.%s", testDeviceUUID, func() string {
		mac := hmac.New(sha256.New, []byte(fallback))
		mac.Write([]byte(fmt.Sprintf("v1.%s", testDeviceUUID))) //nolint:staticcheck // QF1012: test code, clarity preferred
		return hex.EncodeToString(mac.Sum(nil))
	}())

	id, err := verifyDeviceToken(oldToken, "wrong-primary", fallback)
	if err != nil {
		t.Fatalf("fallback verification failed: %v", err)
	}
	if id != testDeviceUUID {
		t.Errorf("device ID mismatch: got=%s, want=%s", id, testDeviceUUID)
	}

	// Primary should still work
	_, err = verifyDeviceToken(token, testSecret, fallback)
	if err != nil {
		t.Fatalf("primary verification failed: %v", err)
	}
}

func TestVerifyDeviceToken_Invalid(t *testing.T) {
	tests := []struct {
		name  string
		token string
	}{
		{"malformed", "not-a-token"},
		{"two parts", "v1.just-two-parts"},
		{"wrong prefix", "v2.uuid.sig"},
		{"bad signature", "v1." + testDeviceUUID + ".deadbeef"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := verifyDeviceToken(tc.token, testSecret, "")
			if err == nil {
				t.Error("expected error, got nil")
			}
		})
	}
}

func TestValidateSecretKey(t *testing.T) {
	tests := []struct {
		name    string
		secret  string
		wantErr bool
	}{
		{name: "valid", secret: testSecret},
		{name: "blank", secret: "", wantErr: true},
		{name: "whitespace", secret: "   ", wantErr: true},
		{name: "too short", secret: "short", wantErr: true},
		{name: "known default", secret: "changethisinproduction", wantErr: true},
		{name: "known default mixed case", secret: "ChangeThisInProduction", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateSecretKey(tt.secret)
			if (err != nil) != tt.wantErr {
				t.Fatalf("validateSecretKey() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestInitializePolicyRejectsDatabaseFailure(t *testing.T) {
	refreshCalled := false
	err := initializePolicy(
		func() error { return errors.New("database unavailable") },
		func() bool {
			refreshCalled = true
			return true
		},
	)
	if err == nil {
		t.Fatal("expected database initialization failure")
	}
	if refreshCalled {
		t.Fatal("policy refresh must not run after database initialization fails")
	}
}

func TestInitializePolicyRejectsInitialRefreshFailure(t *testing.T) {
	err := initializePolicy(func() error { return nil }, func() bool { return false })
	if err == nil {
		t.Fatal("expected initial policy refresh failure")
	}
}

func TestInitializePolicyRequiresDatabaseAndInitialRefresh(t *testing.T) {
	steps := make([]string, 0, 2)
	err := initializePolicy(
		func() error {
			steps = append(steps, "database")
			return nil
		},
		func() bool {
			steps = append(steps, "policy")
			return true
		},
	)
	if err != nil {
		t.Fatalf("initializePolicy() error = %v", err)
	}
	if got := fmt.Sprint(steps); got != "[database policy]" {
		t.Fatalf("initialization order = %s, want [database policy]", got)
	}
}

// ── rootDomain ────────────────────────────────────────────────────────────────

func TestRootDomain(t *testing.T) {
	cases := []struct {
		input string
		want  string
	}{
		{"cdn-0.instagram.com.", "instagram.com"},
		{"api.twitter.com.", "twitter.com"},
		{"instagram.com.", "instagram.com"},
		{"instagram.com", "instagram.com"},
		{"a.b.c.d.example.com.", "example.com"},
		{"sub.sub.tiktok.com.", "tiktok.com"},
		{"sub.school.co.uk.", "school.co.uk"},
		{"localhost", "localhost"},
	}
	for _, c := range cases {
		got := rootDomain(c.input)
		if got != c.want {
			t.Errorf("rootDomain(%q) = %q, want %q", c.input, got, c.want)
		}
	}
}

func TestPrepareCachedResponseUsesCurrentIDAndAgesTTL(t *testing.T) {
	query := new(dns.Msg)
	query.ID = 7
	dnsutil.SetQuestion(query, dnsutil.Fqdn("example.com"), dns.TypeA)
	reply := new(dns.Msg)
	dnsutil.SetReply(reply, query)
	reply.Answer = []dns.RR{&dns.A{
		Hdr: dns.Header{Name: "example.com.", Class: dns.ClassINET, TTL: 60},
		A:   rdata.A{Addr: netip.MustParseAddr("192.0.2.1")},
	}}
	if err := reply.Pack(); err != nil {
		t.Fatal(err)
	}

	data, err := prepareCachedResponse(reply.Data, 10*time.Second, 99)
	if err != nil {
		t.Fatal(err)
	}
	got := new(dns.Msg)
	got.Data = data
	if err := got.Unpack(); err != nil {
		t.Fatal(err)
	}
	if got.ID != 99 {
		t.Fatalf("cached response ID = %d, want 99", got.ID)
	}
	if ttl := got.Answer[0].Header().TTL; ttl != 50 {
		t.Fatalf("cached response TTL = %d, want 50", ttl)
	}
}

func TestPrepareCachedResponsePreservesEDNSMetadata(t *testing.T) {
	query := new(dns.Msg)
	query.ID = 7
	query.UDPSize = 1232
	query.Security = true
	dnsutil.SetQuestion(query, dnsutil.Fqdn("example.com"), dns.TypeA)
	reply := new(dns.Msg)
	dnsutil.SetReply(reply, query)
	reply.UDPSize = 1232
	reply.Security = true
	reply.Answer = []dns.RR{&dns.A{
		Hdr: dns.Header{Name: "example.com.", Class: dns.ClassINET, TTL: 60},
		A:   rdata.A{Addr: netip.MustParseAddr("192.0.2.1")},
	}}
	if err := reply.Pack(); err != nil {
		t.Fatal(err)
	}

	data, err := prepareCachedResponse(reply.Data, 10*time.Second, 99)
	if err != nil {
		t.Fatal(err)
	}
	got := new(dns.Msg)
	got.Data = data
	if err := got.Unpack(); err != nil {
		t.Fatal(err)
	}
	if got.UDPSize != 1232 || !got.Security {
		t.Fatalf("cached EDNS metadata changed: udp_size=%d security=%t", got.UDPSize, got.Security)
	}
}

func TestResponseCacheKeySeparatesDNSSECAndEDNSVariants(t *testing.T) {
	plain := new(dns.Msg)
	dnsutil.SetQuestion(plain, dnsutil.Fqdn("example.com"), dns.TypeA)

	dnssec := plain.Copy()
	dnssec.UDPSize = 1232
	dnssec.Security = true

	if responseCacheKey(plain) == responseCacheKey(dnssec) {
		t.Fatal("cache key mixed plain and DNSSEC/EDNS query variants")
	}
}

func TestDeliverLogRetriesUntilAcknowledged(t *testing.T) {
	attempts := 0
	attempt := func(payload logPayload) bool {
		attempts++
		if payload.MessageID == "" {
			t.Fatal("delivery attempt missing stable message id")
		}
		return attempts == 2
	}

	deliverLogWithRetry(logPayload{Domain: "example.com"}, attempt, time.Millisecond)
	if attempts != 2 {
		t.Fatalf("delivery attempts = %d, want 2", attempts)
	}
}

func TestDeliverLogDropsPermanentRejection(t *testing.T) {
	attempts := 0
	attempt := func(payload logPayload) logDeliveryResult {
		attempts++
		if payload.MessageID == "" {
			t.Fatal("delivery attempt missing stable message id")
		}
		return logDeliveryResult{retryable: false}
	}

	deliverLogWithResultRetry(
		logPayload{DeviceID: testDeviceUUID, Domain: "example.com"},
		attempt,
		time.Millisecond,
	)
	if attempts != 1 {
		t.Fatalf("delivery attempts = %d, want 1", attempts)
	}
}

// ── deduplication cache ───────────────────────────────────────────────────────

func resetDedup() {
	dedupMu.Lock()
	dedup = make(map[string]time.Time)
	dedupMu.Unlock()
}

func TestSeen_FirstCallFalse(t *testing.T) {
	resetDedup()
	if seen("dev1", "instagram.com") {
		t.Error("first call: expected false")
	}
}

func TestSeen_SecondCallTrue(t *testing.T) {
	resetDedup()
	seen("dev1", "instagram.com")
	if !seen("dev1", "instagram.com") {
		t.Error("second call: expected true (duplicate)")
	}
}

func TestSeen_DifferentDevice(t *testing.T) {
	resetDedup()
	seen("dev1", "instagram.com")
	if seen("dev2", "instagram.com") {
		t.Error("different device: expected false")
	}
}

func TestSeen_DifferentDomain(t *testing.T) {
	resetDedup()
	seen("dev1", "instagram.com")
	if seen("dev1", "tiktok.com") {
		t.Error("different domain: expected false")
	}
}

// ── block rules ───────────────────────────────────────────────────────────────

func setBlocks(global []string, perDevice map[string][]string) {
	gb := make(map[string]struct{})
	for _, d := range global {
		gb[d] = struct{}{}
	}
	db := make(map[string]map[string]struct{})
	for dev, domains := range perDevice {
		db[dev] = make(map[string]struct{})
		for _, d := range domains {
			db[dev][d] = struct{}{}
		}
	}
	blockMu.Lock()
	globalBlocks = gb
	deviceBlocks = db
	blockMu.Unlock()
}

func TestIsBlocked_GlobalRule(t *testing.T) {
	setBlocks([]string{"tiktok.com"}, nil)
	if !isBlocked("any-device", "tiktok.com") {
		t.Error("global rule should block any device")
	}
}

func TestIsBlocked_PerDeviceRule(t *testing.T) {
	setBlocks(nil, map[string][]string{"dev-abc": {"instagram.com"}})
	if !isBlocked("dev-abc", "instagram.com") {
		t.Error("per-device rule should block matching device")
	}
	if isBlocked("dev-xyz", "instagram.com") {
		t.Error("per-device rule should not block other devices")
	}
}

func TestIsBlocked_NotBlocked(t *testing.T) {
	setBlocks([]string{"tiktok.com"}, nil)
	if isBlocked("any-device", "google.com") {
		t.Error("unlisted domain should not be blocked")
	}
}

func TestIsBlocked_CaseInsensitive(t *testing.T) {
	setBlocks([]string{"tiktok.com"}, nil)
	for _, d := range []string{"TikTok.com", "TIKTOK.COM", "Tiktok.COM"} {
		if !isBlocked("any-device", d) {
			t.Errorf("mixed-case %q should be blocked (DNS is case-insensitive)", d)
		}
	}
}

type failingBlockRows struct {
	rows      [][2]string
	index     int
	scanError error
	rowsError error
}

func (r *failingBlockRows) Next() bool {
	return r.index < len(r.rows)
}

func (r *failingBlockRows) Scan(dest ...any) error {
	if r.scanError != nil {
		return r.scanError
	}
	row := r.rows[r.index]
	r.index++
	*dest[0].(*string) = row[0]
	*dest[1].(*string) = row[1]
	return nil
}

func (r *failingBlockRows) Err() error {
	return r.rowsError
}

func TestReplaceBlockMapsPreservesPreviousRulesOnScanFailure(t *testing.T) {
	setBlocks(nil, map[string][]string{"device-1": {"existing.example"}})
	rows := &failingBlockRows{
		rows:      [][2]string{{"replacement.example", "device-1"}},
		scanError: errors.New("scan failed"),
	}

	if replaceBlockMaps(rows) {
		t.Fatal("refresh should fail on row scan error")
	}
	if !isBlocked("device-1", "existing.example") {
		t.Fatal("failed refresh replaced the previous block map")
	}
}

func TestReplaceBlockMapsPreservesPreviousRulesOnIterationFailure(t *testing.T) {
	setBlocks(nil, map[string][]string{"device-1": {"existing.example"}})
	rows := &failingBlockRows{rowsError: errors.New("iteration failed")}

	if replaceBlockMaps(rows) {
		t.Fatal("refresh should fail on row iteration error")
	}
	if !isBlocked("device-1", "existing.example") {
		t.Fatal("failed refresh replaced the previous block map")
	}
}

func TestRootDomain_Lowercases(t *testing.T) {
	cases := []struct {
		input, want string
	}{
		{"CDN-0.INSTAGRAM.COM.", "instagram.com"},
		{"Api.Twitter.COM.", "twitter.com"},
		{"Sub.Sub.TikTok.Com.", "tiktok.com"},
	}
	for _, c := range cases {
		if got := rootDomain(c.input); got != c.want {
			t.Errorf("rootDomain(%q) = %q, want %q", c.input, got, c.want)
		}
	}
}

// ── DoH handler ───────────────────────────────────────────────────────────────

// dohRequest builds a POST /dns-query request with the given DNS message and device ID.
func dohRequest(t *testing.T, msg *dns.Msg, deviceID string) *http.Request {
	t.Helper()
	if err := msg.Pack(); err != nil {
		t.Fatalf("pack query: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/dns-query", bytes.NewReader(msg.Data))
	req.Header.Set("Content-Type", "application/dns-message")
	if deviceID != "" {
		req.Header.Set("X-Device-ID", deviceID)
	}
	return req
}

// mockBackend starts an httptest server that accepts any request with 200 OK.
func mockBackend(t *testing.T) (url string, close func()) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	return srv.URL, srv.Close
}

// mockUpstream starts an httptest server that returns a valid A record (1.2.3.4) for any query.
func mockUpstream(t *testing.T) (url string, close func()) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		query := new(dns.Msg)
		query.Data = body
		if err := query.Unpack(); err != nil {
			http.Error(w, "bad dns", http.StatusBadRequest)
			return
		}
		reply := new(dns.Msg)
		dnsutil.SetReply(reply, query)
		reply.Answer = []dns.RR{&dns.A{
			Hdr: dns.Header{Name: query.Question[0].Header().Name, Class: dns.ClassINET, TTL: 60},
			A:   rdata.A{Addr: netip.MustParseAddr("1.2.3.4")},
		}}
		if err := reply.Pack(); err != nil {
			http.Error(w, "pack error", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/dns-message")
		_, _ = w.Write(reply.Data)
	}))
	return srv.URL, srv.Close
}

func TestHandleDoH_MissingDeviceID(t *testing.T) {
	msg := new(dns.Msg)
	dnsutil.SetQuestion(msg, dnsutil.Fqdn("google.com"), dns.TypeA)

	w := httptest.NewRecorder()
	handleDoH(w, dohRequest(t, msg, ""))

	if w.Code != http.StatusBadRequest {
		t.Errorf("got %d, want 400", w.Code)
	}
}

func TestHandleDoH_InvalidBody(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/dns-query", bytes.NewReader([]byte("not dns")))
	req.Header.Set("Content-Type", "application/dns-message")
	req.Header.Set("X-Device-ID", testToken(testDeviceUUID))

	w := httptest.NewRecorder()
	handleDoH(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("got %d, want 400", w.Code)
	}
}

func TestHandleDoH_RejectsMultiQuestionRequestsBeforePolicy(t *testing.T) {
	cases := []struct {
		name   string
		first  string
		second string
	}{
		{name: "allowed then blocked", first: "allowed.example", second: "blocked.example"},
		{name: "blocked then allowed", first: "blocked.example", second: "allowed.example"},
		{name: "multiple allowed", first: "one.example", second: "two.example"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			msg := new(dns.Msg)
			dnsutil.SetQuestion(msg, dnsutil.Fqdn(tc.first), dns.TypeA)
			msg.Question = append(msg.Question, &dns.A{Hdr: dns.Header{Name: dnsutil.Fqdn(tc.second), Class: dns.ClassINET}})

			w := httptest.NewRecorder()
			handleDoH(w, dohRequest(t, msg, testToken(testDeviceUUID)))
			if w.Code != http.StatusBadRequest {
				t.Fatalf("multi-question request = %d, want 400", w.Code)
			}
		})
	}
	t.Run("zero questions", func(t *testing.T) {
		w := httptest.NewRecorder()
		handleDoH(w, dohRequest(t, new(dns.Msg), testToken(testDeviceUUID)))
		if w.Code != http.StatusBadRequest {
			t.Fatalf("zero-question request = %d, want 400", w.Code)
		}
	})
}

func TestHandleDoH_Canary(t *testing.T) {
	msg := new(dns.Msg)
	dnsutil.SetQuestion(msg, dnsutil.Fqdn("use-application-dns.net"), dns.TypeA)

	w := httptest.NewRecorder()
	handleDoH(w, dohRequest(t, msg, testToken(testDeviceUUID)))

	if w.Code != http.StatusOK {
		t.Fatalf("got %d, want 200", w.Code)
	}
	reply := new(dns.Msg)
	reply.Data = w.Body.Bytes()
	if err := reply.Unpack(); err != nil {
		t.Fatalf("unpack: %v", err)
	}
	if reply.Rcode != dns.RcodeNameError {
		t.Errorf("got rcode %d, want NXDOMAIN", reply.Rcode)
	}
}

func TestHandleDoH_BlockedDomain(t *testing.T) {
	// The live handler evaluates the current policy snapshot, including suffix
	// matching. Populate it instead of the obsolete exact-match test map.
	indexPath, manifestPath := writeCategoryFixture(t, map[string][]string{"malware": {"unused.example"}})
	index, err := openCategoryIndexWithManifest(indexPath, manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	oldIndex := categoryDB
	categoryDB = index
	policyMu.Lock()
	oldPolicy := activePolicy
	activePolicy = &policySnapshot{devices: map[string]devicePolicy{
		testDeviceUUID: {rules: map[string]domainRule{"blocked.com": {action: "block"}}},
	}}
	policyMu.Unlock()
	t.Cleanup(func() {
		policyMu.Lock()
		activePolicy = oldPolicy
		policyMu.Unlock()
		categoryDB = oldIndex
		_ = index.close()
	})
	resetDedup()

	beURL, beClose := mockBackend(t)
	defer beClose()
	oldBackend := backendURL
	backendURL = beURL
	defer func() { backendURL = oldBackend }()

	msg := new(dns.Msg)
	dnsutil.SetQuestion(msg, dnsutil.Fqdn("sub.blocked.com"), dns.TypeA)

	w := httptest.NewRecorder()
	handleDoH(w, dohRequest(t, msg, testToken(testDeviceUUID)))

	if w.Code != http.StatusOK {
		t.Fatalf("got %d, want 200", w.Code)
	}
	reply := new(dns.Msg)
	reply.Data = w.Body.Bytes()
	if err := reply.Unpack(); err != nil {
		t.Fatalf("unpack: %v", err)
	}
	if reply.Rcode != dns.RcodeNameError {
		t.Errorf("got rcode %d, want NXDOMAIN", reply.Rcode)
	}
	// Let the async logQuery goroutine complete before defers close the server.
	time.Sleep(50 * time.Millisecond)
}

func TestHandleDoH_PrivateRelayBootstrapDomains(t *testing.T) {
	setBlocks(nil, nil)
	resetDedup()

	var logged int32
	var invalidTelemetry int32
	oldSend := logSender.Load().(func(logPayload))
	logSender.Store(func(payload logPayload) {
		if payload.Domain == "mask.icloud.com" || payload.Domain == "mask-h2.icloud.com" {
			atomic.AddInt32(&logged, 1)
			if payload.Blocked || payload.BlockReason != "" || len(payload.BlockCategories) != 0 || payload.QueriedAt.IsZero() {
				atomic.AddInt32(&invalidTelemetry, 1)
			}
		}
	})
	defer func() { logSender.Store(oldSend) }()

	oldCategoryDB := categoryDB
	categoryDB = nil
	defer func() { categoryDB = oldCategoryDB }()

	// A blocked bootstrap name must not depend on a reachable upstream resolver.
	oldUpstream := upstream
	upstream = "http://127.0.0.1:1/dns-query"
	defer func() { upstream = oldUpstream }()

	for _, domain := range []string{
		"mask.icloud.com",
		"mask-h2.icloud.com",
		"MaSk.IcLoUd.CoM",
		"MASK-H2.ICLOUD.COM",
	} {
		msg := new(dns.Msg)
		dnsutil.SetQuestion(msg, dnsutil.Fqdn(domain), dns.TypeA)

		w := httptest.NewRecorder()
		handleDoH(w, dohRequest(t, msg, testToken(testDeviceUUID)))
		if w.Code != http.StatusOK {
			t.Fatalf("%q: got HTTP %d, want 200", domain, w.Code)
		}

		reply := new(dns.Msg)
		reply.Data = w.Body.Bytes()
		if err := reply.Unpack(); err != nil {
			t.Fatalf("%q: unpack: %v", domain, err)
		}
		if reply.Rcode != dns.RcodeNameError {
			t.Errorf("%q: got rcode %d, want NXDOMAIN", domain, reply.Rcode)
		}
	}

	// The system NXDOMAIN reaches telemetry once per normalized name without
	// becoming a teacher-policy block in Core's analytics.
	time.Sleep(50 * time.Millisecond)
	if got := atomic.LoadInt32(&logged); got != 2 {
		t.Errorf("private relay bootstrap logs = %d, want 2", got)
	}
	if got := atomic.LoadInt32(&invalidTelemetry); got != 0 {
		t.Errorf("invalid private relay telemetry payloads = %d, want 0", got)
	}
}

func TestHandleDoH_PrivateRelaySubdomainForwards(t *testing.T) {
	setBlocks(nil, nil)
	resetDedup()

	oldCategoryDB := categoryDB
	categoryDB = nil
	defer func() { categoryDB = oldCategoryDB }()

	upURL, upClose := mockUpstream(t)
	defer upClose()
	oldUpstream := upstream
	upstream = upURL
	defer func() { upstream = oldUpstream }()

	msg := new(dns.Msg)
	dnsutil.SetQuestion(msg, dnsutil.Fqdn("foo.mask.icloud.com"), dns.TypeA)

	w := httptest.NewRecorder()
	handleDoH(w, dohRequest(t, msg, testToken(testDeviceUUID)))
	if w.Code != http.StatusOK {
		t.Fatalf("got %d, want 200", w.Code)
	}
	reply := new(dns.Msg)
	reply.Data = w.Body.Bytes()
	if err := reply.Unpack(); err != nil {
		t.Fatalf("unpack: %v", err)
	}
	if reply.Rcode != dns.RcodeSuccess || len(reply.Answer) == 0 {
		t.Fatalf("subdomain reply = %#v, want upstream success", reply)
	}
}

func TestHandleDoH_ForwardQuery(t *testing.T) {
	setBlocks(nil, nil)
	resetDedup()

	beURL, beClose := mockBackend(t)
	defer beClose()
	oldBackend := backendURL
	backendURL = beURL
	defer func() { backendURL = oldBackend }()

	upURL, upClose := mockUpstream(t)
	defer upClose()
	oldUpstream := upstream
	upstream = upURL
	defer func() { upstream = oldUpstream }()

	msg := new(dns.Msg)
	dnsutil.SetQuestion(msg, dnsutil.Fqdn("google.com"), dns.TypeA)

	w := httptest.NewRecorder()
	handleDoH(w, dohRequest(t, msg, testToken(testDeviceUUID)))

	if w.Code != http.StatusOK {
		t.Fatalf("got %d, want 200", w.Code)
	}
	reply := new(dns.Msg)
	reply.Data = w.Body.Bytes()
	if err := reply.Unpack(); err != nil {
		t.Fatalf("unpack: %v", err)
	}
	if reply.Rcode != dns.RcodeSuccess {
		t.Errorf("got rcode %d, want NOERROR", reply.Rcode)
	}
	if len(reply.Answer) == 0 {
		t.Error("expected at least one answer record")
	}
	// Let the async logQuery goroutine complete before defers close the servers.
	time.Sleep(50 * time.Millisecond)
}

func TestHandleDoH_Deduplication(t *testing.T) {
	setBlocks(nil, nil)
	resetDedup()

	var logCount int32
	oldSend := logSender.Load().(func(logPayload))
	logSender.Store(func(payload logPayload) {
		atomic.AddInt32(&logCount, 1)
	})
	defer func() { logSender.Store(oldSend) }()

	upURL, upClose := mockUpstream(t)
	defer upClose()
	oldUpstream := upstream
	upstream = upURL
	defer func() { upstream = oldUpstream }()

	msg := new(dns.Msg)
	dnsutil.SetQuestion(msg, dnsutil.Fqdn("instagram.com"), dns.TypeA)

	// Send the same query twice
	for i := 0; i < 2; i++ {
		w := httptest.NewRecorder()
		handleDoH(w, dohRequest(t, msg, testToken(testDeviceUUID)))
		if w.Code != http.StatusOK {
			t.Fatalf("query %d: got %d, want 200", i+1, w.Code)
		}
	}

	// Give async goroutines a moment to fire
	time.Sleep(50 * time.Millisecond)

	if count := atomic.LoadInt32(&logCount); count != 1 {
		t.Errorf("expected 1 log write, got %d (dedup failed)", count)
	}
}
