package mdm

import (
	"context"
	"crypto/x509"
	"crypto/x509/pkix"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

type relayAcceptingVerifier struct{ calls int }

func (v *relayAcceptingVerifier) Verify(context.Context, *x509.Certificate) error {
	v.calls++
	return nil
}

func TestVidiRelayIdentityCannotAuthenticateToMDM(t *testing.T) {
	for _, tc := range []struct {
		name    string
		cert    *x509.Certificate
		blocked bool
	}{
		{"relay CN", &x509.Certificate{Subject: pkix.Name{CommonName: "vidi-relay:identity"}}, true},
		{"relay binding", &x509.Certificate{URIs: []*url.URL{{Scheme: "vidi-relay", Host: "device"}}}, true},
		{"bootstrap unchanged", &x509.Certificate{Subject: pkix.Name{CommonName: "8a4a8d4f-6c30-42dc-91fb-d5ae3dfdd53e"}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			verifier := &relayAcceptingVerifier{}
			reached := false
			next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { reached = true; w.WriteHeader(http.StatusNoContent) })
			req := httptest.NewRequest("PUT", "/mdm", nil)
			req = req.WithContext(context.WithValue(req.Context(), contextKeyCert{}, tc.cert))
			response := httptest.NewRecorder()
			CertVerifyMiddleware(next, verifier, nil).ServeHTTP(response, req)
			if tc.blocked {
				if reached || verifier.calls != 0 || response.Code != http.StatusBadRequest {
					t.Fatal("Relay identity reached MDM verification or enrollment")
				}
			} else if !reached || verifier.calls != 1 || response.Code != http.StatusNoContent {
				t.Fatal("bootstrap verification changed")
			}
		})
	}
}
