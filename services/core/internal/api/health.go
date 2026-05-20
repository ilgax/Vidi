package api

import (
	"context"
	"log/slog"
	"net/http"

	"core/internal/db"
)

func HandleHealth(w http.ResponseWriter, _ *http.Request) {
	if err := db.Pool.Ping(context.TODO()); err != nil {
		slog.Error("health: db ping failed", "err", err)
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte("db unreachable"))
		return
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok"))
}
