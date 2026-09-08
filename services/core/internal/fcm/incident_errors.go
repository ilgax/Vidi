package fcm

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"firebase.google.com/go/messaging"
	"golang.org/x/oauth2"
	"google.golang.org/api/googleapi"
)

const (
	IncidentTokenRejected         = "registration_rejected"
	IncidentProviderTransient     = "provider_transient"
	IncidentProviderConfiguration = "provider_configuration"
	IncidentPayloadInvalid        = "provider_payload"
)

// Classification uses the pinned v3.13.0 SDK helpers, not error-message matching.
// In particular, INVALID_ARGUMENT can describe the payload: never purge for it.
func ClassifyIncidentSendError(err error) string {
	var classified *incidentClassifiedError
	if errors.As(err, &classified) {
		return classified.kind
	}
	for cause := err; cause != nil; cause = errors.Unwrap(cause) {
		switch {
		case messaging.IsRegistrationTokenNotRegistered(cause):
			return IncidentTokenRejected
		case errors.Is(cause, ErrMessagingUnavailable), messaging.IsInvalidAPNSCredentials(cause), messaging.IsMismatchedCredential(cause):
			return IncidentProviderConfiguration
		case messaging.IsInvalidArgument(cause):
			return IncidentPayloadInvalid
		case messaging.IsInternal(cause), messaging.IsMessageRateExceeded(cause), messaging.IsServerUnavailable(cause):
			return IncidentProviderTransient
		}
	}
	var oauth *oauth2.RetrieveError
	if errors.As(err, &oauth) && oauth.Response != nil && (oauth.Response.StatusCode == 401 || oauth.Response.StatusCode == 403) {
		return IncidentProviderConfiguration
	}
	var apiError *googleapi.Error
	if errors.As(err, &apiError) {
		if apiError.Code == 401 || apiError.Code == 403 {
			return IncidentProviderConfiguration
		}
		if apiError.Code == 400 {
			return IncidentPayloadInvalid
		}
	}
	// Unknown/network errors remain retryable and visible; they prove no token defect.
	return IncidentProviderTransient
}

type incidentClassifiedError struct {
	kind string
	err  error
}

func (e *incidentClassifiedError) Error() string { return e.err.Error() }
func (e *incidentClassifiedError) Unwrap() error { return e.err }

type incidentEvidenceKey struct{}
type incidentTokenEvidence struct{ unregistered bool }
type incidentEvidenceTransport struct{ base http.RoundTripper }
type incidentResponseBody struct {
	io.Reader
	io.Closer
}

// Retain only token-specific error evidence discarded by the old SDK. The body
// is restored unchanged for SDK parsing; no response diagnostics are persisted.
func (t incidentEvidenceTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := t.base.RoundTrip(r)
	evidence, _ := r.Context().Value(incidentEvidenceKey{}).(*incidentTokenEvidence)
	if err != nil || evidence == nil || resp.StatusCode < 400 {
		return resp, err
	}
	raw, readErr := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	resp.Body = incidentResponseBody{Reader: io.MultiReader(bytes.NewReader(raw), resp.Body), Closer: resp.Body}
	if readErr == nil {
		var body struct {
			Error struct {
				Details []struct {
					Type string `json:"@type"`
					Code string `json:"errorCode"`
				} `json:"details"`
			} `json:"error"`
		}
		if json.Unmarshal(raw, &body) == nil {
			for _, d := range body.Error.Details {
				if d.Type == "type.googleapis.com/google.firebase.fcm.v1.FcmError" && d.Code == "UNREGISTERED" {
					evidence.unregistered = true
				}
			}
		}
	}
	return resp, nil
}
