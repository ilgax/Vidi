package main

import (
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5/middleware"
)

// vidiRequestLogger keeps the useful request fields from chi's logger while
// avoiding raw capability tokens and query strings in Core's request log.
func vidiRequestLogger(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		wrapped := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
		next.ServeHTTP(wrapped, r)

		status := wrapped.Status()
		if status == 0 {
			status = http.StatusOK
		}
		slog.Info("http request",
			"method", r.Method,
			"path", sanitizeRequestPath(r.URL.Path),
			"status", status,
			"bytes", wrapped.BytesWritten(),
			"duration_ms", time.Since(started).Milliseconds(),
			"request_id", middleware.GetReqID(r.Context()),
		)
	})
}

func sanitizeRequestPath(path string) string {
	// The enrollment profile path segment is the enrollment token itself.
	const profilePrefix = "/api/mdm/profile/"
	if strings.HasPrefix(path, profilePrefix) {
		return profilePrefix + "<redacted>"
	}
	const prefix = "/fix-issue/"
	if !strings.HasPrefix(path, prefix) {
		return path
	}

	rest := strings.TrimPrefix(path, prefix)
	if rest == "" || rest == "api" || strings.HasPrefix(rest, "api/") || rest == "static" || strings.HasPrefix(rest, "static/") {
		return path
	}
	if slash := strings.IndexByte(rest, '/'); slash >= 0 {
		return prefix + "<redacted>" + rest[slash:]
	}
	return prefix + "<redacted>"
}
