package api

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"core/internal/relayconfig"
)

func healthyTeacherDevice() *deviceResponse {
	return &deviceResponse{Platform: "android", EnrollmentStatus: "enrolled", ManagementStatus: managementStatusOnline, DNSStatus: dnsStatusActive, ProtectionHealth: &ProtectionHealth{DeviceAdmin: "active", VPN: "active", DNSProtection: dnsProtectionMonitored, Notifications: "allowed", NotificationAccess: "allowed", FullScreenIntent: "allowed", UsageAccess: "allowed", OverlayPermission: "allowed", PrivateDNS: "off"}}
}
func TestTeacherProtectionClassificationsAndActions(t *testing.T) {
	for _, tc := range []struct {
		name, want                  string
		change                      func(*deviceResponse)
		backend, relaunch, retryDNS bool
	}{
		{name: "healthy", want: "healthy"},
		{name: "device", want: "device", change: func(d *deviceResponse) {
			d.ProtectionHealth.VPN = "inactive"
			d.ProtectionHealth.VPNRecovery = &VPNRecoveryHealth{CapabilityVersion: 2, MonitoringExpected: true}
		}, relaunch: true},
		{name: "unsupported recovery", want: "device", change: func(d *deviceResponse) { d.ProtectionHealth.VPN = "inactive" }},
		{name: "backend", want: "vidi", backend: true},
		{name: "DNS infrastructure uncertainty", want: "vidi", retryDNS: true, change: func(d *deviceResponse) {
			d.ProtectionHealth.DNSProtection = dnsProtectionDegraded
			d.ProtectionHealth.DNSProtectionDegradedReason = "http_5xx"
		}},
		{name: "offline takes precedence", want: "offline", backend: true, change: func(d *deviceResponse) {
			d.ManagementStatus = managementStatusOffline
			d.ProtectionHealth.VPN = "inactive"
			d.ProtectionHealth.VPNRecovery = &VPNRecoveryHealth{CapabilityVersion: 2, MonitoringExpected: true}
		}},
		{name: "permission", want: "device", change: func(d *deviceResponse) { d.ProtectionHealth.NotificationAccess = "denied" }},
		{name: "missing evidence", want: "offline", change: func(d *deviceResponse) { d.ProtectionHealth = nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := healthyTeacherDevice()
			if tc.change != nil {
				tc.change(d)
			}
			p := projectTeacherProtection(d, nil, tc.backend, false)
			require.Equal(t, tc.want, p.Classification)
			require.Equal(t, tc.relaunch, p.CanRelaunch)
			require.Equal(t, tc.retryDNS, p.CanRetryDNS)
			require.True(t, p.CanRetry)
			body, err := json.Marshal(p)
			require.NoError(t, err)
			require.NotContains(t, string(body), "http_5xx")
			require.NotContains(t, string(body), "Student issue")
		})
	}
}
func TestTeacherIOSProtectionAttribution(t *testing.T) {
	d := &deviceResponse{Platform: "ios", EnrollmentStatus: "enrolled", ManagementStatus: managementStatusOnline, DNSStatus: dnsStatusActive, IOS: &iosDeviceStatus{Profiles: []profileSummary{{Ownership: "bootstrap", State: "current"}}}}
	relay := &relayStatus{Desired: relayconfig.Desired{Mode: relayconfig.Strict}, Health: "healthy", Authentication: "dedicated_pkcs12", ProfileState: "current"}
	require.Equal(t, "healthy", projectTeacherProtection(d, relay, false, true).Classification)
	relay.Health = "issuer_unavailable"
	p := projectTeacherProtection(d, relay, false, true)
	require.Equal(t, "vidi", p.Classification)
	require.False(t, p.CanRepairProfile)
	relay.Health = "healthy"
	relay.ProfileState = "missing"
	p = projectTeacherProtection(d, relay, false, true)
	require.Equal(t, "device", p.Classification)
	require.True(t, p.CanRepairProfile)
	require.False(t, projectTeacherProtection(d, relay, false, false).CanRepairProfile)
	relay.Desired.Mode = relayconfig.FleetDisabled
	p = projectTeacherProtection(d, relay, false, true)
	require.Equal(t, "healthy", p.Classification)
	require.False(t, p.CanRepairProfile)
	relay.Desired.Mode = relayconfig.Unsupported
	require.Len(t, projectTeacherProtection(d, relay, false, true).Checks, 3)
}
func TestTeacherScrubberPreservesSourceReasonsButHidesTechnicalDetails(t *testing.T) {
	d := healthyTeacherDevice()
	d.ProtectionHealth.DNSProtectionDegradedReason = "connect_timeout"
	d.ProtectionHealth.VPNRecovery = &VPNRecoveryHealth{CapabilityVersion: 2, History: []VPNRecoveryEvent{{Reason: "internal_failure"}}}
	body, err := json.Marshal(d)
	require.NoError(t, err)
	var value any
	require.NoError(t, json.Unmarshal(body, &value))
	safe, err := json.Marshal(scrubDeviceInternals(value))
	require.NoError(t, err)
	require.NotContains(t, string(safe), "connect_timeout")
	require.NotContains(t, string(safe), "internal_failure")
	require.Equal(t, "connect_timeout", d.ProtectionHealth.DNSProtectionDegradedReason)
	require.Len(t, d.ProtectionHealth.VPNRecovery.History, 1)
}
func TestActivityScopeAddsConstraintsWithoutReplacingTenant(t *testing.T) {
	d, s, g := uuid.New(), uuid.New(), uuid.New()
	r := httptest.NewRequest("GET", "/?device_id="+d.String()+"&student_id="+s.String()+"&group_id="+g.String(), nil)
	scope, err := parseActivityScope(r)
	require.NoError(t, err)
	query, args := appendActivityScope(withActivityScope(context.Background(), scope), "SELECT d.id FROM devices d JOIN users u ON u.id=d.student_id WHERE u.created_by=$1", []any{uuid.New()}, "u.id", "d.id")
	require.Contains(t, query, "u.created_by=$1")
	require.Contains(t, query, "d.id = $3")
	require.Contains(t, query, "g.teacher_id=owner_student.created_by")
	require.Len(t, args, 4)
	_, err = parseActivityScope(httptest.NewRequest("GET", "/?device_id=invalid", nil))
	require.Error(t, err)
}
