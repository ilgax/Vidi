package api

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestDNSCredentialDeterminismAndDomainSeparation(t *testing.T) {
	t.Setenv("DNS_CREDENTIAL_KEY", strings.Repeat("ab", 32))
	nonce := make([]byte, 32)
	_, err := rand.Read(nonce)
	require.NoError(t, err)
	id := uuid.New()
	first, err := enrollmentDNSSecret(id, nonce)
	require.NoError(t, err)
	again, err := enrollmentDNSSecret(id, nonce)
	require.NoError(t, err)
	require.Equal(t, first, again)
	raw, err := base64.RawURLEncoding.DecodeString(first)
	require.NoError(t, err)
	require.Len(t, raw, 32)
	require.False(t, bytes.Equal(raw, nonce), "DB nonce must not be a bearer secret")
	other, err := enrollmentDNSSecret(uuid.New(), nonce)
	require.NoError(t, err)
	require.NotEqual(t, first, other)
	nonce[0] ^= 1
	other, err = enrollmentDNSSecret(id, nonce)
	require.NoError(t, err)
	require.NotEqual(t, first, other)
	t.Setenv("DNS_CREDENTIAL_KEY", "")
	_, err = enrollmentDNSSecret(id, nonce)
	require.Error(t, err)
}

func TestDNSV2CombinedProfile(t *testing.T) {
	resetMdmProfileEnv()
	id := uuid.New()
	url := "https://dns.example.test/dns-query/" + id.String() + "/" + strings.Repeat("A", 43)
	probe := "http://captive.apple.com/hotspot-detect.html"
	action := "Connect"
	config := IOSDNSConfig{AuthMode: "url_credential_v2", PayloadScope: "System", DNSProtocol: "HTTPS", IncludeServerURL: true, ServerURL: &url, OnDemandAction: &action, URLStringProbe: &probe}
	body := generateProfileXMLWithDNS(id, "Student", []byte("identity"), "en", config)
	payload, _ := dnsPayloadFromProfile(t, []byte(body))
	settings := payload["DNSSettings"].(map[string]any)
	require.Equal(t, url, settings["ServerURL"])
	for _, key := range []string{"PayloadCertificateUUID", "ServerAddresses", "SupplementalMatchDomains", "AllowFailover", "OnDemandEnabled"} {
		require.NotContains(t, body, "<key>"+key+"</key>")
	}
	require.NotContains(t, body, "23.94.105.198")
	require.NotContains(t, body, "Cellular")
	require.Equal(t, []any{map[string]any{"Action": "Connect", "URLStringProbe": probe}}, payload["OnDemandRules"])
}

func TestDNSEvidenceRedaction(t *testing.T) {
	raw := map[string]any{"dns_credential_hash": "private", "server_url": "https://dns.test/dns-query/id/secret", "device_id": "public"}
	got := safeIncidentEvidence(raw).(map[string]any)
	require.NotContains(t, got, "dns_credential_hash")
	require.Equal(t, "[redacted DNS URL]", got["server_url"])
	require.Equal(t, "public", got["device_id"])
}
