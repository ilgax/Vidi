package monitor

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"time"

	"core/internal/api"
	"core/internal/db"
	"core/internal/fcm"

	"github.com/google/uuid"
)

var (
	nanomdmApiUrl = envOr("NANOMDM_API_URL", "http://mdm:9000")
	nanomdmApiKey = os.Getenv("NANOMDM_API_KEY")

	pokeThreshold = 10 * time.Minute
	batchSize     = 50
)

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func Start(ctx context.Context) {
	slog.Info("monitor service starting (1-min scan, hourly cleanup)")
	api.SafeGo(func() {
		monitorTicker := time.NewTicker(1 * time.Minute)
		cleanupTicker := time.NewTicker(1 * time.Hour)
		defer monitorTicker.Stop()
		defer cleanupTicker.Stop()
		for {
			select {
			case <-monitorTicker.C:
				runMonitorTask(ctx)
			case now := <-cleanupTicker.C:
				if err := api.CleanupScreenTime(ctx, now.UTC()); err != nil {
					slog.Error("monitor: screen-time cleanup failed", "err", err)
				}
				if err := api.CleanupUserSwitchEvents(ctx, now.UTC()); err != nil {
					slog.Error("monitor: user-switch cleanup failed", "err", err)
				}
				if err := api.CleanupBrowsingActivities(ctx, now.UTC()); err != nil {
					slog.Error("monitor: browsing-activity cleanup failed", "err", err)
				}
				if err := api.CleanupMediaActivities(ctx, now.UTC()); err != nil {
					slog.Error("monitor: media-activity cleanup failed", "err", err)
				}
				if err := api.CleanupBlackbox(ctx, now.UTC()); err != nil {
					slog.Error("monitor: blackbox cleanup failed", "err", err)
				}
				if err := api.CleanupAppHistory(ctx, now.UTC()); err != nil {
					slog.Error("monitor: app-history cleanup failed", "err", err)
				}
			case <-ctx.Done():
				slog.Info("monitor service stopping")
				return
			}
		}
	})
}

type deviceRow struct {
	id                    uuid.UUID
	udid                  string
	platform              string
	lastManagementCheckin *time.Time
	enrolledAt            time.Time
	pushToken             *string
	studentID             uuid.UUID
}

func runMonitorTask(ctx context.Context) {
	if on, _ := api.IsMaintenanceMode(ctx); on {
		return
	}

	rows, err := db.Pool.Query(ctx,
		"SELECT id, udid, platform, last_management_checkin, enrolled_at, push_token, student_id FROM devices WHERE removed_at IS NULL",
	)
	if err != nil {
		slog.Error("monitor: fetch devices failed", "err", err)
		return
	}

	// Load all devices into memory first, then close the cursor immediately.
	// This frees the DB connection before we make any HTTP calls or nested
	// DB queries, preventing connection pool starvation.
	var devices []deviceRow
	for rows.Next() {
		var d deviceRow
		if err := rows.Scan(&d.id, &d.udid, &d.platform, &d.lastManagementCheckin, &d.enrolledAt, &d.pushToken, &d.studentID); err != nil {
			continue
		}
		devices = append(devices, d)
	}
	if err := rows.Err(); err != nil {
		slog.Error("monitor: rows iteration error", "err", err)
	}
	rows.Close() // release connection back to pool before processing

	now := time.Now()
	for i, d := range devices {
		ctxTimeout, cancel := context.WithTimeout(ctx, 5*time.Second)

		// 1. Management offline signal, using the SAME canonical calculation
		// as teacher serialization (last_management_checkin, else enrolled_at,
		// vs DEVICE_OFFLINE_HOURS). Timeouts never remove a device; a stale
		// management contact produces the independent offline alert
		// (idempotent) and the dashboard displays the offline state.
		if api.ManagementOffline(now, d.lastManagementCheckin, d.enrolledAt) {
		} else {
			api.ResolveOfflineAlert(ctxTimeout, d.id, d.studentID)
		}

		// 2. Poke devices without recent management contact
		if d.lastManagementCheckin != nil && now.Sub(*d.lastManagementCheckin) > pokeThreshold {
			_ = pokeDevice(d.udid, d.platform, d.pushToken)
		}

		// 3. Score checkin (DNS silence detection during active hours)
		cancel()

		// 4. Batch cooldown to avoid DB spike
		if (i+1)%batchSize == 0 {
			time.Sleep(1 * time.Second)
		}
	}
}

func pokeDevice(udid, platform string, pushToken *string) error {
	switch platform {
	case "ios":
		return pokeIOS(udid)
	case "android":
		if pushToken != nil && *pushToken != "" {
			return pokeAndroid(*pushToken)
		}
	}
	return nil
}

func pokeIOS(udid string) error {
	req, err := http.NewRequest(http.MethodGet, nanomdmApiUrl+"/v1/push/"+url.PathEscape(udid), nil)
	if err != nil {
		return err
	}
	if nanomdmApiKey != "" {
		req.SetBasicAuth("nanomdm", nanomdmApiKey)
	}
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		slog.Debug("poke: ios failed", "udid", udid, "err", err)
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, 8*1024))
	if readErr != nil {
		return fmt.Errorf("read NanoMDM push response: %w", readErr)
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		slog.Warn("poke: ios rejected", "udid", udid, "status", resp.Status, "response_bytes", len(body))
		return fmt.Errorf("NanoMDM push returned %s", resp.Status)
	}
	slog.Debug("poke: ios accepted", "udid", udid, "status", resp.Status)
	return nil
}

func pokeAndroid(pushToken string) error {
	fcm.SendSilent(context.Background(), pushToken, map[string]string{"action": "checkin"})
	return nil
}
