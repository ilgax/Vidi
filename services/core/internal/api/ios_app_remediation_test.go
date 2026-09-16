package api

import (
	"context"
	"encoding/base64"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"howett.net/plist"
)

func TestIOSAppRemediationAppleCommands(t *testing.T) {
	for _, kind := range []string{"confirm", "removal_confirm", "takeover", "status", "remove", "verify"} {
		t.Run(kind, func(t *testing.T) {
			raw, err := remediationCommand(kind, "com.example.app", "17.4")
			require.NoError(t, err)
			require.Contains(t, string(raw), remediationMarker)
			var envelope map[string]any
			require.NoError(t, plistUnmarshal(raw, &envelope))
			command := envelope["Command"].(map[string]any)
			switch kind {
			case "takeover":
				require.Equal(t, map[string]any{"RequestType": "InstallApplication", "Identifier": "com.example.app", "ChangeManagementState": "Managed", "Attributes": map[string]any{"Removable": false}}, command)
			case "remove":
				require.Equal(t, map[string]any{"RequestType": "RemoveApplication", "Identifier": "com.example.app"}, command)
			case "status":
				require.Equal(t, map[string]any{"RequestType": "ManagedApplicationList", "Identifiers": []any{"com.example.app"}}, command)
			default:
				require.Equal(t, "InstalledApplicationList", command["RequestType"])
				require.Equal(t, []any{"com.example.app"}, command["Identifiers"])
				require.Contains(t, command["Items"], "AppStoreVendable")
				require.Contains(t, command["Items"], "Installing")
			}
			require.NotContains(t, command, "InstallAsManaged")
			require.NotContains(t, command, "iTunesStoreID")
			require.NotContains(t, command, "ManifestURL")
		})
	}
	for _, bundle := range []string{"com.apple.Maps", "com.apple.Preferences", "invalid"} {
		_, err := remediationCommand("takeover", bundle, "17.4")
		require.Error(t, err)
	}
	_, err := remediationCommand("takeover", "com.example.app", "13.7")
	require.Error(t, err)
}

func TestIOSAppRemediationEligibility(t *testing.T) {
	yes, no := true, false
	good := reportedApp{Identifier: "com.example.app", InstallingKnown: true, AppStoreVendable: &yes}
	require.Empty(t, remediationEligibility(good.Identifier, good))
	for _, tc := range []struct {
		name   string
		change func(*reportedApp)
		reason string
	}{
		{"false provenance", func(a *reportedApp) { a.AppStoreVendable = &no }, "not_app_store_vendable"},
		{"unknown provenance", func(a *reportedApp) { a.AppStoreVendable = nil }, "not_app_store_vendable"},
		{"installing", func(a *reportedApp) { a.Installing = true }, "installing"},
		{"missing installing", func(a *reportedApp) { a.InstallingKnown = false }, "unknown_installation_state"},
		{"marketplace", func(a *reportedApp) { a.DistributorIdentifier = "com.store.market" }, "unsupported_distribution"},
		{"enterprise", func(a *reportedApp) { a.AdHocCodeSigned = true }, "unsupported_distribution"},
		{"beta", func(a *reportedApp) { a.BetaApp = true }, "unsupported_distribution"},
		{"absent", func(a *reportedApp) { a.Identifier = "" }, "app_disappeared"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := good
			tc.change(&a)
			require.Equal(t, tc.reason, remediationEligibility(good.Identifier, a))
		})
	}
	require.Equal(t, "system_app", remediationEligibility("com.apple.Maps", good))
}

func TestIOSAppRemediationEvidenceAndRollout(t *testing.T) {
	now := time.Now().UTC()
	for _, tc := range []struct {
		age   time.Duration
		valid bool
	}{{0, true}, {time.Minute, true}, {2 * time.Minute, false}, {3 * time.Minute, false}, {-time.Second, false}} {
		at := now.Add(-tc.age)
		require.Equal(t, tc.valid, remediationFresh(&at, now))
	}
	require.False(t, remediationFresh(nil, now))
	for _, tc := range []struct {
		global, override string
		enabled          bool
	}{{"disabled", "inherit", false}, {"disabled", "enabled", true}, {"enabled", "disabled", false}, {"enabled", "inherit", true}, {"unknown", "inherit", false}, {"enabled", "unknown", false}} {
		require.Equal(t, tc.enabled, remediationEnabled(tc.global, tc.override))
	}
}

func TestIOSAppRemediationParserPreservesMissingFields(t *testing.T) {
	for _, known := range []bool{false, true} {
		app := map[string]any{"Identifier": "com.example.app", "AppStoreVendable": true}
		if known {
			app["Installing"] = false
		}
		raw, err := plist.Marshal(map[string]any{"CommandUUID": "test", "Status": "Acknowledged", "InstalledApplicationList": []any{app}}, plist.XMLFormat)
		require.NoError(t, err)
		report, err := parseCommandReport(base64.StdEncoding.EncodeToString(raw))
		require.NoError(t, err)
		require.Equal(t, known, report.InstalledApps[0].InstallingKnown)
		require.NotNil(t, report.InstalledApps[0].AppStoreVendable)
	}
}

func TestIOSAppRemediationAPIAuthentication(t *testing.T) {
	for _, actor := range []teacherCtx{
		{Role: "teacher", ActorRole: "teacher"},
		{Role: "dev", ActorRole: "teacher"},
		{Role: "dev", ActorRole: "dev", ID: uuid.New(), ActorID: uuid.New()},
	} {
		r := httptest.NewRequest("PUT", "/api/teacher/ios-app-remediation", strings.NewReader(`{"value":"enabled"}`)).WithContext(context.WithValue(context.Background(), ctxTeacherKey{}, actor))
		rr := httptest.NewRecorder()
		HandleIOSAppRemediationSetting(rr, r)
		require.Equal(t, 403, rr.Code)
	}
	old := nanomdmWebhookKey
	nanomdmWebhookKey = "secret-test-key"
	t.Cleanup(func() { nanomdmWebhookKey = old })
	r := httptest.NewRequest("POST", "/api/mdm/app-remediation/delivery", strings.NewReader(`{}`))
	rr := httptest.NewRecorder()
	HandleIOSAppRemediationDelivery(rr, r)
	require.Equal(t, 401, rr.Code)
	r = httptest.NewRequest("POST", "/api/mdm/app-remediation/delivery", strings.NewReader(`{}`))
	r.SetBasicAuth("nanomdm", "wrong-key")
	rr = httptest.NewRecorder()
	HandleIOSAppRemediationDelivery(rr, r)
	require.Equal(t, 401, rr.Code)
}
