package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"core/internal/db"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"
)

func dnsPayloadFromProfile(t *testing.T, body []byte) (map[string]any, map[string]any) {
	t.Helper()
	var profile struct {
		PayloadScope   string
		PayloadContent []map[string]any
	}
	require.NoError(t, plistUnmarshal(body, &profile))
	require.Equal(t, "System", profile.PayloadScope)
	require.Len(t, profile.PayloadContent, 3)
	byType := map[string]map[string]any{}
	for _, payload := range profile.PayloadContent {
		byType[payload["PayloadType"].(string)] = payload
	}
	require.Contains(t, byType, "com.apple.mdm")
	require.Contains(t, byType, "com.apple.security.pkcs12")
	require.Contains(t, byType, "com.apple.dnsSettings.managed")
	identity := byType["com.apple.security.pkcs12"]
	require.Equal(t, identity["PayloadUUID"], byType["com.apple.mdm"]["IdentityCertificateUUID"])
	return byType["com.apple.dnsSettings.managed"], identity
}

func TestIOSDNSPayloadOptions(t *testing.T) {
	resetMdmProfileEnv()
	for _, include := range []bool{true, false} {
		t.Run(map[bool]string{true: "included", false: "omitted"}[include], func(t *testing.T) {
			config := legacyIOSDNSConfig()
			if include {
				config.SupplementalMatchDomains = []string{"*.example.com"}
				failover := false
				config.AllowFailover = &failover
			} else {
				config.IncludeServerURL = false
				config.ServerURL = nil
				config.ServerAddresses = nil
				config.IncludeIdentity = false
				config.OnDemandAction = nil
			}
			body := generateProfileXMLWithDNS(uuid.New(), "Test", []byte("identity"), "en", config)
			payload, identity := dnsPayloadFromProfile(t, []byte(body))
			settings := payload["DNSSettings"].(map[string]any)
			require.Equal(t, "HTTPS", settings["DNSProtocol"])
			for _, key := range []string{"ServerURL", "ServerAddresses", "PayloadCertificateUUID", "SupplementalMatchDomains", "AllowFailover"} {
				_, present := settings[key]
				require.Equal(t, include, present, key)
			}
			_, rules := payload["OnDemandRules"]
			require.Equal(t, include, rules)
			if include {
				require.Equal(t, []any{"23.94.105.198"}, settings["ServerAddresses"])
				require.Equal(t, identity["PayloadUUID"], settings["PayloadCertificateUUID"])
				require.Equal(t, false, settings["AllowFailover"])
				require.Equal(t, []any{"*.example.com"}, settings["SupplementalMatchDomains"])
			}
		})
	}
}

func TestIOSDNSConfigRejectsInvalidSnapshots(t *testing.T) {
	resetMdmProfileEnv()
	raw, err := json.Marshal(legacyIOSDNSConfig())
	require.NoError(t, err)
	for _, mutation := range []map[string]any{
		{"server_addresses": []string{"bad"}}, {"server_addresses": []string{}},
		{"server_addresses": []string{"fe80::1%en0"}}, {"payload_scope": "User"},
		{"dns_protocol": "TLS"}, {"on_demand_action": "Disconnect"},
		{"supplemental_match_domains": []string{"bad..example"}},
		{"supplemental_match_domains": []string{"example.com/<xml>"}},
		{"allow_failover": "false"}, {"private_key": "secret"},
		{"PayloadCertificateUUID": uuid.NewString()}, {"server_url": "http://example.com"},
		{"server_url": "https://user:secret@example.com"},
	} {
		var value map[string]any
		require.NoError(t, json.Unmarshal(raw, &value))
		for k, v := range mutation {
			value[k] = v
		}
		encoded, err := json.Marshal(value)
		require.NoError(t, err)
		_, err = decodeIOSDNSConfig(encoded)
		require.Error(t, err, "%v", mutation)
	}
}

func TestIOSDNSProfileUsesFrozenSnapshotOnRetry(t *testing.T) {
	resetMdmProfileEnv()
	t.Setenv("MDM_PROFILE_SIGNING_REQUIRED", "false")
	id := uuid.New()
	frozen := legacyIOSDNSConfig()
	frozen.ServerAddresses = nil
	frozen.OnDemandAction = nil
	raw, err := json.Marshal(frozen)
	require.NoError(t, err)
	installProfileHandlerDB(t, id, []byte("identity"))
	originalQuery := db.Pool.(*MockDB).QueryRowFunc
	db.Pool.(*MockDB).QueryRowFunc = func(ctx context.Context, sql string, args ...any) pgx.Row {
		row := originalQuery(ctx, sql, args...)
		if strings.Contains(sql, "FROM enrollment_tokens WHERE token") {
			return &MockRow{ScanFunc: func(dest ...any) error {
				err := row.Scan(dest...)
				platform := "ios"
				*dest[6].(**string) = &platform
				*dest[7].(*[]byte) = raw
				return err
			}}
		}
		require.NotContains(t, sql, "system_settings", "download must never resolve runtime defaults")
		return row
	}
	var first map[string]any
	oldURL := mdmServerURL
	t.Cleanup(func() { mdmServerURL = oldURL })
	for attempt := 0; attempt < 2; attempt++ {
		mdmServerURL = "https://changed-infrastructure.example"
		response := httptest.NewRecorder()
		HandleMdmProfile(response, httptest.NewRequest("GET", "/profile/token", nil))
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		payload, _ := dnsPayloadFromProfile(t, response.Body.Bytes())
		require.Equal(t, *frozen.ServerURL, payload["DNSSettings"].(map[string]any)["ServerURL"])
		require.NotContains(t, payload["DNSSettings"], "ServerAddresses")
		if first == nil {
			first = payload
		} else {
			require.Equal(t, first, payload)
		}
	}
}

func TestIOSDNSAndroidTokenCannotDownloadProfile(t *testing.T) {
	oldPool := db.Pool
	t.Cleanup(func() { db.Pool = oldPool })
	db.Pool = &MockDB{QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
		require.Contains(t, sql, "FROM enrollment_tokens WHERE token")
		return &MockRow{ScanFunc: func(dest ...any) error {
			platform := "android"
			*dest[6].(**string) = &platform
			*dest[3].(*time.Time) = time.Now().Add(time.Hour)
			return nil
		}}
	}}
	response := httptest.NewRecorder()
	HandleMdmProfile(response, httptest.NewRequest("GET", "/profile/token", nil))
	require.Equal(t, http.StatusForbidden, response.Code)
}

func TestIOSDNSRejectsIOSAtAndroidEndpoint(t *testing.T) {
	response := httptest.NewRecorder()
	HandleEnroll(response, httptest.NewRequest("POST", "/api/mdm/enroll", strings.NewReader(`{"token":"token","udid":"device","platform":"ios"}`)))
	require.Equal(t, http.StatusBadRequest, response.Code)
}

// legacyIOSDNSConfig exists only for historical profile fixtures. Production
// enrollment always renders an immutable Admin-issued snapshot.
func legacyIOSDNSConfig() IOSDNSConfig {
	endpoint := strings.TrimRight(mdmServerURL, "/") + "/dns-query"
	action := "Connect"
	return IOSDNSConfig{PayloadScope: "System", DNSProtocol: "HTTPS", IncludeServerURL: true,
		ServerURL: &endpoint, ServerAddresses: []string{"23.94.105.198"}, IncludeIdentity: true, OnDemandAction: &action}
}
