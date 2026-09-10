package api

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"core/internal/db"
)

func HandleHealth(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	if err := db.Pool.Ping(ctx); err != nil {
		slog.Error("health: db ping failed", "err", err)
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte("db unreachable"))
		return
	}
	if err := db.CheckRequiredSchema(ctx); err != nil {
		slog.Error("health: application schema is not ready", "err", err)
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte("application schema unavailable"))
		return
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok"))
}
