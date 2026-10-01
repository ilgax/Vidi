package pgsql

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/micromdm/nanomdm/mdm"
	"github.com/micromdm/nanomdm/storage/pgsql/relaysecure"
)

func TestVidiRelayEncryptedQueue(t *testing.T) {
	keyfile := filepath.Join(t.TempDir(), "keys.json")
	config := []byte(`{"active":"v1","keys":{"v1":"` + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32)) + `"}}`)
	if err := os.WriteFile(keyfile, config, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("RELAY_STORAGE_KEYRING_FILE", keyfile)
	keys, err := relaysecure.Parse(config)
	if err != nil {
		t.Fatal(err)
	}
	profile := `<?xml version="1.0"?><plist version="1.0"><dict><key>PayloadIdentifier</key><string>com.vidi.ios.relay</string><key>PrivateTestMarker</key><string>secret-private-key</string></dict></plist>`
	raw := []byte(`<?xml version="1.0"?><plist version="1.0"><dict><key>CommandUUID</key><string>command</string><key>Command</key><dict><key>RequestType</key><string>InstallProfile</string><key>Payload</key><data>` + base64.StdEncoding.EncodeToString([]byte(profile)) + `</data></dict></dict></plist>`)
	sealed, err := relaysecure.SealCommand(keys, "command", "enrollment", strings.Repeat("a", 64), raw)
	if err != nil {
		t.Fatal(err)
	}
	cmd, err := mdm.DecodeCommand(sealed)
	if err != nil {
		t.Fatal(err)
	}
	if err = vidiRelayValidate([]string{"enrollment"}, cmd); err != nil {
		t.Fatal(err)
	}
	if err = vidiRelayValidate([]string{"enrollment", "other"}, cmd); err == nil {
		t.Fatal("multiple recipients accepted")
	}
	if _, err = vidiRelayOpen(cmd, "other"); err == nil {
		t.Fatal("wrong enrollment accepted")
	}
	opened, err := vidiRelayOpen(cmd, "enrollment")
	if err != nil || !bytes.Equal(opened.Raw, raw) {
		t.Fatal("delivery failed", err)
	}
	if !bytes.Equal(cmd.Raw, sealed) {
		t.Fatal("stored command mutated to plaintext")
	}
	if err = vidiRelayValidate([]string{"enrollment"}, opened); err == nil {
		t.Fatal("plaintext Relay accepted")
	}
	t.Setenv("RELAY_STORAGE_KEYRING_FILE", "missing")
	if _, err = vidiRelayOpen(cmd, "enrollment"); err == nil {
		t.Fatal("missing key accepted")
	}
}

func TestVidiRelayPostgresLifecycle(t *testing.T) {
	// The full production adapter stack also authorizes sealed profile delivery
	// in Core. Supply an active permit for this encrypted-storage lifecycle test;
	// the profile adapter tests separately exercise revocation and fail-closed
	// behavior. The Relay-only harness ignores these settings.
	gate := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer gate.Close()
	t.Setenv("VIDI_PROFILE_REPAIR_AUTH_URL", gate.URL)
	t.Setenv("NANOMDM_WEBHOOK_KEY", "relay-lifecycle-fixture")
	dsn := os.Getenv("VIDI_RELAY_NANOMDM_TEST_DSN")
	if dsn == "" {
		t.Skip("VIDI_RELAY_NANOMDM_TEST_DSN not set")
	}
	admin, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	schema := fmt.Sprintf("nano_relay_%d", time.Now().UnixNano())
	if _, err = admin.Exec("CREATE SCHEMA " + schema); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = admin.Exec("DROP SCHEMA " + schema + " CASCADE") }()
	parsed, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	query := parsed.Query()
	query.Set("search_path", schema)
	parsed.RawQuery = query.Encode()
	storage, err := New(WithDSN(parsed.String()))
	if err != nil {
		t.Fatal(err)
	}
	defer storage.db.Close()
	for _, file := range []string{"schema.sql", "vidi_relay_storage.sql"} {
		data, e := os.ReadFile(file)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = storage.db.Exec(strings.ReplaceAll(string(data), "search_path=public,pg_temp", "search_path="+schema+",pg_temp")); e != nil {
			t.Fatal(e)
		}
	}
	if _, err = storage.db.Exec(`INSERT INTO devices(id,authenticate,authenticate_at) VALUES('device','test',now());INSERT INTO enrollments(id,device_id,type,topic,push_magic,token_hex,last_seen_at) VALUES('device','device','Device','test','test','00',now())`); err != nil {
		t.Fatal(err)
	}
	config := []byte(`{"active":"v1","keys":{"v1":"` + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32)) + `"}}`)
	path := filepath.Join(t.TempDir(), "keys")
	if err = os.WriteFile(path, config, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("RELAY_STORAGE_KEYRING_FILE", path)
	keys, err := relaysecure.Parse(config)
	if err != nil {
		t.Fatal(err)
	}
	profile := `<?xml version="1.0"?><plist><dict><key>PayloadIdentifier</key><string>com.vidi.ios.relay</string><key>PrivateTestMarker</key><string>do-not-retain</string></dict></plist>`
	raw := []byte(`<?xml version="1.0"?><plist><dict><key>CommandUUID</key><string>relay-command</string><key>Command</key><dict><key>RequestType</key><string>InstallProfile</string><key>Payload</key><data>` + base64.StdEncoding.EncodeToString([]byte(profile)) + `</data></dict></dict></plist>`)
	sealed, err := relaysecure.SealCommand(keys, "relay-command", "device", strings.Repeat("a", 64), raw)
	if err != nil {
		t.Fatal(err)
	}
	cmd, err := mdm.DecodeCommand(sealed)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = storage.EnqueueCommand(context.Background(), []string{"device"}, cmd); err != nil {
		t.Fatal(err)
	}
	request := mdm.NewRequestWithContext(context.Background(), nil)
	request.EnrollID = &mdm.EnrollID{ID: "device"}
	delivered, err := storage.RetrieveNextCommand(request, false)
	if err != nil || delivered == nil || !bytes.Equal(delivered.Raw, raw) || !delivered.Sensitive {
		t.Fatal("decrypted delivery failed", err)
	}
	result := &mdm.CommandResults{CommandUUID: "relay-command", Status: "NotNow", Raw: []byte(`<?xml version="1.0"?><plist><string>do-not-retain</string></plist>`)}
	if err = storage.StoreCommandReport(request, result); err != nil {
		t.Fatal(err)
	}
	delivered, err = storage.RetrieveNextCommand(request, false)
	if err != nil || delivered == nil || !bytes.Equal(delivered.Raw, raw) {
		t.Fatal("NotNow retry failed", err)
	}
	var stored string
	if err = storage.db.QueryRow(`SELECT command FROM commands WHERE command_uuid='relay-command'`).Scan(&stored); err != nil || stored != string(sealed) {
		t.Fatal("pending not encrypted", err)
	}
	result.Status = "Acknowledged"
	if err = storage.StoreCommandReport(request, result); err != nil {
		t.Fatal(err)
	}
	if err = storage.db.QueryRow(`SELECT command FROM commands WHERE command_uuid='relay-command'`).Scan(&stored); err != nil || !strings.Contains(stored, "VidiRelayScrubbed") {
		t.Fatal("ACK not scrubbed", err)
	}
	if err = storage.db.QueryRow(`SELECT result FROM command_results WHERE command_uuid='relay-command'`).Scan(&stored); err != nil || strings.Contains(stored, "do-not-retain") {
		t.Fatal("report retained private input", err)
	}
	delivered, err = storage.RetrieveNextCommand(request, false)
	if err != nil || delivered != nil {
		t.Fatal("ACK replay queued", err)
	}
}
