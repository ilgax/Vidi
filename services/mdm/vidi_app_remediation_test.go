package pgsql

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/micromdm/nanomdm/mdm"
)

func TestVidiAppRemediationDeliveryAuthorization(t *testing.T) {
	cmd := &mdm.Command{CommandUUID: "test-command", Raw: []byte("<?xml version=\"1.0\"?>" + vidiAppRemediationMarker + "<plist/>")}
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
			t.Setenv("VIDI_APP_REMEDIATION_AUTH_URL", server.URL)
			t.Setenv("NANOMDM_WEBHOOK_KEY", "test-key")
			allowed, err := vidiAppRemediationAuthorize(context.Background(), cmd, "test-enrollment")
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
	if allowed, err := vidiAppRemediationAuthorize(context.Background(), cmd, "test"); allowed || err == nil {
		t.Fatal("missing key must fail closed")
	}
	cmd.Raw = []byte("<plist/>")
	if allowed, err := vidiAppRemediationAuthorize(context.Background(), cmd, "test"); !allowed || err != nil {
		t.Fatal("ordinary commands should not use remediation authorization")
	}
}

func TestVidiAppRemediationPostgresDelivery(t *testing.T) {
	dsn := os.Getenv("VIDI_TEST_POSTGRES_URL")
	if dsn == "" {
		t.Skip("VIDI_TEST_POSTGRES_URL not set")
	}
	admin, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	schema := fmt.Sprintf("nano_remediation_%d", time.Now().UnixNano())
	if _, err = admin.Exec("CREATE SCHEMA " + schema); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = admin.Exec("DROP SCHEMA " + schema + " CASCADE") }()
	parsed, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	q := parsed.Query()
	q.Set("search_path", schema)
	parsed.RawQuery = q.Encode()
	storage, err := New(WithDSN(parsed.String()))
	if err != nil {
		t.Fatal(err)
	}
	defer storage.db.Close()
	ddl, err := os.ReadFile("schema.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = storage.db.Exec(string(ddl)); err != nil {
		t.Fatal(err)
	}
	if _, err = storage.db.Exec(`INSERT INTO devices(id,authenticate,authenticate_at) VALUES('device','test',now());INSERT INTO enrollments(id,device_id,type,topic,push_magic,token_hex,last_seen_at) VALUES('device','device','Device','test','test','00',now())`); err != nil {
		t.Fatal(err)
	}
	var code atomic.Int32
	code.Store(503)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(int(code.Load())) }))
	defer server.Close()
	t.Setenv("VIDI_APP_REMEDIATION_AUTH_URL", server.URL)
	t.Setenv("NANOMDM_WEBHOOK_KEY", "test-key")
	raw := []byte(`<?xml version="1.0"?>` + vidiAppRemediationMarker + `<plist><dict><key>CommandUUID</key><string>remediation-command</string><key>Command</key><dict><key>RequestType</key><string>InstallApplication</string><key>Identifier</key><string>com.example.app</string><key>ChangeManagementState</key><string>Managed</string></dict></dict></plist>`)
	cmd, err := mdm.DecodeCommand(raw)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = storage.EnqueueCommand(context.Background(), []string{"device"}, cmd); err != nil {
		t.Fatal(err)
	}
	request := mdm.NewRequestWithContext(context.Background(), nil)
	request.EnrollID = &mdm.EnrollID{ID: "device"}
	if delivered, err := storage.RetrieveNextCommand(request, false); err == nil || delivered != nil {
		t.Fatal("Core outage did not block delivery")
	}
	code.Store(204)
	if delivered, err := storage.RetrieveNextCommand(request, false); err != nil || delivered == nil || !bytes.Equal(delivered.Raw, raw) {
		t.Fatal("authorized command not delivered", err)
	}
	// A later fetch reauthorizes, even after a previous successful handoff.
	code.Store(410)
	if delivered, err := storage.RetrieveNextCommand(request, false); err != nil || delivered != nil {
		t.Fatal("revoked command delivered", err)
	}
	var active bool
	if err = storage.db.QueryRow(`SELECT active FROM enrollment_queue WHERE command_uuid='remediation-command'`).Scan(&active); err != nil || active {
		t.Fatal("retired command remains queued", err)
	}
	code.Store(204)
	if delivered, err := storage.RetrieveNextCommand(request, false); err != nil || delivered != nil {
		t.Fatal("retired command resurrected", err)
	}
}
