package api

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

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
	readinessWrite := false
	oldReconcile := iosPostEnrollmentReconcileFunc
	reconcileDone := make(chan struct{})
	iosPostEnrollmentReconcileFunc = func(context.Context, uuid.UUID, string, string) {
		close(reconcileDone)
	}
	defer func() { iosPostEnrollmentReconcileFunc = oldReconcile }()
	old := db.Pool
	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			return &MockRow{ScanFunc: func(dest ...any) error {
				if strings.Contains(sql, "SELECT id, student_id, platform, removed_at") {
					*dest[0].(*uuid.UUID) = deviceID
					*dest[1].(*uuid.UUID) = studentID
					*dest[2].(*string) = "ios"
					*dest[3].(**time.Time) = nil
				}
				return nil
			}}
		},
		ExecFunc: func(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
			if strings.Contains(sql, "last_ip") {
				lastIPWrite = true
			}
			if strings.Contains(sql, "UPDATE devices SET last_management_checkin") {
				readinessWrite = strings.Contains(sql, "COALESCE(management_ready_at")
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
	if !readinessWrite {
		t.Fatal("Idle Connect must establish one-time management readiness")
	}
	select {
	case <-reconcileDone:
	case <-time.After(time.Second):
		t.Fatal("Idle Connect should schedule post-enrollment reconciliation")
	}
}

func TestHandleMdmEvent_CommandStatusesRecordContactBeforeCommandHandling(t *testing.T) {
	statuses := []string{"Acknowledged", "NotNow", "Error", "CommandFormatError"}
	for _, status := range statuses {
		t.Run(status, func(t *testing.T) {
			deviceID := uuid.New()
			studentID := uuid.New()
			enrollmentID := "enrollment-" + strings.ToLower(status)
			commandUUID := uuid.New().String()
			body := strings.ReplaceAll(
				ackEventBody(commandUUID, status, statusOnlyReport(commandUUID, status), true),
				"66ADE930-5FDF-5EC4-8429-15640684C489", enrollmentID,
			)
			oldKey := nanomdmWebhookKey
			nanomdmWebhookKey = "secret"
			t.Cleanup(func() { nanomdmWebhookKey = oldKey })

			contactRecorded := false
			oldReconcile := iosPostEnrollmentReconcileFunc
			reconcileDone := make(chan struct{})
			iosPostEnrollmentReconcileFunc = func(context.Context, uuid.UUID, string, string) {
				close(reconcileDone)
			}
			t.Cleanup(func() { iosPostEnrollmentReconcileFunc = oldReconcile })

			oldPool := db.Pool
			db.Pool = &MockDB{
				QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
					if strings.Contains(sql, "SELECT id, student_id, platform, removed_at") {
						return &MockRow{ScanFunc: func(dest ...any) error {
							*dest[0].(*uuid.UUID) = deviceID
							*dest[1].(*uuid.UUID) = studentID
							*dest[2].(*string) = "ios"
							*dest[3].(**time.Time) = nil
							return nil
						}}
					}
					if strings.Contains(sql, "FROM mdm_commands WHERE command_uuid") {
						return &MockRow{ScanFunc: func(...any) error { return pgx.ErrNoRows }}
					}
					return &MockRow{}
				},
				ExecFunc: func(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
					if strings.Contains(sql, "UPDATE devices SET last_management_checkin") {
						contactRecorded = true
					}
					return pgconn.NewCommandTag("UPDATE 1"), nil
				},
			}
			t.Cleanup(func() { db.Pool = oldPool })

			req := httptest.NewRequest(http.MethodPost, "/api/mdm/event", bytes.NewReader([]byte(body)))
			mdmWebhookSig(req, body, "secret")
			rec := httptest.NewRecorder()
			HandleMdmEvent(rec, req)
			select {
			case <-reconcileDone:
			case <-time.After(time.Second):
				t.Fatal("command-result Connect should schedule reconciliation")
			}
			if rec.Code != http.StatusOK {
				t.Fatalf("%s Connect returned status %d: %s", status, rec.Code, rec.Body.String())
			}
			if !contactRecorded {
				t.Fatalf("%s Connect did not update common contact state", status)
			}
		})
	}
}

func TestHandleMdmEvent_RemovedDeviceConnectDoesNotRecover(t *testing.T) {
	oldKey := nanomdmWebhookKey
	nanomdmWebhookKey = "secret"
	defer func() { nanomdmWebhookKey = oldKey }()

	body := `{"topic":"mdm.Connect","acknowledge_event":{"status":"Idle","ids":{"id":"removed-enrollment"}}}`
	oldReconcile := iosPostEnrollmentReconcileFunc
	reconcileStarted := false
	iosPostEnrollmentReconcileFunc = func(context.Context, uuid.UUID, string, string) {
		reconcileStarted = true
	}
	defer func() { iosPostEnrollmentReconcileFunc = oldReconcile }()
	oldPool := db.Pool
	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			if strings.Contains(sql, "SELECT id, student_id, platform, removed_at") {
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(*uuid.UUID) = uuid.New()
					*dest[1].(*uuid.UUID) = uuid.New()
					*dest[2].(*string) = "ios"
					removedAt := time.Now()
					*dest[3].(**time.Time) = &removedAt
					return nil
				}}
			}
			return &MockRow{}
		},
		ExecFunc: func(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
			t.Fatalf("removed Connect must not write device state: %s", sql)
			return pgconn.CommandTag{}, nil
		},
	}
	defer func() { db.Pool = oldPool }()

	req := httptest.NewRequest(http.MethodPost, "/api/mdm/event", bytes.NewReader([]byte(body)))
	mdmWebhookSig(req, body, "secret")
	rec := httptest.NewRecorder()
	HandleMdmEvent(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("removed Connect returned status %d", rec.Code)
	}
	if reconcileStarted {
		t.Fatal("removed Connect must not schedule post-enrollment recovery")
	}
}
