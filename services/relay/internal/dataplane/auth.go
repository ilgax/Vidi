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

// UnconfiguredAuthenticator is a fail-closed test double only. Production
// startup never selects it: missing CA trust or database authorization fails
// startup instead of serving a degraded process.
type UnconfiguredAuthenticator struct{}

func (UnconfiguredAuthenticator) Ready() bool { return false }
func (UnconfiguredAuthenticator) Authenticate(context.Context, *http.Request) (Identity, error) {
	return Identity{}, ErrAuthenticationUnavailable
}
