package api

import (
	"testing"
	"time"
)

func TestDNSWarmupActive_UsesManagementReadyAtForIOS(t *testing.T) {
	now := time.Date(2026, 8, 11, 12, 0, 0, 0, time.UTC)
	readyAt := now.Add(-5 * time.Minute)
	legacyEnrolledAt := now.Add(-2 * time.Hour)

	cases := []struct {
		name string
		info dnsGraceInfo
		want bool
	}{
		{
			name: "new iOS device waits for first TokenUpdate",
			info: dnsGraceInfo{platform: "ios", enrolledAt: legacyEnrolledAt},
			want: true,
		},
		{
			name: "iOS uses management readiness instead of enrollment",
			info: dnsGraceInfo{platform: "ios", managementReadyAt: &readyAt, enrolledAt: legacyEnrolledAt},
			want: true,
		},
		{
			name: "iOS grace expires from management readiness",
			info: dnsGraceInfo{platform: "ios", managementReadyAt: ptrTime(now.Add(-16 * time.Minute)), enrolledAt: now},
			want: false,
		},
		{
			name: "Android remains enrollment based",
			info: dnsGraceInfo{platform: "android", enrolledAt: now.Add(-5 * time.Minute)},
			want: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := dnsWarmupActive(tc.info, now, 15); got != tc.want {
				t.Fatalf("dnsWarmupActive() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestDNSStateForActivityRequiresFreshDNS(t *testing.T) {
	now := time.Date(2026, 8, 11, 12, 0, 0, 0, time.UTC)
	readyAt := now.Add(-time.Hour)
	insideWarmup := now.Add(-5 * time.Minute)

	cases := []struct {
		name     string
		activity dnsActivityInfo
		readyAt  *time.Time
		want     string
	}{
		{name: "recent activity is healthy", activity: dnsActivityInfo{lastActivity: ptrTime(now.Add(-5 * time.Minute)), fresh: true}, readyAt: &readyAt, want: "healthy"},
		{name: "stale activity is missing", activity: dnsActivityInfo{lastActivity: ptrTime(now.Add(-30 * time.Minute))}, readyAt: &readyAt, want: "missing"},
		{name: "no activity during warmup waits", activity: dnsActivityInfo{}, readyAt: &insideWarmup, want: "waiting"},
		{name: "no activity after warmup is missing", activity: dnsActivityInfo{}, readyAt: &readyAt, want: "missing"},
		{name: "stale history during warmup still waits", activity: dnsActivityInfo{lastActivity: ptrTime(now.Add(-30 * time.Minute))}, readyAt: &insideWarmup, want: "waiting"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := dnsStateForActivity(tc.activity, dnsGraceInfo{
				platform:          "ios",
				managementReadyAt: tc.readyAt,
				enrolledAt:        now.Add(-time.Hour),
			}, now, 20)
			if got != tc.want {
				t.Fatalf("dnsStateForActivity() = %q, want %q", got, tc.want)
			}
		})
	}
}

func ptrTime(value time.Time) *time.Time {
	return &value
}
