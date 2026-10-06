package main

import (
	"context"
	"log/slog"
	"os"
	"regexp"
	"strings"
)

// A developer can restrict an Android device whose Vidi app is too old to
// update itself. Until the device reports the target build, DNS answers only
// what it needs to update and keep talking to Vidi; everything else is
// NXDOMAIN. Core clears the restriction on the first check-in at the target.
const updateRequiredBlockReason = "update_required"

const updateRestrictedDevicesQuery = `
	SELECT d.id::text
	FROM devices d
	WHERE d.removed_at IS NULL
	  AND d.platform = 'android'
	  AND d.update_restricted_version_code IS NOT NULL
	  AND COALESCE((d.protection_health->'vpn_recovery'->>'version_code')::bigint, 0) < d.update_restricted_version_code`

// Google Play (store, downloads, Play Integrity), Google account sign-in,
// Firebase push and Android connectivity checks.
var updateRestrictionAllowedSuffixes = []string{
	"play.google.com",
	"android.clients.google.com",
	"accounts.google.com",
	"mtalk.google.com",
	"googleapis.com",
	"gstatic.com",
	"gvt1.com",
	"gvt2.com",
	"gvt3.com",
	"ggpht.com",
	"play-lh.googleusercontent.com",
	"connectivitycheck.android.com",
}

var googleClientsHost = regexp.MustCompile(`^clients[0-9]*\.google\.com$`)

// vidiDomains are Vidi's own hostnames from the deployment environment, so a
// restricted app can still check in, receive commands and see the lift.
func vidiDomains() []string {
	var domains []string
	for _, key := range []string{"VIDI_DOMAIN", "PANEL_DOMAIN", "MDM_DOMAIN", "RELAY_DOMAIN"} {
		if domain, ok := normalizeDNSName(strings.TrimSpace(os.Getenv(key))); ok {
			domains = append(domains, domain)
		}
	}
	return domains
}

func updateRestrictionAllows(domain string) bool {
	if googleClientsHost.MatchString(domain) {
		return true
	}
	for _, suffix := range append(updateRestrictionAllowedSuffixes, vidiDomains()...) {
		if domain == suffix || strings.HasSuffix(domain, "."+suffix) {
			return true
		}
	}
	return false
}

func loadUpdateRestrictions(ctx context.Context, query policyQuery) (map[string]bool, bool) {
	rows, err := query(ctx, updateRestrictedDevicesQuery)
	if err != nil {
		slog.Error("policy: update restriction query failed", "err", err)
		return nil, false
	}
	defer rows.Close()
	restricted := make(map[string]bool)
	for rows.Next() {
		var deviceID string
		if err := rows.Scan(&deviceID); err != nil {
			slog.Error("policy: update restriction scan failed", "err", err)
			return nil, false
		}
		restricted[deviceID] = true
	}
	if err := rows.Err(); err != nil {
		slog.Error("policy: update restriction read failed", "err", err)
		return nil, false
	}
	return restricted, true
}
