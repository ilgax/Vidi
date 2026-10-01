package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"core/internal/relayconfig"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func bootstrapFixture(t *testing.T) (profileManifest, reportedProfile) {
	t.Helper()
	xml := generateProfileXMLWithDNS(uuid.New(), "Test", []byte("SECRET-P12"), "en", legacyIOSDNSConfig())
	m, err := generatedBootstrapManifest([]byte(xml), nil, false)
	require.NoError(t, err)
	var p reportedProfile
	require.NoError(t, plistUnmarshal([]byte(xml), &p))
	return m, p
}
func TestProfileIntegrityBootstrapManifest(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		mutate     func(*reportedProfile)
	}{
		{"matching", "current", func(*reportedProfile) {}},
		{"wrong identifier", "drifted", func(p *reportedProfile) { p.Identifier = "different" }},
		{"wrong UUID", "drifted", func(p *reportedProfile) { p.UUID = uuid.NewString() }},
		{"ambiguous inner identity", "unknown", func(p *reportedProfile) { p.Content = append(p.Content, p.Content[0]) }},
		{"unavailable content", "unknown", func(p *reportedProfile) { p.Content = nil }},
		{"encrypted content", "unknown", func(p *reportedProfile) { p.Encrypted = true }},
		{"older OS no inner UUID", "current", func(p *reportedProfile) {
			for i := range p.Content {
				p.Content[i].UUID = ""
			}
		}},
		{"inner incomplete", "unknown", func(p *reportedProfile) { p.Content[0].Identifier = "" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, p := bootstrapFixture(t)
			tc.mutate(&p)
			state, _ := compareBootstrap(m, []reportedProfile{p})
			require.Equal(t, tc.want, state)
		})
	}
	for _, kind := range []string{"com.apple.mdm", "com.apple.security.pkcs12", "com.apple.dnsSettings.managed"} {
		t.Run("missing "+kind, func(t *testing.T) {
			m, p := bootstrapFixture(t)
			var content []profilePayloadMetadata
			for _, v := range p.Content {
				if v.Type != kind {
					content = append(content, v)
				}
			}
			p.Content = content
			state, _ := compareBootstrap(m, []reportedProfile{p})
			require.Equal(t, "drifted", state)
		})
	}
	m, p := bootstrapFixture(t)
	m.Signer = "historical-fingerprint"
	state, dims := compareBootstrap(m, []reportedProfile{p})
	require.Equal(t, "current", state)
	require.Equal(t, "unverified", dims["signer"])
	raw, err := json.Marshal(m)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "SECRET-P12")
	require.NotContains(t, string(raw), "ServerURL")
	require.NotContains(t, string(raw), "Password")
}
func TestProfileIntegrityHistoricalExpectation(t *testing.T) {
	id := uuid.New()
	m, err := historicalBootstrapManifest(id)
	require.NoError(t, err)
	n, err := historicalBootstrapManifest(id)
	require.NoError(t, err)
	require.Equal(t, m, n)
	require.Empty(t, m.Signer)
	require.Empty(t, m.Identifier)
	require.Empty(t, m.UUID)
	require.Nil(t, m.Version)
	require.Len(t, m.Payloads, 3)
	for _, p := range m.Payloads {
		require.NotEmpty(t, p.Type)
		require.Empty(t, p.UUID)
		require.Empty(t, p.Identifier)
		require.Nil(t, p.Version)
	}
}

// Devices enrolled before download-time capture carry profiles from earlier
// generators. Their UUIDs and versions differ from today's output and must not
// read as drift, while a removed payload still does.
func TestProfileIntegrityHistoricalExpectationPinsPresenceOnly(t *testing.T) {
	_, p := bootstrapFixture(t)
	older := int64(2)
	p.UUID = uuid.NewString()
	p.Version = &older
	for i := range p.Content {
		p.Content[i].UUID = uuid.NewString()
		p.Content[i].Version = &older
	}
	m, err := historicalBootstrapManifest(uuid.New())
	require.NoError(t, err)
	state, dims := compareBootstrap(m, []reportedProfile{p})
	require.Equal(t, "current", state)
	for _, name := range []string{"profile", "mdm", "dns", "identity", "signer"} {
		require.NotEqual(t, "changed", dims[name], name)
	}

	// Expectations persisted before this change still carry generator UUIDs.
	legacy, err := generatedBootstrapManifest([]byte(generateProfileXMLWithDNS(uuid.New(), "", nil, "en", IOSDNSConfig{})), nil, false)
	require.NoError(t, err)
	legacy.Identifier = ""
	for i := range legacy.Payloads {
		legacy.Payloads[i].Identifier = ""
	}
	state, _ = compareBootstrap(legacy, []reportedProfile{p})
	require.Equal(t, "current", state)

	var content []profilePayloadMetadata
	for _, v := range p.Content {
		if v.Type != "com.apple.dnsSettings.managed" {
			content = append(content, v)
		}
	}
	p.Content = content
	state, dims = compareBootstrap(m, []reportedProfile{p})
	require.Equal(t, "drifted", state)
	require.Equal(t, "changed", dims["dns"])
}
func TestProfileIntegrityRelayEvidence(t *testing.T) {
	now := time.Now()
	desired, err := relayconfig.Resolve(relayconfig.Device{ID: uuid.New(), OSVersion: "26.0", HasDeviceInformation: true, Override: relayconfig.Enabled}, relayconfig.Config{})
	require.NoError(t, err)
	s := relayStatus{Desired: desired}
	require.Equal(t, "unknown", relayIntegrityState(s, now))
	s.Observation.ReportedAt = now.Add(-time.Hour)
	require.Equal(t, "unknown", relayIntegrityState(s, now))
	s.Observation.ReportedAt = now
	require.Equal(t, "missing", relayIntegrityState(s, now))
	s.Observation.Installed = true
	s.Observation.PayloadUUID = "old"
	require.Equal(t, "outdated", relayIntegrityState(s, now))
	s.Observation.PayloadUUID = desired.PayloadUUID()
	require.Equal(t, "current", relayIntegrityState(s, now))
	s.Desired.Mode = relayconfig.DisabledMode
	s.Observation.Installed = false
	require.Equal(t, "intentionally_absent", relayIntegrityState(s, now))
}
func TestProfileIntegrityIncidentPolicy(t *testing.T) {
	c := incidentCatalog[managedProfileIncident]
	require.False(t, c.Push)
	for _, tc := range []struct {
		elapsed   time.Duration
		severity  string
		attention bool
	}{{0, "info", false}, {10 * time.Minute, "warning", false}, {time.Hour, "warning", true}} {
		severity, attention := incidentDecision(c, tc.elapsed, false, false, 1)
		require.Equal(t, tc.severity, severity)
		require.Equal(t, tc.attention, attention)
	}
	c = incidentCatalog[bootstrapProfileIncident]
	require.True(t, c.Push)
	severity, attention := incidentDecision(c, 0, false, true, 1)
	require.Equal(t, "warning", severity)
	require.True(t, attention)
}

func TestProfileIntegritySignerPinsOnlyKnownIdentity(t *testing.T) {
	certPath, _ := installTestProfileSigner(t, generateTestProfileSigner(t))
	pemBytes, err := os.ReadFile(certPath)
	require.NoError(t, err)
	certificates, err := parseProfileSignerCertificates(pemBytes)
	require.NoError(t, err)
	m, p := bootstrapFixture(t)
	p.SignerCertificates = [][]byte{certificates[0].Raw}
	observed := manifestFromProfile(p)
	require.NotEmpty(t, observed.Signer)
	state, dims := compareBootstrap(m, []reportedProfile{p})
	require.Equal(t, "current", state)
	require.Equal(t, "unverified", dims["signer"])
	m.Signer = observed.Signer
	state, dims = compareBootstrap(m, []reportedProfile{p})
	require.Equal(t, "current", state)
	require.Equal(t, "matches", dims["signer"])
	m.Signer = "different"
	state, dims = compareBootstrap(m, []reportedProfile{p})
	require.Equal(t, "drifted", state)
	require.Equal(t, "changed", dims["signer"])
	p.SignerCertificates = [][]byte{[]byte("malformed")}
	state, dims = compareBootstrap(m, []reportedProfile{p})
	require.Equal(t, "current", state)
	require.Equal(t, "unverified", dims["signer"])
}
func TestProfileIntegrityDeveloperAuthorization(t *testing.T) {
	for _, actor := range []teacherCtx{{Role: "teacher", ActorRole: "teacher"}, {Role: "dev", ActorRole: "teacher"}, {Role: "dev", ActorRole: "dev", ID: uuid.New(), ActorID: uuid.New()}} {
		r := httptest.NewRequest("PUT", "/setting", strings.NewReader(`{"value":"enabled"}`)).WithContext(context.WithValue(context.Background(), ctxTeacherKey{}, actor))
		w := httptest.NewRecorder()
		HandleIOSProfileRepairSetting(w, r)
		require.Equal(t, http.StatusForbidden, w.Code)
	}
}
