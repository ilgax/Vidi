package mdm

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/micromdm/nanolib/log"
	"github.com/micromdm/nanomdm/mdm"
)

const vidiLockFixture = `<?xml version="1.0"?><plist version="1.0"><dict><key>CommandUUID</key><string>fixture-lock</string><key>Command</key><dict><key>RequestType</key><string>DeviceLock</string></dict></dict></plist>`

func TestVidiSecureLockFinalHandoff(t *testing.T) {
	for _, test := range []struct {
		name        string
		status      int
		permit      string
		want        int
		wantCommand bool
	}{
		{"active", 200, `{"valid_for_ms":60000}`, 200, true},
		{"stale", 410, "", 200, false},
		{"unavailable", 503, "", 503, false},
		{"malformed permit", 200, `{}`, 503, false},
		{"expired", 200, `{"valid_for_ms":0}`, 503, false},
		// The one-second margin is measured from the request on this host's
		// monotonic clock; no absolute timestamp crosses hosts.
		{"inside safety margin", 200, `{"valid_for_ms":900}`, 503, false},
		{"legacy absolute permit", 200, fmt.Sprintf(`{"valid_until":%q}`, time.Now().Add(time.Minute).Format(time.RFC3339Nano)), 503, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			released := make(chan struct{}, 1)
			gate := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				user, key, ok := r.BasicAuth()
				if !ok || user != "nanomdm" || key != "fixture-key" {
					t.Error("missing server credential")
				}
				var request map[string]string
				if json.NewDecoder(r.Body).Decode(&request) != nil || request["command_uuid"] != "fixture-lock" || request["enrollment_id"] != "fixture-enrollment" {
					t.Error("wrong command identity")
				}
				w.WriteHeader(test.status)
				if test.status == 200 {
					_, _ = io.WriteString(w, test.permit+"\n")
					w.(http.Flusher).Flush()
					<-r.Context().Done()
					released <- struct{}{}
				}
			}))
			defer gate.Close()
			t.Setenv("VIDI_SECURE_LOCK_AUTH_URL", gate.URL)
			t.Setenv("NANOMDM_WEBHOOK_KEY", "fixture-key")
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				// A real response writer exercises the bounded WriteDeadline and
				// Flush; recorder-only tests would miss a fail-open handoff.
				wrapped := &vidiLockWriter{ResponseWriter: w, released: released, t: t}
				if !vidiWriteSecureLockResponse(wrapped, r, "fixture-enrollment", []byte(vidiLockFixture)) {
					t.Error("DeviceLock guard bypassed")
				}
			}))
			defer server.Close()
			response, err := http.Get(server.URL)
			if err != nil {
				t.Fatal(err)
			}
			body, err := io.ReadAll(response.Body)
			response.Body.Close()
			if err != nil {
				t.Fatal(err)
			}
			if response.StatusCode != test.want {
				t.Fatalf("status=%d, want %d", response.StatusCode, test.want)
			}
			if strings.Contains(string(body), "DeviceLock") != test.wantCommand {
				t.Fatalf("unexpected command response: %s", body)
			}
			if test.status == 200 {
				select {
				case <-released:
				case <-time.After(time.Second):
					t.Fatal("Core permit not released after response")
				}
			}
		})
	}
}

type vidiLockWriter struct {
	http.ResponseWriter
	released <-chan struct{}
	t        *testing.T
}

func (w *vidiLockWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func (w *vidiLockWriter) Write(body []byte) (int, error) {
	if strings.Contains(string(body), "DeviceLock") {
		select {
		case <-w.released:
			w.t.Error("permit released before handoff")
		default:
		}
	}
	return w.ResponseWriter.Write(body)
}

func TestVidiSecureLockUnrelatedCommandsUnaffected(t *testing.T) {
	for _, requestType := range []string{"DeviceInformation", "ProfileList", "InstalledApplicationList", "InstallProfile", "RemoveProfile"} {
		raw := strings.Replace(vidiLockFixture, "DeviceLock", requestType, 1)
		if vidiWriteSecureLockResponse(httptest.NewRecorder(), httptest.NewRequest("PUT", "/mdm", nil), "fixture", []byte(raw)) {
			t.Fatalf("guard changed %s behavior", requestType)
		}
	}
	if vidiWriteSecureLockResponse(httptest.NewRecorder(), httptest.NewRequest("PUT", "/mdm", nil), "fixture", nil) {
		t.Fatal("guard changed empty MDM response")
	}
}

func TestVidiSecureLockMissingCredentialFailsClosed(t *testing.T) {
	t.Setenv("NANOMDM_WEBHOOK_KEY", "")
	response := httptest.NewRecorder()
	vidiWriteSecureLockResponse(response, httptest.NewRequest("PUT", "/mdm", nil), "fixture", []byte(vidiLockFixture))
	if response.Code != http.StatusServiceUnavailable || strings.Contains(response.Body.String(), "DeviceLock") {
		t.Fatal("lock delivered without authorization")
	}
}

func TestVidiSecureLockDelayedServiceResponseRequiresFreshPermit(t *testing.T) {
	// A command fetched earlier is never authorized by the queue fetch alone.
	gate := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusGone) }))
	defer gate.Close()
	t.Setenv("VIDI_SECURE_LOCK_AUTH_URL", gate.URL)
	t.Setenv("NANOMDM_WEBHOOK_KEY", "fixture-key")
	request := httptest.NewRequest("PUT", "/mdm", nil).WithContext(context.Background())
	response := httptest.NewRecorder()
	if !vidiWriteSecureLockResponse(response, request, "fixture", []byte(vidiLockFixture)) || response.Body.Len() != 0 {
		t.Fatal("stale fetched lock reached device")
	}
}

type vidiLockService struct{ raw []byte }

func (s vidiLockService) CommandAndReportResults(r *mdm.Request, _ *mdm.CommandResults) (*mdm.Command, error) {
	// The real NanoMDM service normalizes enrollment on this request before
	// returning. The HTTP adapter must use that exact ID for final handoff.
	r.EnrollID = &mdm.EnrollID{ID: "normalized-enrollment"}
	return mdm.DecodeCommand(s.raw)
}

func TestVidiSecureLockHTTPHandlerFencesFetchedCommand(t *testing.T) {
	var called atomic.Bool
	gate := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request map[string]string
		if json.NewDecoder(r.Body).Decode(&request) != nil || request["enrollment_id"] != "normalized-enrollment" {
			t.Error("HTTP handler lost normalized enrollment identity")
		}
		called.Store(true)
		w.WriteHeader(http.StatusGone)
	}))
	defer gate.Close()
	t.Setenv("VIDI_SECURE_LOCK_AUTH_URL", gate.URL)
	t.Setenv("NANOMDM_WEBHOOK_KEY", "fixture-key")
	server := httptest.NewServer(CommandAndReportResultsHandler(vidiLockService{[]byte(vidiLockFixture)}, log.NopLogger))
	defer server.Close()
	report := `<?xml version="1.0"?><plist><dict><key>Status</key><string>Idle</string><key>UDID</key><string>device</string></dict></plist>`
	response, err := http.Post(server.URL, "application/xml", strings.NewReader(report))
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(response.Body)
	response.Body.Close()
	if err != nil || !called.Load() || response.StatusCode != http.StatusOK || len(body) != 0 {
		t.Fatal("final HTTP handler leaked a stale DeviceLock", string(body), err)
	}
}
