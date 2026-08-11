package api

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"core/internal/db"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestMdmEventIsCommandResultRequiresNonEmptyCommandUUID(t *testing.T) {
	blank := "   "
	commandUUID := "command-1"
	cases := []struct {
		name string
		ack  *MdmAcknowledgeInfo
		want bool
	}{
		{name: "no acknowledge event", want: false},
		{name: "idle raw payload without uuid", ack: &MdmAcknowledgeInfo{Status: "Idle", RawPayload: "raw"}, want: false},
		{name: "blank uuid with raw payload", ack: &MdmAcknowledgeInfo{CommandUUID: &blank, RawPayload: "raw"}, want: false},
		{name: "acknowledged uuid", ack: &MdmAcknowledgeInfo{CommandUUID: &commandUUID, Status: "Acknowledged"}, want: true},
		{name: "error uuid", ack: &MdmAcknowledgeInfo{CommandUUID: &commandUUID, Status: "Error"}, want: true},
		{name: "not now uuid", ack: &MdmAcknowledgeInfo{CommandUUID: &commandUUID, Status: "NotNow"}, want: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := (MdmEvent{Topic: "mdm.Connect", AcknowledgeEvent: tc.ack}).isCommandResult()
			if got != tc.want {
				t.Fatalf("isCommandResult() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestHandleAcknowledge_RawPayloadWithoutCommandUUIDIsIgnored(t *testing.T) {
	payload := `{"topic":"mdm.Connect","acknowledge_event":{"status":"Idle","raw_payload":"not-a-command-report","ids":{"id":"enrollment-1"}}}`
	if err := handleAcknowledge(context.Background(), []byte(payload), "enrollment-1"); err != nil {
		t.Fatalf("raw-only Idle event should be ignored by command handler: %v", err)
	}
}

func TestHandleMdmEvent_IdleRawPayloadUsesHeartbeat(t *testing.T) {
	oldKey := nanomdmWebhookKey
	nanomdmWebhookKey = "secret"
	defer func() { nanomdmWebhookKey = oldKey }()

	deviceID := uuid.New()
	studentID := uuid.New()
	lastIPWrite := false
	old := db.Pool
	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			return &MockRow{ScanFunc: func(dest ...any) error {
				if strings.Contains(sql, "SELECT id, student_id FROM devices") {
					*dest[0].(*uuid.UUID) = deviceID
					*dest[1].(*uuid.UUID) = studentID
				}
				return nil
			}}
		},
		ExecFunc: func(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
			if strings.Contains(sql, "last_ip") {
				lastIPWrite = true
			}
			return pgconn.NewCommandTag("UPDATE 1"), nil
		},
	}
	defer func() { db.Pool = old }()

	body := ackEventBody("", "Idle", "raw-but-no-command-uuid", false)
	req := httptest.NewRequest(http.MethodPost, "/api/mdm/event", bytes.NewReader([]byte(body)))
	mdmWebhookSig(req, body, "secret")
	rec := httptest.NewRecorder()
	HandleMdmEvent(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Idle heartbeat returned status %d", rec.Code)
	}
	if lastIPWrite {
		t.Fatal("Idle webhook source must not update canonical last_ip")
	}
}
