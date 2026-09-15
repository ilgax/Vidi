package dataplane

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"
)

// Identity contains only an authenticated canonical device identifier. Never
// return a certificate CN, header claim or URL identifier without validation.
type Identity struct{ Device uuid.UUID }
type Authenticator interface {
	Authenticate(context.Context, *http.Request) (Identity, error)
	Ready() bool
}

var ErrAuthenticationUnavailable = errors.New("relay authentication not configured")

type UnconfiguredAuthenticator struct{}

func (UnconfiguredAuthenticator) Ready() bool { return false }
func (UnconfiguredAuthenticator) Authenticate(context.Context, *http.Request) (Identity, error) {
	return Identity{}, ErrAuthenticationUnavailable
}

// No production certificate or bearer adapter exists yet. Apple must first
// confirm cross-profile identity references; same-profile identity is the other
// option. Test adapters are defined only in _test.go files.
