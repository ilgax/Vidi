package fcm

import (
	"context"
	"log/slog"
	"os"
	"sync"

	firebase "firebase.google.com/go"
	"firebase.google.com/go/messaging"
	"golang.org/x/oauth2/google"
	"google.golang.org/api/option"
)

var (
	msgClient *messaging.Client
	initOnce  sync.Once
)

func loadCredentials() ([]byte, bool) {
	if jsonStr := os.Getenv("FCM_CREDENTIALS_JSON"); jsonStr != "" {
		return []byte(jsonStr), true
	}
	if path := os.Getenv("FCM_CREDENTIALS_PATH"); path != "" {
		data, err := os.ReadFile(path)
		if err == nil {
			return data, true
		}
		slog.Warn("fcm: failed to read credentials file", "path", path, "err", err)
	}
	return nil, false
}

func ensureClient() *messaging.Client {
	initOnce.Do(func() {
		credBytes, ok := loadCredentials()
		if !ok {
			slog.Info("fcm: credentials not configured — push notifications disabled")
			return
		}

		ctx := context.Background()
		config, err := google.JWTConfigFromJSON(credBytes,
			"https://www.googleapis.com/auth/firebase.messaging",
		)
		if err != nil {
			slog.Error("fcm: failed to parse credentials", "err", err)
			return
		}
		app, err := firebase.NewApp(ctx, nil, option.WithTokenSource(config.TokenSource(ctx)))
		if err != nil {
			slog.Error("fcm: failed to create Firebase app", "err", err)
			return
		}

		client, err := app.Messaging(ctx)
		if err != nil {
			slog.Error("fcm: failed to create messaging client", "err", err)
			return
		}

		msgClient = client
		slog.Info("fcm: Firebase messaging initialized")
	})
	return msgClient
}

func SendPush(ctx context.Context, token, title, body string) {
	c := ensureClient()
	if c == nil {
		return
	}

	msg := &messaging.Message{
		Notification: &messaging.Notification{
			Title: title,
			Body:  body,
		},
		Token: token,
	}

	resp, err := c.Send(ctx, msg)
	if err != nil {
		slog.Debug("fcm: push failed", "token_suffix", tokenSuffix(token), "err", err)
		return
	}
	slog.Debug("fcm: push sent", "message_id", resp)
}

func SendSilent(ctx context.Context, token string, data map[string]string) {
	c := ensureClient()
	if c == nil {
		return
	}

	msg := &messaging.Message{
		Data:  data,
		Token: token,
	}

	resp, err := c.Send(ctx, msg)
	if err != nil {
		slog.Debug("fcm: silent push failed", "token_suffix", tokenSuffix(token), "err", err)
		return
	}
	slog.Debug("fcm: silent push sent", "message_id", resp)
}

// tokenSuffix returns the last 6 chars of a token for logging, or a safe
// fallback for short/empty tokens to avoid slice panics.
func tokenSuffix(token string) string {
	if len(token) < 6 {
		return "<short>"
	}
	return token[len(token)-6:]
}
