package api

import (
	"context"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/google/uuid"
)

const overviewUsageFreshness = 5 * time.Minute

// Enrollment and ownership are checked again under a row lock before creating
// work. Offline devices remain enrolled and can reconcile on their next heartbeat.
const overviewUsageDevices = ` FROM devices d JOIN users u ON u.id = d.student_id
 WHERE d.platform = 'android' AND d.removed_at IS NULL
 AND u.role = 'student' AND u.is_active AND u.created_by = $1`

type overviewUsageDelivery struct {
	token   string
	request screenTimeRequestState
}

func HandleTeacherRefreshOverviewUsage(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Idempotency-Key") != "" {
		handleIdempotentOverviewUsage(w, r)
		return
	}
	teacher := teacherFromCtx(r.Context())
	rows, err := dbForContext(r.Context()).Query(r.Context(), "SELECT d.id"+overviewUsageDevices, teacher.ID)
	if err != nil {
		http.Error(w, "usage refresh unavailable", http.StatusServiceUnavailable)
		return
	}
	var devices []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err = rows.Scan(&id); err != nil {
			break
		}
		devices = append(devices, id)
	}
	rows.Close()
	if err != nil || rows.Err() != nil {
		http.Error(w, "usage refresh unavailable", http.StatusServiceUnavailable)
		return
	}
	now := time.Now().UTC()
	deliveries := make([]overviewUsageDelivery, 0)
	pending, failed := 0, 0
	for _, deviceID := range devices {
		delivery, waiting, err := prepareOverviewUsageRefresh(r.Context(), teacher.ID, deviceID, now)
		if err != nil {
			failed++
			slog.Warn("overview usage refresh failed", "teacher_id", teacher.ID, "device_id", deviceID, "err", err)
			continue
		}
		if waiting {
			pending++
		}
		if delivery != nil {
			deliveries = append(deliveries, *delivery)
		}
	}
	// Durable requests are already committed. Push delivery never holds up cached
	// dashboard reads or this response; heartbeat reconciliation is the fallback.
	if len(deliveries) > 0 {
		go deliverOverviewUsageRefreshes(deliveries)
	}
	slog.Info("overview usage refresh", "teacher_id", teacher.ID, "requested", len(deliveries), "pending", pending, "failed", failed)
	writeJSON(w, http.StatusAccepted, map[string]any{"requested": len(deliveries), "pending": pending, "failed": failed})
}

func prepareOverviewUsageRefresh(ctx context.Context, teacherID, deviceID uuid.UUID, now time.Time) (*overviewUsageDelivery, bool, error) {
	var delivery *overviewUsageDelivery
	pending := false
	err := withDBTransaction(ctx, func(executor sqlExecutor) error {
		var token *string
		err := executor.QueryRow(ctx, "SELECT d.push_token"+overviewUsageDevices+" AND d.id = $2 FOR UPDATE OF d, u", teacherID, deviceID).Scan(&token)
		if isNoRows(err) {
			return nil
		}
		if err != nil {
			return err
		}
		var captured, requested *time.Time
		if err := executor.QueryRow(ctx, `SELECT
   max(captured_at) FILTER (WHERE status = 'completed' AND total_foreground_ms IS NOT NULL),
   max(requested_at),
   COALESCE(bool_or(status = 'pending' AND expires_at > $2), false)
   FROM screen_time_requests WHERE device_id = $1`, deviceID, now).Scan(&captured, &requested, &pending); err != nil {
			return err
		}
		// Use the immutable collection boundary, not upload arrival time: a delayed
		// upload must not make old usage look fresh. Failed attempts also throttle.
		if captured != nil && !captured.Before(now.Add(-overviewUsageFreshness)) {
			return nil
		}
		if pending || requested != nil && !requested.Before(now.Add(-overviewUsageFreshness)) {
			return nil
		}
		if _, err := executor.Exec(ctx, `UPDATE screen_time_requests SET status = 'expired', failure_code = 'expired'
   WHERE device_id = $1 AND status = 'pending' AND expires_at <= $2`, deviceID, now); err != nil {
			return err
		}
		start, end := schoolDayRange(now)
		request := screenTimeRequestState{ID: uuid.New(), DeviceID: deviceID, RequestedBy: teacherID,
			Status: "pending", RequestedAt: now, ExpiresAt: now.Add(screenTimeRequestTTL), RangeStart: start, RangeEnd: end}
		inserted, err := executor.Exec(ctx, `INSERT INTO screen_time_requests
   (id, device_id, requested_by, status, requested_at, expires_at, range_start, range_end)
   VALUES ($1, $2, $3, 'pending', $4, $5, $6, $7)
   ON CONFLICT (device_id) WHERE status = 'pending' DO NOTHING`,
			request.ID, deviceID, teacherID, now, request.ExpiresAt, start, end)
		if err != nil {
			return err
		}
		pending = true
		if inserted.RowsAffected() > 0 {
			delivery = &overviewUsageDelivery{request: request}
			if token != nil {
				delivery.token = *token
			}
		}
		return nil
	})
	return delivery, pending, err
}

func deliverOverviewUsageRefreshes(deliveries []overviewUsageDelivery) {
	// Bound parallel FCM calls. Missing tokens/configuration still leave durable
	// requests available to the existing authenticated heartbeat path.
	jobs := make(chan overviewUsageDelivery)
	var workers sync.WaitGroup
	for i := 0; i < min(4, len(deliveries)); i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for delivery := range jobs {
				if delivery.token == "" || !firebaseCommandReady() {
					continue
				}
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				err := sendScreenTimeRequestCommand(ctx, delivery.token, delivery.request)
				cancel()
				if err != nil {
					slog.Warn("overview usage push failed", "device_id", delivery.request.DeviceID, "request_id", delivery.request.ID, "err", err)
				}
			}
		}()
	}
	for _, delivery := range deliveries {
		jobs <- delivery
	}
	close(jobs)
	workers.Wait()
}
