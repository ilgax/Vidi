package api

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestVPNRequestStateAndFreshConfirmation(t *testing.T) {
	now := time.Now()
	s := VPNRecoveryRequest{ID: uuid.New(), Status: "requested", RequestedAt: now, ExpiresAt: now.Add(vpnRequestTTL)}
	if deviceRequestStatus(s, now.Add(10*time.Second)) != "waiting_for_device" {
		t.Fatal("offline must wait")
	}
	if deviceRequestStatus(s, s.ExpiresAt) != "expired" {
		t.Fatal("expiry must be strict")
	}
	for _, status := range []string{"received", "recovering", "succeeded", "already_running", "consent_required", "background_start_restricted", "monitoring_not_expected", "failed"} {
		got, err := vpnReportStatus(s, VPNRecoveryReport{s.ID, status, true}, now)
		if err != nil || got != status {
			t.Fatalf("%s: %s %v", status, got, err)
		}
	}
	for _, status := range []string{"succeeded", "already_running", "push_sent", "restart"} {
		if _, err := vpnReportStatus(s, VPNRecoveryReport{s.ID, status, false}, now); err == nil {
			t.Fatalf("accepted %s without confirmation", status)
		}
	}
	got, err := vpnReportStatus(s, VPNRecoveryReport{s.ID, "succeeded", true}, s.ExpiresAt)
	if err != nil || got != "expired" {
		t.Fatal("expired request resurrected")
	}
	s.Status, s.CompletedAt = "already_running", &now
	got, err = vpnReportStatus(s, VPNRecoveryReport{s.ID, "failed", false}, now)
	if err != nil || got != "already_running" {
		t.Fatal("replay overwrote final result")
	}
}

func TestVPNReportRejectsUnsignedDeviceIdentity(t *testing.T) {
	r := httptest.NewRequest("POST", "/api/mdm/checkin/vpn-recovery", strings.NewReader(`{}`))
	r.Header.Set("X-Device-ID", uuid.NewString())
	w := httptest.NewRecorder()
	HandleVPNRecoveryReport(w, r)
	if w.Code != 401 {
		t.Fatalf("unsigned identity accepted: %d", w.Code)
	}
}

func TestVPNHealthObservationValidationAndBounds(t *testing.T) {
	yes, no, verified := true, false, int64(1000)
	base := VPNRecoveryHealth{CapabilityVersion: 2, Consent: "granted", ServicePresent: true, TunnelActive: true, ObservationAvailable: true,
		AlwaysOnState: "enabled", AlwaysOnLastVerified: &yes, LockdownLastVerified: &no, VerifiedAtMS: &verified, ObservedAtMS: 1001}
	for _, state := range []string{"enabled", "disabled", "not_currently_verified", "unsupported"} {
		h := base
		h.AlwaysOnState = state
		if state == "disabled" {
			h.AlwaysOnLastVerified = &no
		}
		if err := h.normalize(); err != nil || h.AlwaysOnState != state {
			t.Fatalf("%s: %+v %v", state, h, err)
		}
	}
	for _, mutate := range []func(*VPNRecoveryHealth){
		func(h *VPNRecoveryHealth) { h.ServicePresent = false },
		func(h *VPNRecoveryHealth) { h.ObservationAvailable = false },
		func(h *VPNRecoveryHealth) { h.TunnelActive = false },
		func(h *VPNRecoveryHealth) { h.ObservedAtMS = 400_000 },
		func(h *VPNRecoveryHealth) { h.VerifiedAtMS = nil },
	} {
		h := base
		h.AlwaysOnState = "disabled"
		h.AlwaysOnLastVerified = &no
		mutate(&h)
		if err := h.normalize(); err != nil || h.AlwaysOnState != "not_currently_verified" {
			t.Fatalf("false disabled: %+v %v", h, err)
		}
		if h.AlwaysOnLastVerified == nil || *h.AlwaysOnLastVerified {
			t.Fatal("last observation lost")
		}
	}
	h := base
	h.History = make([]VPNRecoveryEvent, 33)
	if h.normalize() == nil {
		t.Fatal("unbounded history accepted")
	}
	h = base
	h.History = []VPNRecoveryEvent{{Reason: "https://sensitive.example", Result: "failed", Consent: "granted"}}
	if h.normalize() == nil {
		t.Fatal("arbitrary diagnostic content accepted")
	}
	var legacy ProtectionHealth
	if err := json.Unmarshal([]byte(`{"vpn":"active","device_admin":"active","notifications":"allowed","full_screen_intent":"allowed","private_dns":"off"}`), &legacy); err != nil {
		t.Fatal(err)
	}
	if err := legacy.normalize(); err != nil || legacy.Overall != "healthy" {
		t.Fatalf("legacy rejected: %v", err)
	}
}

func TestVPNTransientLossDoesNotPageButConsentAndSustainedLossDo(t *testing.T) {
	outage := int64(1000)
	h := ProtectionHealth{VPN: "inactive", DeviceAdmin: "active", Notifications: "allowed", FullScreenIntent: "allowed", PrivateDNS: "off",
		VPNRecovery: &VPNRecoveryHealth{MonitoringExpected: true, Consent: "granted", OutageSinceMS: &outage, ObservedAtMS: 4000}}
	if protectionNeedsAttention(h) {
		t.Fatal("3-second reconnect created noise")
	}
	h.VPNRecovery.ObservedAtMS = 61_000
	if !protectionNeedsAttention(h) {
		t.Fatal("sustained loss ignored")
	}
	h.VPNRecovery.ObservedAtMS = 4000
	h.VPNRecovery.Consent = "required"
	if !protectionNeedsAttention(h) {
		t.Fatal("consent action ignored")
	}
	h.VPNRecovery.MonitoringExpected = false
	if protectionNeedsAttention(h) {
		t.Fatal("authorized stop ignored")
	}
}

func TestVPNIncidentPolicyUsesConservativeEvidence(t *testing.T) {
	device, student := uuid.New(), uuid.New()
	now := time.Now()
	if len(vpnIncidentObservations(device, student, nil, now)) != 0 {
		t.Fatal("old client fabricated VPN evidence")
	}
	h := &VPNRecoveryHealth{MonitoringExpected: true, Consent: "unknown", AlwaysOnState: "not_currently_verified"}
	observations := vpnIncidentObservations(device, student, h, now)
	if len(observations) != 1 || !observations[0].Healthy {
		t.Fatal("unknown consent/Always-on created a problem")
	}
	h.RepeatedInterruptions, h.Consent, h.AlwaysOnState = true, "required", "disabled"
	for _, o := range vpnIncidentObservations(device, student, h, now) {
		c := incidentCatalog[o.Type]
		severity, attention := incidentDecision(c, 0, o.Impacted, o.Confirmed, 1)
		if o.Healthy || o.Confirmed || c.Tamper || c.Push || severity != "warning" || !attention {
			t.Fatalf("unsafe or non-actionable VPN incident: %+v %+v", o, c)
		}
	}
	h.MonitoringExpected = false
	if vpnMonitoringExpected(ProtectionHealth{VPNRecovery: h}) {
		t.Fatal("authorized stop treated as protection loss")
	}
	for _, observation := range vpnIncidentObservations(device, student, h, now) {
		if !observation.Healthy || observation.ResolutionReason != "monitoring_ended" {
			t.Fatal("authorized stop must retire existing incidents")
		}
	}
	if !vpnMonitoringExpected(ProtectionHealth{}) {
		t.Fatal("legacy monitoring expectation changed")
	}
}
