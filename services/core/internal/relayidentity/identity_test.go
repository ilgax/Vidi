package relayidentity

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"testing"
	"time"

	"github.com/google/uuid"
	"software.sslmate.com/src/go-pkcs12"
)

func TestDedicatedIdentityAndValidity(t *testing.T) {
	now := time.Now()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	root := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Vidi Relay Issuing CA"}, IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(365 * 24 * time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, root, root, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	root, err = x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	issuer := &Issuer{root, key}
	device, generation := uuid.New(), uuid.New()
	material, err := issuer.Issue(device, generation, now, 30*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	private, cert, chain, err := pkcs12.DecodeChain(material.PKCS12, material.Password)
	if err != nil || private == nil || len(chain) != 0 {
		t.Fatal("archive invalid", err)
	}
	if cert.Subject.CommonName == device.String() || len(cert.ExtKeyUsage) != 1 || cert.ExtKeyUsage[0] != x509.ExtKeyUsageClientAuth || cert.KeyUsage != x509.KeyUsageDigitalSignature || cert.IsCA {
		t.Fatal("identity is not Relay only")
	}
	if cert.URIs[0].String() != "vidi-relay://"+device.String()+"/"+generation.String()+"/"+material.ID.String() {
		t.Fatal("binding incorrect")
	}
	if cert.NotAfter.Sub(now.Add(30*24*time.Hour)) > time.Second {
		t.Fatal("validity incorrect")
	}
	for _, days := range []int{0, 6, 91} {
		if _, err = issuer.Issue(device, generation, now, time.Duration(days)*24*time.Hour); err == nil {
			t.Fatal("unsafe validity accepted")
		}
	}
}
