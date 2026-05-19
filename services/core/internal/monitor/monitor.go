package monitor

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"time"

	"core/internal/api"
	"core/internal/db"

	"github.com/google/uuid"
)

var (
	adminApiUrl   = envOr("ADMIN_API_URL", "http://admin:8000")
	nanomdmApiUrl = envOr("NANOMDM_API_URL", "http://nanomdm:9000")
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

func Start() {
	slog.Info("monitor service starting (1-min scan)")
	go func() {
		ticker := time.NewTicker(1 * time.Minute)
		for range ticker.C {
			runMonitorTask()
		}
	}()
}

func runMonitorTask() {
	ctx := context.Background()

	rows, err := db.Pool.Query(ctx,
		"SELECT id, udid, platform, last_checkin, push_token, student_id FROM devices WHERE status != 'removed'",
	)
	if err != nil {
		slog.Error("monitor: fetch devices failed", "err", err)
		return
	}
	defer rows.Close()

	now := time.Now()
	var i int

	for rows.Next() {
		i++

		var id, udid, studentID uuid.UUID
		var platform string
		var lastCheckin *time.Time
		var pushToken *string

		if err := rows.Scan(&id, &udid, &platform, &lastCheckin, &pushToken, &studentID); err != nil {
			continue
		}

		// 1. Check removal (timeout since last checkin)
		if lastCheckin != nil {
			if removed, _ := api.CheckRemoval(ctx, id); removed {
				slog.Debug("monitor: device removed", "device_id", id)
				continue
			}
		}

		// 2. Poke silent devices
		if lastCheckin != nil && now.Sub(*lastCheckin) > pokeThreshold {
			_ = pokeDevice(udid.String(), platform, pushToken)
		}

		// 3. Score checkin (DNS silence detection during active hours)
		if _, err := api.ScoreCheckin(ctx, id, studentID, nil); err != nil {
			slog.Error("monitor: score checkin failed", "device_id", id, "err", err)
		}

		// 4. Batch cooldown to avoid DB spike
		if i%batchSize == 0 {
			time.Sleep(1 * time.Second)
		}
	}

	if err := rows.Err(); err != nil {
		slog.Error("monitor: rows iteration error", "err", err)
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
	req, err := http.NewRequest(http.MethodPut, nanomdmApiUrl+"/v1/push/"+udid, nil)
	if err != nil {
		return err
	}
	if nanomdmApiKey != "" {
		req.SetBasicAuth("nanomdm", nanomdmApiKey)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		slog.Debug("poke: ios failed", "udid", udid, "err", err)
		return err
	}
	_ = resp.Body.Close()
	return nil
}

func pokeAndroid(pushToken string) error {
	body := map[string]interface{}{
		"token": pushToken,
		"data":  map[string]string{"action": "checkin"},
	}
	b, _ := json.Marshal(body)

	resp, err := http.Post(adminApiUrl+"/internal/fcm", "application/json", bytes.NewReader(b))
	if err != nil {
		slog.Debug("poke: android fcm forward failed", "err", err)
		return err
	}
	_ = resp.Body.Close()
	return nil
}
