package pgsql

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/micromdm/nanomdm/mdm"
)

func TestVidiLockStorageTerminalResultsSurviveRemoveAndHistoryIsBounded(t *testing.T) {
	dsn := os.Getenv("VIDI_TEST_POSTGRES_URL")
	if dsn == "" {
		t.Skip("VIDI_TEST_POSTGRES_URL not set")
	}
	admin, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	schema := fmt.Sprintf("nano_lock_%d", time.Now().UnixNano())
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
	store, err := New(WithDSN(parsed.String()), WithDeleteCommands())
	if err != nil {
		t.Fatal(err)
	}
	defer store.db.Close()
	for _, file := range []string{"schema.sql", "vidi_secure_lock_storage.sql"} {
		ddl, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		// Match the isolated namespace; the production function fixes public.
		if _, err = store.db.Exec(strings.ReplaceAll(string(ddl), "search_path=public,pg_temp", "search_path="+schema+",pg_temp")); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = store.db.Exec(`INSERT INTO devices(id,authenticate,authenticate_at) VALUES('device','test',now()); INSERT INTO enrollments(id,device_id,type,topic,push_magic,token_hex,last_seen_at) VALUES('device','device','Device','test','test','00',now())`); err != nil {
		t.Fatal(err)
	}
	request := mdm.NewRequestWithContext(context.Background(), nil)
	request.EnrollID = &mdm.EnrollID{ID: "device"}
	for i := 0; i < 25; i++ {
		id := fmt.Sprintf("lock-%d", i)
		raw := fmt.Sprintf(`<?xml version="1.0"?><plist><dict><key>CommandUUID</key><string>%s</string><key>Command</key><dict><key>RequestType</key><string>DeviceLock</string></dict></dict></plist>`, id)
		cmd, err := mdm.DecodeCommand([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		if _, err = store.EnqueueCommand(context.Background(), []string{"device"}, cmd); err != nil {
			t.Fatal(err)
		}
		result := []byte(fmt.Sprintf(`<?xml version="1.0"?><plist><dict><key>CommandUUID</key><string>%s</string><key>Status</key><string>Acknowledged</string></dict></plist>`, id))
		if err = store.StoreCommandReport(request, &mdm.CommandResults{CommandUUID: id, Status: "Acknowledged", Raw: result}); err != nil {
			t.Fatal(err)
		}
		var status string
		if err = store.db.QueryRow(`SELECT status FROM command_results WHERE command_uuid=$1`, id).Scan(&status); err != nil || status != "Acknowledged" {
			t.Fatal("remove mode lost DeviceLock result", err)
		}
	}
	var count int
	if err = store.db.QueryRow(`SELECT count(*) FROM commands WHERE request_type='DeviceLock'`).Scan(&count); err != nil || count > 17 {
		t.Fatal("unbounded lock history", count, err)
	}
	// Cancellation is scoped to native locks and cannot affect other commands.
	if _, err = store.db.Exec(`INSERT INTO commands(command_uuid,request_type,command) VALUES('inventory','DeviceInformation','<?xml version="1.0"?><plist/>'); INSERT INTO enrollment_queue(id,command_uuid) VALUES('device','inventory')`); err != nil {
		t.Fatal(err)
	}
	if _, err = store.db.Exec(`SELECT vidi_cancel_lock_command('device','lock-24'); SELECT vidi_cancel_lock_command('device','inventory')`); err != nil {
		t.Fatal(err)
	}
	if err = store.db.QueryRow(`SELECT count(*) FROM commands WHERE command_uuid='lock-24'`).Scan(&count); err != nil || count != 0 {
		t.Fatal("cancelled lock retained", err)
	}
	if err = store.db.QueryRow(`SELECT count(*) FROM commands WHERE command_uuid='inventory'`).Scan(&count); err != nil || count != 1 {
		t.Fatal("cancellation affected inventory", err)
	}
}
