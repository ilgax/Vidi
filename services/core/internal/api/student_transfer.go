package api

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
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
	if !wsKnownEvent(envelope.Type) {
		return false
	}
	if envelope.Type == "student_transferred" {
		var studentID, transferID uuid.UUID
		if len(envelope.Data) != 2 || json.Unmarshal(envelope.Data["student_id"], &studentID) != nil || json.Unmarshal(envelope.Data["transfer_id"], &transferID) != nil || studentID == uuid.Nil || transferID == uuid.Nil {
			return false
		}
		return true
	} // only transfer/student identifiers, no student payload
	if role == "dev" {
		return true
	}
	var device, student, incident string
	_ = json.Unmarshal(envelope.Data["device_id"], &device)
	_ = json.Unmarshal(envelope.Data["student_id"], &student)
	var allowed bool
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

	return false
}

// ReconcileStudentTransfers consumes durable Admin receipts after commit. Policy
// pulls use current ownership immediately; these notifications accelerate UI/DNS.
func ReconcileStudentTransfers(ctx context.Context) error {
	for range 50 {
		var id, student, source, destination uuid.UUID
		found := false
		// Keep device locks to one student's receipt per transaction. Replicas
		// may claim successive transfers in a different order with SKIP LOCKED.
		err := incidentTransaction(ctx, func(ctx context.Context, tx sqlExecutor) error {
			err := tx.QueryRow(ctx, `SELECT id,student_id,source_id,destination_id FROM student_transfers WHERE reconciled_at IS NULL ORDER BY created_at,id LIMIT 1 FOR UPDATE SKIP LOCKED`).Scan(&id, &student, &source, &destination)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			if err != nil {
				return err
			}
			found = true
			if err = reconcileTransferredAccessIncidents(ctx, tx, student); err != nil {
				return err
			}
			if _, err = tx.Exec(ctx, "SELECT pg_notify($1,$2)", dnsPolicyNotifyChannel, "changed"); err != nil {
				return err
			}
			_, err = tx.Exec(ctx, "UPDATE student_transfers SET reconciled_at=now() WHERE id=$1", id)
			return err
		})
		if err != nil || !found {
			return err
		}
		// The receipt and incident lifecycle commit together. A crash before
		// commit retries both; a later transfer still refreshes current ownership.
		payload := MustMarshal(map[string]any{"type": "student_transferred", "data": map[string]any{"student_id": student, "transfer_id": id}})
		GlobalHub.Broadcast(source.String(), payload)
		GlobalHub.Broadcast(destination.String(), payload)
	}
	return nil
}

func reconcileTransferredAccessIncidents(ctx context.Context, tx sqlExecutor, student uuid.UUID) error {
	// Match app-access mutations and removal: lock devices before requests and
	// incident lifecycle locks. A newer transfer can have changed the owner
	// again, so reconcile terminal requests by student, not receipt destination.
	rows, err := tx.Query(ctx, `SELECT id FROM devices WHERE student_id=$1 ORDER BY id FOR UPDATE`, student)
	if err != nil {
		return err
	}
	var devices []uuid.UUID
	for rows.Next() {
		var device uuid.UUID
		if err = rows.Scan(&device); err != nil {
			rows.Close()
			return err
		}
		devices = append(devices, device)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, device := range devices {
		rows, err := tx.Query(ctx, `SELECT r.id FROM app_access_requests r JOIN incidents i ON i.id=r.incident_id
 WHERE r.student_id=$1 AND r.device_id=$2 AND r.status='cancelled' AND i.resolved_at IS NULL ORDER BY r.id`, student, device)
		if err != nil {
			return err
		}
		var requests []uuid.UUID
		for rows.Next() {
			var request uuid.UUID
			if err = rows.Scan(&request); err != nil {
				rows.Close()
				return err
			}
			requests = append(requests, request)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		for _, request := range requests {
			if _, err = ObserveIncident(ctx, IncidentObservation{Type: "app_access_request", Key: request.String(), StudentID: &student, DeviceID: &device, At: time.Now().UTC(), Healthy: true, Details: map[string]any{"request_id": request.String()}}); err != nil {
				return err
			}
		}
	}
	return nil
}
