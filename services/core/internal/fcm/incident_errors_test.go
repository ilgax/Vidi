package fcm

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	firebase "firebase.google.com/go"
	"github.com/stretchr/testify/require"
	"google.golang.org/api/option"
)

type incidentErrorTransport string

func (body incidentErrorTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader(string(body))), Header: make(http.Header), Request: r}, nil
}
func TestIncidentPushRequiresExplicitUnregisteredEvidence(t *testing.T) {
	for _, tc := range []struct{ body, want string }{
		{`{"error":{"status":"NOT_FOUND","message":"project missing"}}`, IncidentProviderConfiguration},
		{`{"error":{"status":"NOT_FOUND","details":[{"@type":"type.googleapis.com/google.firebase.fcm.v1.FcmError","errorCode":"UNREGISTERED"}]}}`, IncidentTokenRejected},
		{`{"error":{"status":"INVALID_ARGUMENT","message":"payload invalid"}}`, IncidentPayloadInvalid},
	} {
		t.Run(tc.want, func(t *testing.T) {
			// Exercise the production send boundary and actual pinned SDK response parsing.
			previous := msgClient
			resetOnce()
			t.Cleanup(func() { resetOnce(); msgClient = previous })
			app, err := firebase.NewApp(context.Background(), &firebase.Config{ProjectID: "test"}, option.WithHTTPClient(&http.Client{Transport: incidentEvidenceTransport{base: incidentErrorTransport(tc.body)}}))
			require.NoError(t, err)
			msgClient, err = app.Messaging(context.Background())
			require.NoError(t, err)
			initOnce = sync.Once{}
			initOnce.Do(func() {})
			err = SendIncidentPush(context.Background(), "test-token", "title", "body", nil, "tag")
			require.Error(t, err)
			require.Equal(t, tc.want, ClassifyIncidentSendError(err))
		})
	}
}
