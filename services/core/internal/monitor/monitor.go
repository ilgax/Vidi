package monitor

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"time"

	"vidi-core/internal/db"

	"github.com/google/uuid"
)

var (
	nanomdmApiUrl = envOr("NANOMDM_API_URL", "http://nanomdm:9000")
	nanomdmApiKey = os.Getenv("NANOMDM_API_KEY")
)

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func Start() {
	go func() {
		ticker := time.NewTicker(1 * time.Minute)
		for range ticker.C {
			runMonitorTask()
		}
	}()
}

func runMonitorTask() {
	slog.Info("running monitor task")

	// 1. Get all active devices
	rows, err := db.Pool.Query(context.Background(),
		"SELECT id, udid, platform, last_checkin, push_token FROM devices WHERE status != 'removed'",
	)
	if err != nil {
		slog.Error("monitor: fetch devices failed", "err", err)
		return
	}
	defer rows.Close()

	now := time.Now()
	pokeThreshold := 10 * time.Minute

	for rows.Next() {
		var id, udid uuid.UUID
		var platform string
		var lastCheckin *time.Time
		var pushToken *string

		if err := rows.Scan(&id, &udid, &platform, &lastCheckin, &pushToken); err != nil {
			continue
		}

		// A. Check for removal / silence (handled by vidi-admin for complex scoring)
		// But we can poke here if silent for a while
		if lastCheckin != nil && now.Sub(*lastCheckin) > pokeThreshold {
			_ = pokeDevice(udid.String(), platform, pushToken)
		}
	}

	if err := rows.Err(); err != nil {
		slog.Error("monitor: rows iteration error", "err", err)
	}
}

func pokeDevice(udid, platform string, pushToken *string) error {
	if platform == "ios" {
		req, err := http.NewRequest(http.MethodPut, nanomdmApiUrl+"/v1/push/"+udid, nil)
		if err != nil {
			return err
		}
		if nanomdmApiKey != "" {
			req.SetBasicAuth("nanomdm", nanomdmApiKey)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			slog.Error("poke: ios failed", "udid", udid, "err", err)
			return err
		}
		_ = resp.Body.Close()
		slog.Debug("poked ios device", "udid", udid)
	} else if platform == "android" && pushToken != nil {
		// Forward FCM poke to vidi-admin (Python) since it has the firebase-admin SDK
		// Or we could implement FCM in Go later. For v1, let's keep it simple.
	}
	return nil
}
