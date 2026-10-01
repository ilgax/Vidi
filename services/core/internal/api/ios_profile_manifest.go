package api

import (
	"crypto/sha256"
	"crypto/x509"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/smallstep/pkcs7"
)

// This is an allowlist projection, never a mobileconfig or arbitrary Apple data.
// Apple's profile.list.yaml introduces inner PayloadUUID on iOS 17.
type profilePayloadMetadata struct {
	Type       string `json:"type" plist:"PayloadType"`
	Identifier string `json:"identifier,omitempty" plist:"PayloadIdentifier"`
	UUID       string `json:"uuid,omitempty" plist:"PayloadUUID"`
	Version    *int64 `json:"version,omitempty" plist:"PayloadVersion,omitempty"`
}
type profileManifest struct {
	Identifier   string                   `json:"identifier"`
	UUID         string                   `json:"uuid"`
	Version      *int64                   `json:"version,omitempty"`
	Payloads     []profilePayloadMetadata `json:"payloads,omitempty"`
	ContentKnown bool                     `json:"content_known"`
	Signer       string                   `json:"signer_sha256,omitempty"`
}

func manifestFromProfile(p reportedProfile) profileManifest {
	m := profileManifest{Identifier: p.Identifier, UUID: p.UUID, Version: p.Version, Payloads: p.Content, ContentKnown: p.Content != nil && !p.Encrypted}
	if len(p.SignerCertificates) > 0 {
		if cert, err := x509.ParseCertificate(p.SignerCertificates[0]); err == nil {
			m.Signer = fmt.Sprintf("%x", sha256.Sum256(cert.Raw))
		}
	}
	return m
}

// Read the exact generator output and actual CMS signer, not the current server certificate.
func generatedBootstrapManifest(xml, body []byte, signed bool) (profileManifest, error) {
	var p reportedProfile
	if err := plistUnmarshal(xml, &p); err != nil {
		return profileManifest{}, err
	}
	m := manifestFromProfile(p)
	if signed {
		cms, err := pkcs7.Parse(body)
		if err != nil {
			return m, err
		}
		signer := cms.GetOnlySigner()
		if signer == nil {
			return m, fmt.Errorf("bootstrap signer unavailable")
		}
		m.Signer = fmt.Sprintf("%x", sha256.Sum256(signer.Raw))
	}
	return m, nil
}
func historicalBootstrapManifest(id uuid.UUID) (profileManifest, error) {
	// Reuse the generator, with no identity material or DNS credential, only for
	// the payload types it emits.
	xml := generateProfileXMLWithDNS(id, "", nil, "en", IOSDNSConfig{})
	m, err := generatedBootstrapManifest([]byte(xml), nil, false)
	return presenceOnlyManifest(m), err
}

// Profiles installed before download-time capture were produced by earlier
// generators whose identifiers, UUIDs and versions are not provable, so an
// expectation without a captured identifier pins payload presence only. A
// removed payload still drifts; regenerated UUIDs never do.
func presenceOnlyManifest(m profileManifest) profileManifest {
	payloads := make([]profilePayloadMetadata, len(m.Payloads))
	for i, p := range m.Payloads {
		payloads[i] = profilePayloadMetadata{Type: p.Type}
	}
	return profileManifest{Payloads: payloads, ContentKnown: m.ContentKnown, Signer: m.Signer}
}

func compareBootstrap(expected profileManifest, profiles []reportedProfile) (string, map[string]string) {
	if expected.Identifier == "" {
		// Includes historical expectations already persisted with generator UUIDs.
		expected = presenceOnlyManifest(expected)
	}
	dims := map[string]string{"profile": "unverified", "mdm": "unverified", "dns": "unverified", "identity": "unverified", "signer": "unverified"}
	var found *profileManifest
	for _, p := range profiles {
		m := manifestFromProfile(p)
		candidate := (expected.UUID != "" && strings.EqualFold(m.UUID, expected.UUID)) || (expected.Identifier != "" && m.Identifier == expected.Identifier)
		for _, payload := range m.Payloads {
			if payload.Type == "com.apple.mdm" {
				candidate = true
			}
		}
		if candidate {
			if found != nil {
				return profileStateUnknown, dims
			}
			found = &m
		}
	}
	if found == nil {
		return "drifted", dims
	} // complete authoritative list proves absence
	observed := *found
	drift := false
	ambiguous := false
	check := func(want, got string) string {
		if want == "" || got == "" {
			return "unverified"
		}
		if want != got {
			drift = true
			return "changed"
		}
		return "matches"
	}
	dims["profile"] = check(strings.ToLower(expected.UUID), strings.ToLower(observed.UUID))
	if expected.Identifier != "" && check(expected.Identifier, observed.Identifier) == "changed" {
		dims["profile"] = "changed"
	}
	if expected.Version != nil && observed.Version != nil && *expected.Version != *observed.Version {
		drift = true
		dims["profile"] = "changed"
	}
	dims["signer"] = check(expected.Signer, observed.Signer)
	for _, want := range expected.Payloads {
		name := ""
		switch want.Type {
		case "com.apple.mdm":
			name = "mdm"
		case "com.apple.security.pkcs12":
			name = "identity"
		case "com.apple.dnsSettings.managed":
			name = "dns"
		}
		if name == "" || !observed.ContentKnown {
			continue
		}
		var matches []profilePayloadMetadata
		for _, got := range observed.Payloads {
			if got.Type == want.Type {
				matches = append(matches, got)
			}
		}
		if len(matches) == 0 {
			// An incomplete inner dictionary cannot prove absence of a payload type.
			complete := true
			for _, p := range observed.Payloads {
				if p.Type == "" {
					complete = false
				}
			}
			if complete {
				drift = true
				dims[name] = "changed"
			}
			continue
		}
		if len(matches) != 1 {
			ambiguous = true
			continue
		}
		got := matches[0]
		dims[name] = "matches"
		for _, v := range []string{check(want.Identifier, got.Identifier), check(strings.ToLower(want.UUID), strings.ToLower(got.UUID))} {
			if v == "changed" {
				dims[name] = "changed"
			} else if v == "unverified" && dims[name] != "changed" {
				dims[name] = "unverified"
			}
		}
		if want.Version != nil && got.Version != nil && *want.Version != *got.Version {
			drift = true
			dims[name] = "changed"
		}
	}
	if drift {
		return "drifted", dims
	}
	if !observed.ContentKnown || ambiguous {
		return profileStateUnknown, dims
	}
	// Missing per-OS UUIDs/signer remain explicitly unverified; matching available
	// type/identifier metadata can still establish manifest presence.
	for _, name := range []string{"mdm", "dns", "identity"} {
		present := false
		for _, p := range observed.Payloads {
			if (name == "mdm" && p.Type == "com.apple.mdm") || (name == "dns" && p.Type == "com.apple.dnsSettings.managed") || (name == "identity" && p.Type == "com.apple.security.pkcs12") {
				present = true
				if p.Identifier == "" {
					return profileStateUnknown, dims
				}
			}
		}
		if !present {
			return profileStateUnknown, dims
		}
	}
	return profileStateCurrent, dims
}
