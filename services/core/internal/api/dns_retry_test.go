package api

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestDNSRetryRequestStateDerivation(t *testing.T) {
	now := time.Now()
	s := DNSRetryRequest{ID: uuid.New(), Status: "requested", RequestedAt: now, ExpiresAt: now.Add(dnsRetryTTL)}
	if got := dnsRetryRequestStatus(s, now.Add(9*time.Second)); got != "requested" {
		t.Fatalf("early state: %s", got)
	}
	if got := dnsRetryRequestStatus(s, now.Add(10*time.Second)); got != "waiting_for_device" {
		t.Fatalf("offline device must wait, got %s", got)
	}
	if got := dnsRetryRequestStatus(s, s.ExpiresAt); got != "expired" {
		t.Fatalf("expiry must be strict, got %s", got)
	}
	completed := now
	s.Status, s.CompletedAt = "recovered", &completed
	if got := dnsRetryRequestStatus(s, now); got != "recovered" {
		t.Fatalf("completed result changed: %s", got)
	}
}

func TestDNSRetryReportValidation(t *testing.T) {
	now := time.Now()
	s := DNSRetryRequest{ID: uuid.New(), Status: "requested", RequestedAt: now, ExpiresAt: now.Add(dnsRetryTTL)}
	for _, status := range []string{"received", "checking", "recovered", "still_degraded", "check_failed"} {
		got, err := dnsRetryReportStatus(s, DNSRetryReport{RequestID: s.ID, Status: status}, now)
		if err != nil || got != status {
			t.Fatalf("%s: %s %v", status, got, err)
		}
	}
	for _, status := range []string{"succeeded", "failed", "", "requested"} {
		if _, err := dnsRetryReportStatus(s, DNSRetryReport{RequestID: s.ID, Status: status}, now); err == nil {
			t.Fatalf("accepted invalid DNS retry result %q", status)
		}
	}
	if _, err := dnsRetryReportStatus(s, DNSRetryReport{RequestID: uuid.New(), Status: "recovered"}, now); err == nil {
		t.Fatal("accepted a request mismatch")
	}
	if got, err := dnsRetryReportStatus(s, DNSRetryReport{RequestID: s.ID, Status: "recovered"}, s.ExpiresAt); err != nil || got != "expired" {
		t.Fatal("expired request resurrected")
	}
	receivedAt := now
	s.ReceivedAt = &receivedAt
	if got, err := dnsRetryReportStatus(s, DNSRetryReport{RequestID: s.ID, Status: "received"}, now); err != nil || got != "requested" {
		t.Fatalf("duplicate receipt overwrote state: %s %v", got, err)
	}
	completed := now
	s.Status, s.CompletedAt = "still_degraded", &completed
	if got, err := dnsRetryReportStatus(s, DNSRetryReport{RequestID: s.ID, Status: "recovered"}, now); err != nil || got != "still_degraded" {
		t.Fatal("replay overwrote the final result")
	}
}

func TestDNSRetryReportRejectsUnsignedDeviceIdentity(t *testing.T) {
	r := httptest.NewRequest("POST", "/api/mdm/checkin/dns-retry", strings.NewReader(`{}`))
	r.Header.Set("X-Device-ID", uuid.NewString())
	w := httptest.NewRecorder()
	HandleDNSRetryReport(w, r)
	if w.Code != 401 {
		t.Fatalf("unsigned identity accepted: %d", w.Code)
	}
}
