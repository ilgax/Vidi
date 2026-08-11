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

func ptrTime(value time.Time) *time.Time {
	return &value
}
