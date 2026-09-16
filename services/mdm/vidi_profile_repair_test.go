package pgsql

import (
	"context"
	"encoding/json"
	"github.com/micromdm/nanomdm/mdm"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestVidiProfileRepairDeliveryAuthorization(t *testing.T) {
	cmd := &mdm.Command{CommandUUID: "test-command", Raw: []byte("<?xml version=\"1.0\"?>" + vidiProfileRepairMarker + "<plist/>")}
	for _, code := range []int{204, 200, 401, 410, 500, 503} {
		t.Run(http.StatusText(code), func(t *testing.T) {
			calls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				user, key, ok := r.BasicAuth()
				if !ok || user != "nanomdm" || key != "test-key" {
					t.Error("missing authentication")
				}
				var body map[string]string
				if json.NewDecoder(r.Body).Decode(&body) != nil || body["command_uuid"] != "test-command" || body["enrollment_id"] != "test-enrollment" {
					t.Error("invalid correlation")
				}
				if len(body) != 2 {
					t.Error("payload must contain correlation only")
				}
				w.WriteHeader(code)
			}))
			defer server.Close()
			t.Setenv("VIDI_PROFILE_REPAIR_AUTH_URL", server.URL)
			t.Setenv("NANOMDM_WEBHOOK_KEY", "test-key")
			allowed, err := vidiProfileRepairAuthorize(context.Background(), cmd, "test-enrollment")
			if allowed != (code == 204) {
				t.Fatal("authorization did not fail closed")
			}
			if (err == nil) != (code == 204 || code == 410) {
				t.Fatal("transient versus retired classification")
			}
			if calls != 1 {
				t.Fatal("expected one authorization")
			}
		})
	}
	t.Setenv("NANOMDM_WEBHOOK_KEY", "")
	if allowed, err := vidiProfileRepairAuthorize(context.Background(), cmd, "test"); allowed || err == nil {
		t.Fatal("missing key must fail closed")
	}
	cmd.Raw = []byte("<plist/>")
	if allowed, err := vidiProfileRepairAuthorize(context.Background(), cmd, "test"); !allowed || err != nil {
		t.Fatal("ordinary commands should not use remediation authorization")
	}
}
