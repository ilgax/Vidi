package fcm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	firebase "firebase.google.com/go"
	"firebase.google.com/go/messaging"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
	"google.golang.org/api/option"
)

var (
	msgClient *messaging.Client
	initOnce  sync.Once
)

var (
	ErrCommandTokenMissing  = errors.New("fcm command token is missing")
	ErrMessagingUnavailable = errors.New("firebase messaging is unavailable")
)

var sendCommandMessage = func(ctx context.Context, msg *messaging.Message) (string, error) {
	c := ensureClient()
	if c == nil {
		return "", ErrMessagingUnavailable
	}
	return c.Send(ctx, msg)
}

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

func firebaseConfigFromCredentials(credBytes []byte) (*firebase.Config, error) {
	var metadata struct {
		ProjectID string `json:"project_id"`
	}
	if err := json.Unmarshal(credBytes, &metadata); err != nil {
		return nil, fmt.Errorf("parse Firebase credentials metadata: %w", err)
	}
	projectID := strings.TrimSpace(metadata.ProjectID)
	if projectID == "" {
		return nil, errors.New("firebase credentials are missing project_id")
	}
	return &firebase.Config{ProjectID: projectID}, nil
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
		firebaseConfig, err := firebaseConfigFromCredentials(credBytes)
		if err != nil {
			slog.Error("fcm: failed to configure Firebase project", "err", err)
			return
		}
		app, err := firebase.NewApp(
			ctx,
			firebaseConfig,
			option.WithHTTPClient(&http.Client{Transport: incidentEvidenceTransport{base: &oauth2.Transport{Source: config.TokenSource(ctx), Base: http.DefaultTransport}}}),
		)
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

// Ready reports whether Firebase messaging can accept Android commands.
func Ready() bool {
	return ensureClient() != nil
}

// SendPushWithData sends a visible notification while carrying a small,
// non-secret routing payload. Dashboard clients use recipient_user_id to
// discard a delayed foreground message after an account switch.
func SendPushWithData(ctx context.Context, token, title, body string, data map[string]string) {
	c := ensureClient()
	if c == nil {
		return
	}

	msg := &messaging.Message{
		Notification: &messaging.Notification{
			Title: title,
			Body:  body,
		},
		Data:  data,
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

// SendIncidentPush returns provider errors to the durable incident outbox.
func SendIncidentPush(ctx context.Context, token, title, body string, data map[string]string, tag string) error {
	c := ensureClient()
	if c == nil {
		return ErrMessagingUnavailable
	}
	evidence := &incidentTokenEvidence{}
	ctx = context.WithValue(ctx, incidentEvidenceKey{}, evidence)
	message := &messaging.Message{
		Token: token, Data: data,
		Notification: &messaging.Notification{Title: title, Body: body},
		Webpush:      &messaging.WebpushConfig{Notification: &messaging.WebpushNotification{Tag: tag}},
	}
	if data["incident_type"] == "app_access_request" {
		message.Webpush.Headers = map[string]string{"Urgency": "high"}
		message.Webpush.Notification.RequireInteraction = true
		message.Android = &messaging.AndroidConfig{Priority: "high"}
	}
	_, err := c.Send(ctx, message)
	// v3 maps generic NOT_FOUND and explicit UNREGISTERED to the same helper.
	// Only a token-specific FcmError establishes that this registration is unusable.
	if messaging.IsRegistrationTokenNotRegistered(err) && !evidence.unregistered {
		return &incidentClassifiedError{kind: IncidentProviderConfiguration, err: err}
	}
	return err
}

func commandMessage(token string, data map[string]string) *messaging.Message {
	commandData := make(map[string]string, len(data))
	for key, value := range data {
		commandData[key] = value
	}
	return &messaging.Message{
		Data:  commandData,
		Token: token,
		Android: &messaging.AndroidConfig{
			Priority: "high",
		},
	}
}

// SendCommand synchronously delivers a high-priority Android command and
// reports Firebase's real result to the caller.
func SendCommand(ctx context.Context, token string, data map[string]string) error {
	if token == "" {
		return ErrCommandTokenMissing
	}
	resp, err := sendCommandMessage(ctx, commandMessage(token, data))
	if err != nil {
		return fmt.Errorf("send Firebase command: %w", err)
	}
	slog.Info("fcm: command sent", "message_id", resp)
	return nil
}

// SendCheckinNudge does not claim a high-priority FGS exemption or carry commands.
func SendCheckinNudge(ctx context.Context, token string) error {
	if token == "" {
		return ErrCommandTokenMissing
	}
	message := commandMessage(token, map[string]string{"action": "checkin"})
	message.Android.Priority = "normal"
	ttl := 5 * time.Minute
	message.Android.TTL = &ttl
	_, err := sendCommandMessage(ctx, message)
	return err
}

// SendDNSRetryNudge is reserved for an explicit teacher DNS retry request.
// The marker contains no request ID or command; Android fetches the durable
// request through the authenticated check-in. Push delivery never counts as
// recovery.
func SendDNSRetryNudge(ctx context.Context, token string) error {
	if token == "" {
		return ErrCommandTokenMissing
	}
	message := commandMessage(token, map[string]string{"action": "dns_retry_checkin"})
	ttl := 5 * time.Minute
	message.Android.TTL = &ttl
	message.Android.CollapseKey = "dns_retry_checkin"
	_, err := sendCommandMessage(ctx, message)
	return err
}

// SendVPNRecoveryNudge is reserved for an explicit teacher request. The marker
// contains no request ID or command. Android renders a local notification and
// fetches authenticated state before using the delivered high-priority window.
// Clients that cannot display the notification retain ordinary check-in delivery.
func SendVPNRecoveryNudge(ctx context.Context, token string, notificationVisible bool) error {
	if !notificationVisible {
		return SendCheckinNudge(ctx, token)
	}
	if token == "" {
		return ErrCommandTokenMissing
	}
	message := commandMessage(token, map[string]string{"action": "vpn_recovery_checkin"})
	ttl := 5 * time.Minute
	message.Android.TTL = &ttl
	message.Android.CollapseKey = "vpn_recovery_checkin"
	_, err := sendCommandMessage(ctx, message)
	return err
}

// tokenSuffix returns the last 6 chars of a token for logging, or a safe
// fallback for short/empty tokens to avoid slice panics.
func tokenSuffix(token string) string {
	if len(token) < 6 {
		return "<short>"
	}
	return token[len(token)-6:]
}
