// Package relayidentity issues identities exclusively for the Relay trust domain.
package relayidentity

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"errors"
	"math/big"
	"net/url"
	"time"

	"github.com/google/uuid"
	"software.sslmate.com/src/go-pkcs12"
)

var ErrIdentity = errors.New("relay identity issuance unavailable")

type Issuer struct {
	cert *x509.Certificate
	key  crypto.Signer
}
type Material struct {
	PKCS12      []byte    `json:"pkcs12"`
	Password    string    `json:"password"`
	Certificate []byte    `json:"certificate"`
	ID          uuid.UUID `json:"id"`
	Fingerprint string    `json:"fingerprint"`
	NotAfter    time.Time `json:"not_after"`
}

func Load(certPath, keyPath string) (*Issuer, error) {
	pair, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil || len(pair.Certificate) != 1 {
		return nil, ErrIdentity
	}
	cert, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil || !cert.IsCA || cert.KeyUsage&x509.KeyUsageCertSign == 0 {
		return nil, ErrIdentity
	}
	// Keep issuance separate from the bootstrap issuer. NanoMDM also rejects
	// Relay namespace identities before enrollment association.
	if cert.Subject.CommonName != "Vidi Relay Issuing CA" {
		return nil, ErrIdentity
	}
	key, ok := pair.PrivateKey.(crypto.Signer)
	if !ok {
		return nil, ErrIdentity
	}
	return &Issuer{cert, key}, nil
}
func (i *Issuer) Issue(device, generation uuid.UUID, now time.Time, lifetime time.Duration) (Material, error) {
	if device == uuid.Nil || generation == uuid.Nil || lifetime < 7*24*time.Hour || lifetime > 90*24*time.Hour || now.Before(i.cert.NotBefore) || now.Add(lifetime).After(i.cert.NotAfter) {
		return Material{}, ErrIdentity
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return Material{}, ErrIdentity
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 159))
	if err != nil {
		return Material{}, ErrIdentity
	}
	id := uuid.New()
	binding := &url.URL{Scheme: "vidi-relay", Host: device.String(), Path: "/" + generation.String() + "/" + id.String()}
	template := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: "vidi-relay:" + id.String()}, NotBefore: now.Add(-5 * time.Minute), NotAfter: now.Add(lifetime), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, BasicConstraintsValid: true, URIs: []*url.URL{binding}}
	der, err := x509.CreateCertificate(rand.Reader, template, i.cert, &key.PublicKey, i.key)
	if err != nil {
		return Material{}, ErrIdentity
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return Material{}, ErrIdentity
	}
	password := uuid.NewString() + uuid.NewString()
	// Legacy encoding is intentional for Apple's PKCS#12 interoperability. The
	// private archive and its password are additionally protected by AES-256-GCM.
	archive, err := pkcs12.Legacy.Encode(key, cert, nil, password)
	if err != nil {
		return Material{}, ErrIdentity
	}
	fingerprint := sha256.Sum256(der)
	return Material{archive, password, der, id, hex.EncodeToString(fingerprint[:]), cert.NotAfter}, nil
}
