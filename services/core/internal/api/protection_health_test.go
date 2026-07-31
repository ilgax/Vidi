package api

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"core/internal/db"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func healthyProtection() ProtectionHealth {
	return ProtectionHealth{
		VPN:              "active",
		DeviceAdmin:      "active",
		Notifications:    "allowed",
		FullScreenIntent: "allowed",
		PrivateDNS:       "off",
	}
}

func TestProtectionHealthNormalize(t *testing.T) {
	tests := []struct {
		name    string
		mutate  func(*ProtectionHealth)
		overall string
	}{
		{name: "healthy", mutate: func(*ProtectionHealth) {}, overall: "healthy"},
		{name: "notification not required", mutate: func(h *ProtectionHealth) {
			h.Notifications = "not_required"
			h.FullScreenIntent = "not_required"
		}, overall: "healthy"},
		{name: "vpn inactive", mutate: func(h *ProtectionHealth) {
			h.VPN = "inactive"
		}, overall: "degraded"},
		{name: "private dns opportunistic", mutate: func(h *ProtectionHealth) {
			h.PrivateDNS = "opportunistic"
		}, overall: "degraded"},
		{name: "private dns hostname", mutate: func(h *ProtectionHealth) {
			h.PrivateDNS = "hostname"
		}, overall: "degraded"},
		{name: "private dns unknown", mutate: func(h *ProtectionHealth) {
			h.PrivateDNS = "unknown"
		}, overall: "degraded"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			health := healthyProtection()
			tc.mutate(&health)
			if err := health.normalize(); err != nil {
				t.Fatal(err)
			}
			if health.Overall != tc.overall {
				t.Fatalf("expected %s, got %s", tc.overall, health.Overall)
			}
		})
	}
}

func TestProtectionHealthRejectsIncompletePayload(t *testing.T) {
	health := healthyProtection()
	health.DeviceAdmin = ""
	if err := health.normalize(); err == nil {
		t.Fatal("expected invalid incomplete health payload")
	}
}

func TestPersistProtectionHealthCreatesAndDeduplicatesAlert(t *testing.T) {
	old := db.Pool
	t.Cleanup(func() { db.Pool = old })
	deviceID := uuid.New()
	reportedAt := time.Now().UTC()
	health := healthyProtection()
	health.VPN = "inactive"
	if err := health.normalize(); err != nil {
		t.Fatal(err)
	}

	call := 0
	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, args ...any) pgx.Row {
			if !strings.Contains(sql, "ON CONFLICT (device_id, type)") {
				t.Fatalf("expected atomic protection alert insert, got %s", sql)
			}
			var stored ProtectionHealth
			if err := json.Unmarshal(args[0].([]byte), &stored); err != nil {
				t.Fatal(err)
			}
			if stored.Overall != "degraded" {
				t.Fatalf("expected normalized degraded health, got %s", stored.Overall)
			}
			call++
			if call == 1 {
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(*uuid.UUID) = args[3].(uuid.UUID)
					return nil
				}}
			}
			return &MockRow{ScanFunc: func(...any) error { return pgx.ErrNoRows }}
		},
	}

	first, err := persistProtectionHealth(context.Background(), deviceID, health, reportedAt)
	if err != nil || first.createdAlertID == nil {
		t.Fatalf("expected new protection alert, change=%+v err=%v", first, err)
	}
	second, err := persistProtectionHealth(context.Background(), deviceID, health, reportedAt)
	if err != nil || second.createdAlertID != nil {
		t.Fatalf("expected deduplicated protection alert, change=%+v err=%v", second, err)
	}
}

func TestPersistProtectionHealthAutoResolvesOnlyProtectionAlert(t *testing.T) {
	old := db.Pool
	t.Cleanup(func() { db.Pool = old })
	health := healthyProtection()
	if err := health.normalize(); err != nil {
		t.Fatal(err)
	}
	resolvedID := uuid.New()
	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			if !strings.Contains(sql, "type = 'protection_degraded'") {
				t.Fatalf("resolution must be limited to protection alerts: %s", sql)
			}
			return &MockRow{ScanFunc: func(dest ...any) error {
				*dest[0].(*uuid.UUID) = resolvedID
				return nil
			}}
		},
	}

	change, err := persistProtectionHealth(
		context.Background(), uuid.New(), health, time.Now().UTC(),
	)
	if err != nil {
		t.Fatal(err)
	}
	if change.resolvedAlertID == nil || *change.resolvedAlertID != resolvedID {
		t.Fatalf("expected resolved protection alert %s, got %+v", resolvedID, change)
	}
}

func TestProtectionHealthWebSocketCreateUpdateAndResolveEvents(t *testing.T) {
	oldPool := db.Pool
	oldHub := GlobalHub
	t.Cleanup(func() {
		db.Pool = oldPool
		GlobalHub = oldHub
	})

	teacherID := uuid.New()
	studentID := uuid.New()
	deviceID := uuid.New()
	alertID := uuid.New()
	reportedAt := time.Date(2026, time.July, 31, 9, 30, 0, 0, time.UTC)
	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			if strings.Contains(sql, "SELECT u.id, u.fcm_token") {
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(*uuid.UUID) = teacherID
					*dest[1].(**string) = nil
					return nil
				}}
			}
			if strings.Contains(sql, "SELECT created_by FROM users") {
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(*uuid.UUID) = teacherID
					return nil
				}}
			}
			t.Fatalf("unexpected teacher ownership query: %s", sql)
			return nil
		},
	}
	GlobalHub = NewHub()
	client := &Client{
		Hub:       GlobalHub,
		TeacherID: teacherID.String(),
		send:      make(chan []byte, 3),
	}
	GlobalHub.Register(client)

	health := healthyProtection()
	if err := health.normalize(); err != nil {
		t.Fatal(err)
	}
	BroadcastAlert(
		context.Background(), studentID, alertID, deviceID,
		protectionAlertType, protectionAlertScore, reportedAt,
	)
	broadcastDeviceHealth(context.Background(), studentID, deviceID, health, reportedAt)
	broadcastAlertResolved(
		context.Background(), studentID, deviceID, alertID, reportedAt,
	)

	var createdEvent map[string]any
	if err := json.Unmarshal(<-client.send, &createdEvent); err != nil {
		t.Fatal(err)
	}
	if createdEvent["type"] != "alert" {
		t.Fatalf("created event type = %v", createdEvent["type"])
	}
	createdData := createdEvent["data"].(map[string]any)
	if createdData["id"] != alertID.String() ||
		createdData["type"] != protectionAlertType {
		t.Fatalf("unexpected created event data: %#v", createdData)
	}

	var healthEvent map[string]any
	if err := json.Unmarshal(<-client.send, &healthEvent); err != nil {
		t.Fatal(err)
	}
	if healthEvent["type"] != "device_health" {
		t.Fatalf("health event type = %v", healthEvent["type"])
	}
	healthData := healthEvent["data"].(map[string]any)
	if healthData["device_id"] != deviceID.String() {
		t.Fatalf("health event device_id = %v", healthData["device_id"])
	}

	var resolvedEvent map[string]any
	if err := json.Unmarshal(<-client.send, &resolvedEvent); err != nil {
		t.Fatal(err)
	}
	if resolvedEvent["type"] != "alert_resolved" {
		t.Fatalf("resolved event type = %v", resolvedEvent["type"])
	}
	resolvedData := resolvedEvent["data"].(map[string]any)
	if resolvedData["id"] != alertID.String() ||
		resolvedData["type"] != protectionAlertType {
		t.Fatalf("unexpected resolved event data: %#v", resolvedData)
	}
}
