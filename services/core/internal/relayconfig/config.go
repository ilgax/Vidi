// Package relayconfig defines the trusted iOS Relay profile contract.
// It has no database, HTTP, or enrollment side effects.
package relayconfig

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/netip"
	"sort"
	"strconv"
	"strings"

	"github.com/google/uuid"
)

const (
	Identifier              = "com.vidi.ios.relay"
	PayloadType             = "com.apple.relay.managed"
	Endpoint                = "https://relay.vidi.ilgax.dev/.well-known/masque/udp/{target_host}/{target_port}/"
	MaxAdditionalExclusions = 32
	MaxExclusionBytes       = 4096
)

// MandatoryExclusions are trusted Vidi and Apple roots that must always remain
// directly reachable outside the Relay. umitylmz.com still contains the
// personalized panel, MDM, and DNS services; vidi.ilgax.dev contains canonical
// Vidi infrastructure, Operations, and the Relay itself, so management and
// recovery paths never recursively depend on a healthy Relay. These can never
// be edited or removed through additional exclusions.
var MandatoryExclusions = []string{
	"umitylmz.com",
	"vidi.ilgax.dev",
	"push.apple.com",
	"captive.apple.com",
}

// IsMandatoryExclusion reports whether domain is a trusted mandatory root.
func IsMandatoryExclusion(domain string) bool {
	for _, mandatory := range MandatoryExclusions {
		if domain == mandatory {
			return true
		}
	}
	return false
}

type Override string

const (
	Inherit  Override = "inherit"
	Enabled  Override = "enabled"
	Disabled Override = "disabled"
)

type Mode string

const (
	Unknown       Mode = "awaiting_device_information"
	Unsupported   Mode = "unsupported"
	DisabledMode  Mode = "disabled_by_override"
	FleetDisabled Mode = "disabled_by_fleet"
	Weaker        Mode = "weaker"
	Strict        Mode = "strict"
)

// Config exposes only Vidi-owned settings. It cannot carry a plist, arbitrary
// headers, endpoints, certificates, match domains, or editable default exclusions.
// A future runtime writer must authorize developers before accepting this type.
type Config struct {
	AdditionalExcludedDomains []string `json:"additional_excluded_domains"`
	FleetEnabled              *bool    `json:"fleet_enabled"`
	RelayEndpoint             string   `json:"endpoint"`
	CertificateDays           int      `json:"certificate_days,omitempty"`
	RenewBeforeDays           int      `json:"renew_before_days,omitempty"`
}

func (c Config) Lifetime() (int, int, error) {
	days, renew := c.CertificateDays, c.RenewBeforeDays
	if days == 0 {
		days = 30
	}
	if renew == 0 {
		renew = 7
	}
	if days < 7 || days > 90 || renew < 1 || renew > 14 || renew >= days {
		return 0, 0, errors.New("invalid relay certificate lifetime")
	}
	return days, renew, nil
}
func (c Config) Exclusions() ([]string, error) {
	if _, _, err := c.Lifetime(); err != nil {
		return nil, err
	}
	if len(c.AdditionalExcludedDomains) > MaxAdditionalExclusions {
		return nil, errors.New("too many relay exclusions")
	}
	seen := make(map[string]bool, len(MandatoryExclusions)+len(c.AdditionalExcludedDomains))
	for _, domain := range MandatoryExclusions {
		seen[domain] = true
	}
	size := 0
	for _, raw := range c.AdditionalExcludedDomains {
		size += len(raw)
		if size > MaxExclusionBytes {
			return nil, errors.New("relay exclusions exceed size limit")
		}
		domain, err := NormalizeDomain(raw)
		if err != nil {
			return nil, err
		}
		// Never permit the documented broad Apple bypasses, including parents.
		if domain == "apple.com" || domain == "icloud.com" {
			return nil, errors.New("broad Apple relay exclusions are prohibited")
		}
		seen[domain] = true
	}
	out := make([]string, 0, len(seen))
	for domain := range seen {
		out = append(out, domain)
	}
	sort.Strings(out)
	return out, nil
}

// NormalizeDomain accepts ASCII DNS names (IDNs must use their A-label form).
// It rejects URL syntax, IP literals, wildcards, ports and single-label names.
func NormalizeDomain(raw string) (string, error) {
	domain := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(raw)), ".")
	if len(domain) == 0 || len(domain) > 253 || !strings.Contains(domain, ".") {
		return "", errors.New("invalid relay exclusion domain")
	}
	if _, err := netip.ParseAddr(domain); err == nil {
		return "", errors.New("relay exclusion must be a domain")
	}
	labels := strings.Split(domain, ".")
	for _, label := range labels {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return "", errors.New("invalid relay exclusion domain")
		}
		for _, ch := range label {
			if ch >= 'a' && ch <= 'z' || ch >= '0' && ch <= '9' || ch == '-' {
				continue
			}
			return "", errors.New("invalid relay exclusion domain")
		}
	}
	// Numeric final labels are not public DNS TLDs and can disguise IP input.
	if strings.IndexFunc(labels[len(labels)-1], func(r rune) bool { return r < '0' || r > '9' }) == -1 {
		return "", errors.New("relay exclusion must be a domain")
	}
	return domain, nil
}

// Excludes uses Apple's exact-or-subdomain matching, not a string suffix that
// would incorrectly exclude notumitylmz.com or notvidi.ilgax.dev.
func Excludes(host string, domains []string) bool {
	host, err := NormalizeDomain(host)
	if err != nil {
		return false
	}
	for _, domain := range domains {
		if host == domain || strings.HasSuffix(host, "."+domain) {
			return true
		}
	}
	return false
}

// Device contains only authoritative DeviceInformation and non-secret state.
// OSVersion must not be populated from a user agent or enrollment form.
type Device struct {
	ID                   uuid.UUID
	OSVersion            string
	HasDeviceInformation bool
	Override             Override
	// IdentityRevision is the non-secret fingerprint of the desired Relay certificate.
	IdentityRevision string
}

// Desired is an immutable, secret-free configuration fingerprint. It is a
// candidate definition, not proof that delivery is enabled or a device is healthy.
type Desired struct {
	DeviceID         uuid.UUID `json:"device_id"`
	Mode             Mode      `json:"mode"`
	OSVersion        string    `json:"os_version"`
	Override         Override  `json:"override"`
	Exclusions       []string  `json:"exclusions"`
	Endpoint         string    `json:"endpoint"`
	IdentityRevision string    `json:"identity_revision"`
	FleetEnabled     bool      `json:"fleet_enabled"`
	Schema           int       `json:"schema"`
}

func Resolve(device Device, config Config) (Desired, error) {
	if device.ID == uuid.Nil {
		return Desired{}, errors.New("relay requires a device identifier")
	}
	if device.Override == "" {
		device.Override = Inherit
	}
	if device.Override != Inherit && device.Override != Enabled && device.Override != Disabled {
		return Desired{}, errors.New("invalid relay override")
	}
	exclusions, err := config.Exclusions()
	if err != nil {
		return Desired{}, err
	}
	endpoint := config.RelayEndpoint
	if endpoint == "" {
		endpoint = Endpoint
	}
	// Restrict runtime endpoints to the dedicated Vidi hostname and audited H3 template.
	// TLS listener changes require a deployment review, never arbitrary URLs.
	if endpoint != Endpoint {
		return Desired{}, errors.New("unsupported relay endpoint")
	}
	fleetEnabled := config.FleetEnabled == nil || *config.FleetEnabled
	mode := Unknown
	version, major, valid := parseOSVersion(device.OSVersion)
	if device.Override == Disabled {
		mode = DisabledMode
	} else if device.HasDeviceInformation && valid {
		switch {
		case major < 17:
			mode = Unsupported
		case major < 26:
			mode = Weaker
		default:
			mode = Strict
		}
	}
	if (mode == Strict || mode == Weaker) && device.Override == Inherit && !fleetEnabled {
		mode = FleetDisabled
	}
	if !device.HasDeviceInformation || !valid {
		version = ""
	}
	return Desired{DeviceID: device.ID, Mode: mode, OSVersion: version,
		Override: device.Override, Exclusions: exclusions, Endpoint: endpoint,
		IdentityRevision: device.IdentityRevision, FleetEnabled: fleetEnabled, Schema: 2}, nil
}

func parseOSVersion(raw string) (string, int, bool) {
	parts := strings.Split(raw, ".")
	if len(parts) < 1 || len(parts) > 3 {
		return "", 0, false
	}
	major := 0
	for i, part := range parts {
		if len(part) == 0 || len(part) > 3 {
			return "", 0, false
		}
		for _, ch := range part {
			if ch < '0' || ch > '9' {
				return "", 0, false
			}
		}
		n, _ := strconv.Atoi(part)
		if i == 0 {
			major = n
		}
		parts[i] = strconv.Itoa(n)
	}
	return strings.Join(parts, "."), major, major > 0
}

func (d Desired) Revision() string {
	encoded, _ := json.Marshal(d)
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:])
}

func (d Desired) PayloadUUID() string {
	return uuid.NewSHA1(d.DeviceID, []byte(Identifier+":"+d.Revision())).String()
}
