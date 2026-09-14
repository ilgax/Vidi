package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/netip"
	"net/url"
	"regexp"
	"strings"

	"github.com/google/uuid"
	"howett.net/plist"
)

// IOSDNSConfig is the immutable, server-issued enrollment snapshot. Nil optional
// values mean no plist key, including false vs nil for AllowFailover.
type IOSDNSConfig struct {
	PayloadScope             string   `json:"payload_scope"`
	DNSProtocol              string   `json:"dns_protocol"`
	IncludeServerURL         bool     `json:"include_server_url"`
	ServerURL                *string  `json:"server_url"`
	ServerAddresses          []string `json:"server_addresses"`
	IncludeIdentity          bool     `json:"include_identity"`
	OnDemandAction           *string  `json:"on_demand_action"`
	SupplementalMatchDomains []string `json:"supplemental_match_domains"`
	AllowFailover            *bool    `json:"allow_failover"`
}

func defaultIOSDNSConfig() IOSDNSConfig {
	endpoint := strings.TrimRight(mdmServerURL, "/") + "/dns-query"
	action := "Connect"
	return IOSDNSConfig{PayloadScope: "System", DNSProtocol: "HTTPS", IncludeServerURL: true,
		ServerURL: &endpoint, ServerAddresses: []string{"23.94.105.198"}, IncludeIdentity: true, OnDemandAction: &action}
}

var dnsDomainLabel = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)

func decodeIOSDNSConfig(raw []byte) (IOSDNSConfig, error) {
	var config IOSDNSConfig
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&config); err != nil {
		return config, err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return config, fmt.Errorf("unexpected trailing config data")
	}
	return config, config.validate()
}

func (config IOSDNSConfig) validate() error {
	if config.PayloadScope != "System" || config.DNSProtocol != "HTTPS" {
		return fmt.Errorf("unsupported DNS scope or protocol")
	}
	if config.IncludeServerURL {
		if config.ServerURL == nil {
			return fmt.Errorf("missing managed server URL")
		}
		endpoint, err := url.Parse(*config.ServerURL)
		if err != nil || endpoint.Scheme != "https" || endpoint.Hostname() == "" || endpoint.User != nil || endpoint.RawQuery != "" || endpoint.Fragment != "" {
			return fmt.Errorf("invalid managed server URL")
		}
	} else if config.ServerURL != nil {
		return fmt.Errorf("omitted server URL must be null")
	}
	if config.OnDemandAction != nil && *config.OnDemandAction != "Connect" {
		return fmt.Errorf("unsupported on-demand action")
	}
	if config.ServerAddresses != nil && (len(config.ServerAddresses) == 0 || len(config.ServerAddresses) > 32) {
		return fmt.Errorf("invalid address count")
	}
	for _, address := range config.ServerAddresses {
		ip, err := netip.ParseAddr(address)
		if err != nil || ip.Zone() != "" {
			return fmt.Errorf("invalid server address")
		}
	}
	if config.SupplementalMatchDomains != nil && (len(config.SupplementalMatchDomains) == 0 || len(config.SupplementalMatchDomains) > 64) {
		return fmt.Errorf("invalid domain count")
	}
	for _, domain := range config.SupplementalMatchDomains {
		host := strings.TrimPrefix(domain, "*.")
		if len(host) > 253 {
			return fmt.Errorf("invalid domain")
		}
		for _, label := range strings.Split(host, ".") {
			if !dnsDomainLabel.MatchString(label) {
				return fmt.Errorf("invalid domain")
			}
		}
	}
	return nil
}

func buildDNSPayload(config IOSDNSConfig, dnsUUID, identityUUID uuid.UUID, s profileStrings) string {
	settings := map[string]any{"DNSProtocol": config.DNSProtocol}
	if config.IncludeServerURL {
		settings["ServerURL"] = *config.ServerURL
	}
	if config.IncludeIdentity {
		settings["PayloadCertificateUUID"] = identityUUID.String()
	}
	if config.ServerAddresses != nil {
		settings["ServerAddresses"] = config.ServerAddresses
	}
	if config.SupplementalMatchDomains != nil {
		settings["SupplementalMatchDomains"] = config.SupplementalMatchDomains
	}
	if config.AllowFailover != nil {
		settings["AllowFailover"] = *config.AllowFailover
	}
	payload := map[string]any{
		"PayloadType": "com.apple.dnsSettings.managed", "PayloadVersion": 1,
		"PayloadIdentifier": dnsDomain + ".vidi.dns." + dnsUUID.String(),
		"PayloadUUID":       dnsUUID.String(), "PayloadDisplayName": s.dnsDisplayName,
		"PayloadDescription": s.dnsDescription, "DNSSettings": settings,
	}
	if config.OnDemandAction != nil {
		payload["OnDemandRules"] = []map[string]string{{"Action": *config.OnDemandAction}}
	}
	// This allowlisted tree contains only plist-supported primitive types.
	encoded, err := plist.Marshal(payload, plist.XMLFormat)
	if err != nil {
		panic(fmt.Sprintf("marshal typed DNS payload: %v", err))
	}
	fragment := string(encoded)
	start := strings.Index(fragment, "<dict>")
	end := strings.LastIndex(fragment, "</dict>") + len("</dict>")
	return fragment[start:end]
}
