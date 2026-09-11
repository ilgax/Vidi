package api

import (
	"context"
	"encoding/json"

	"github.com/google/uuid"
)

// websocketMessageOwned is evaluated at delivery, after any queued transfer.
// The caller holds the same ownership gate used by teacher APIs and transfers.
func websocketMessageOwned(ctx context.Context, teacher uuid.UUID, message []byte) bool {
	var envelope struct {
		Type string                     `json:"type"`
		Data map[string]json.RawMessage `json:"data"`
	}
	if json.Unmarshal(message, &envelope) != nil {
		return false
	}
	var active bool
	var role string
	if err := dbForContext(ctx).QueryRow(ctx, "SELECT is_active,role FROM users WHERE id=$1", teacher).Scan(&active, &role); err != nil || !active {
		return false
	}
	if role != "teacher" && role != "dev" {
		return false
	}
	if envelope.Type == "student_transferred" {
		return true
	} // only transfer/student identifiers, no student payload
	if role == "dev" {
		return true
	}
	var device, student, incident string
	_ = json.Unmarshal(envelope.Data["device_id"], &device)
	_ = json.Unmarshal(envelope.Data["student_id"], &student)
	var allowed bool
	if device != "" {
		id, err := uuid.Parse(device)
		if err != nil {
			return false
		}
		err = dbForContext(ctx).QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM devices d JOIN users s ON s.id=d.student_id WHERE d.id=$1 AND s.created_by=$2)`, id, teacher).Scan(&allowed)
		return err == nil && allowed
	}
	if student != "" {
		id, err := uuid.Parse(student)
		if err != nil {
			return false
		}
		err = dbForContext(ctx).QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE id=$1 AND created_by=$2 AND role='student')`, id, teacher).Scan(&allowed)
		return err == nil && allowed
	}
	if envelope.Type == "incident_updated" {
		_ = json.Unmarshal(envelope.Data["id"], &incident)
		id, err := uuid.Parse(incident)
		if err != nil {
			return false
		}
		err = dbForContext(ctx).QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM incidents i WHERE i.id=$1 AND i.audience IN ('teacher','both') AND (
            EXISTS(SELECT 1 FROM users s WHERE s.id=i.student_id AND s.created_by=$2) OR
            EXISTS(SELECT 1 FROM incident_affected a JOIN users s ON s.id=a.student_id WHERE a.incident_id=i.id AND s.created_by=$2)))`, id, teacher).Scan(&allowed)
		return err == nil && allowed
	}
	return false
}

// ReconcileStudentTransfers consumes durable Admin receipts after commit. Policy
// pulls use current ownership immediately; these notifications accelerate UI/DNS.
func ReconcileStudentTransfers(ctx context.Context) error {
	return withDBTransaction(ctx, func(tx sqlExecutor) error {
		rows, err := tx.Query(ctx, `SELECT id,student_id,source_id,destination_id FROM student_transfers WHERE reconciled_at IS NULL ORDER BY created_at LIMIT 50 FOR UPDATE SKIP LOCKED`)
		if err != nil {
			return err
		}
		type transfer struct{ id, student, source, destination uuid.UUID }
		transfers := []transfer{}
		for rows.Next() {
			var item transfer
			if err = rows.Scan(&item.id, &item.student, &item.source, &item.destination); err != nil {
				rows.Close()
				return err
			}
			transfers = append(transfers, item)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		for _, item := range transfers {
			// Duplicate refresh notifications after a crash are harmless. This
			// receipt does not claim devices have received the refreshed policy.
			payload := MustMarshal(map[string]any{"type": "student_transferred", "data": map[string]any{"student_id": item.student, "transfer_id": item.id}})
			GlobalHub.Broadcast(item.source.String(), payload)
			GlobalHub.Broadcast(item.destination.String(), payload)
			if _, err = tx.Exec(ctx, "SELECT pg_notify($1,$2)", dnsPolicyNotifyChannel, "changed"); err != nil {
				return err
			}
			if _, err = tx.Exec(ctx, "UPDATE student_transfers SET reconciled_at=now() WHERE id=$1", item.id); err != nil {
				return err
			}
		}
		return nil
	})
}
