package api

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// One LISTEN connection bridges committed metadata milestones into the existing
// browser hub. A disconnect drops hints only; scoped status reads are authoritative.
func StartDeviceOperationNotifications(ctx context.Context) {
	SafeGo(func() {
		delay := time.Second
		for ctx.Err() == nil {
			operationNotificationSession(ctx)
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
			if delay < 30*time.Second {
				delay *= 2
				if delay > 30*time.Second {
					delay = 30 * time.Second
				}
			}
		}
	})
}
func operationNotificationSession(ctx context.Context) {
	dsn := strings.Replace(os.Getenv("DATABASE_URL"), "postgresql+asyncpg://", "postgres://", 1)
	config, err := pgx.ParseConfig(dsn)
	if err != nil {
		return
	}
	config.RuntimeParams["application_name"] = "vidi-operation-hints"
	attempt, cancel := context.WithTimeout(ctx, 5*time.Second)
	conn, err := pgx.ConnectConfig(attempt, config)
	cancel()
	if err != nil {
		return
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = conn.Close(cleanup)
	}()
	if _, err = conn.Exec(ctx, `LISTEN vidi_device_operation`); err != nil {
		return
	}
	for ctx.Err() == nil {
		message, err := conn.WaitForNotification(ctx)
		if err != nil {
			return
		}
		if len(message.Payload) > 1024 {
			continue
		}
		var hint struct {
			OperationID string    `json:"operation_id"`
			DeviceID    uuid.UUID `json:"device_id"`
			Version     int64     `json:"version"`
		}
		if json.Unmarshal([]byte(message.Payload), &hint) != nil || !publicOperationID.MatchString(hint.OperationID) || hint.Version < 1 {
			continue
		}
		attempt, cancel := context.WithTimeout(ctx, 5*time.Second)
		rows, err := dbForContext(attempt).Query(attempt, `SELECT created_by FROM users WHERE id=(SELECT student_id FROM devices WHERE id=$1) AND created_by IS NOT NULL UNION SELECT id FROM users WHERE role='dev' AND is_active`, hint.DeviceID)
		var recipients []string
		if err == nil {
			for rows.Next() {
				var id uuid.UUID
				if rows.Scan(&id) != nil {
					break
				}
				recipients = append(recipients, id.String())
			}
			if rows.Err() != nil {
				recipients = nil
			}
			rows.Close()
		}
		cancel()
		payload := MustMarshal(map[string]any{"type": "operation_updated", "data": hint})
		for _, recipient := range recipients {
			GlobalHub.Broadcast(recipient, payload)
		}
	}
}
