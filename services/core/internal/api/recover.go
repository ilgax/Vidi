package api

import (
	"log/slog"
	"runtime/debug"
	"time"

	"github.com/getsentry/sentry-go"
)

func SafeGo(fn func()) {
	go func() {
		defer func() {
			if r := recover(); r != nil {
				slog.Error("goroutine panic recovered",
					"panic", r,
					"stack", string(debug.Stack()),
				)
				sentry.CurrentHub().Recover(r)
				sentry.Flush(2 * time.Second)
			}
		}()
		fn()
	}()
}
