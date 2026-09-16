package mdm

import (
	"crypto/x509"
	"strings"
)

// Reject Relay-only identities before MDM enrollment association, even when an
// operator chains the dedicated Relay intermediate to an existing Vidi root.
func vidiRelayIdentity(cert *x509.Certificate) bool {
	if cert == nil {
		return false
	}
	if strings.HasPrefix(cert.Subject.CommonName, "vidi-relay:") {
		return true
	}
	for _, uri := range cert.URIs {
		if uri != nil && strings.EqualFold(uri.Scheme, "vidi-relay") {
			return true
		}
	}
	return false
}
