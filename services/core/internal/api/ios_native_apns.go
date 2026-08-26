package api

import (
	"context"
	"crypto/ecdsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"core/internal/db"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

const (
	nativeAPNSPollInterval = 30 * time.Second
	nativeAPNSRetryDelay   = 2 * time.Minute
)

type nativeAPNSConfig struct {
	KeyID      string
	TeamID     string
	BundleID   string
	PrivateKey *ecdsa.PrivateKey
	Endpoint   string
}

type nativeAPNSTarget struct {
	DeviceID uuid.UUID
	Token    string
}

type nativeAPNSSender struct {
	config nativeAPNSConfig
	client *http.Client

	mu          sync.Mutex
	providerJWT string
	jwtIssuedAt time.Time
	lastNudge   map[uuid.UUID]time.Time
}

func nativeAPNSPrivateKeyPEM() ([]byte, error) {
	if encoded := strings.TrimSpace(os.Getenv("IOS_NATIVE_APNS_PRIVATE_KEY_BASE64")); encoded != "" {
		decoded, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			return nil, fmt.Errorf("decode IOS_NATIVE_APNS_PRIVATE_KEY_BASE64: %w", err)
		}
		return decoded, nil
	}
	path := strings.TrimSpace(os.Getenv("IOS_NATIVE_APNS_PRIVATE_KEY_PATH"))
	if path == "" {
		return nil, nil
	}
	keyPEM, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read native APNs private key: %w", err)
	}
	return keyPEM, nil
}

func nativeAPNSConfigFromEnv() (nativeAPNSConfig, bool, error) {
	keyID := strings.TrimSpace(os.Getenv("IOS_NATIVE_APNS_KEY_ID"))
	teamID := strings.TrimSpace(os.Getenv("IOS_NATIVE_APNS_TEAM_ID"))
	bundleID := strings.TrimSpace(os.Getenv("IOS_NATIVE_APP_BUNDLE_ID"))
	keyPEM, err := nativeAPNSPrivateKeyPEM()
	if err != nil {
		return nativeAPNSConfig{}, false, err
	}
	if keyID == "" && teamID == "" && len(keyPEM) == 0 {
		return nativeAPNSConfig{}, false, nil
	}
	if keyID == "" || teamID == "" || len(keyPEM) == 0 || bundleID == "" {
		return nativeAPNSConfig{}, false, fmt.Errorf("IOS_NATIVE_APNS_KEY_ID, IOS_NATIVE_APNS_TEAM_ID, IOS_NATIVE_APP_BUNDLE_ID, and an APNs private key must be configured together")
	}
	block, _ := pem.Decode(keyPEM)
	if block == nil {
		return nativeAPNSConfig{}, false, fmt.Errorf("native APNs private key is not PEM")
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nativeAPNSConfig{}, false, fmt.Errorf("parse native APNs private key: %w", err)
	}
	privateKey, ok := parsed.(*ecdsa.PrivateKey)
	if !ok {
		return nativeAPNSConfig{}, false, fmt.Errorf("native APNs private key is not EC")
	}
	return nativeAPNSConfig{
		KeyID:      keyID,
		TeamID:     teamID,
		BundleID:   bundleID,
		PrivateKey: privateKey,
		Endpoint:   "https://api.push.apple.com",
	}, true, nil
}

func newNativeAPNSSender(config nativeAPNSConfig) *nativeAPNSSender {
	return &nativeAPNSSender{
		config:    config,
		client:    &http.Client{Timeout: 10 * time.Second},
		lastNudge: make(map[uuid.UUID]time.Time),
	}
}

func (s *nativeAPNSSender) authorization(now time.Time) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.providerJWT != "" && now.Sub(s.jwtIssuedAt) < 50*time.Minute {
		return "bearer " + s.providerJWT, nil
	}
	token := jwt.NewWithClaims(jwt.SigningMethodES256, jwt.MapClaims{
		"iss": s.config.TeamID,
		"iat": now.Unix(),
	})
	token.Header["kid"] = s.config.KeyID
	signed, err := token.SignedString(s.config.PrivateKey)
	if err != nil {
		return "", fmt.Errorf("sign APNs provider token: %w", err)
	}
	s.providerJWT = signed
	s.jwtIssuedAt = now
	return "bearer " + signed, nil
}

func (s *nativeAPNSSender) shouldNudge(deviceID uuid.UUID, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	last := s.lastNudge[deviceID]
	if !last.IsZero() && now.Sub(last) < nativeAPNSRetryDelay {
		return false
	}
	s.lastNudge[deviceID] = now
	return true
}

func (s *nativeAPNSSender) clearThrottle(deviceID uuid.UUID) {
	s.mu.Lock()
	delete(s.lastNudge, deviceID)
	s.mu.Unlock()
}

func (s *nativeAPNSSender) sendPolicyNudge(ctx context.Context, target nativeAPNSTarget) error {
	auth, err := s.authorization(time.Now().UTC())
	if err != nil {
		return err
	}
	body := strings.NewReader(`{"aps":{"content-available":1},"vidi_action":"policy_sync"}`)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.config.Endpoint+"/3/device/"+target.Token, body)
	if err != nil {
		return err
	}
	req.Header.Set("authorization", auth)
	req.Header.Set("apns-topic", s.config.BundleID)
	req.Header.Set("apns-push-type", "background")
	req.Header.Set("apns-priority", "5")
	req.Header.Set("apns-collapse-id", "vidi-policy-sync")
	req.Header.Set("content-type", "application/json")

	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer func() {
		if err := resp.Body.Close(); err != nil {
			slog.Debug("close native APNs response body failed", "err", err)
		}
	}()
	payload, _ := io.ReadAll(io.LimitReader(resp.Body, 4*1024))
	if resp.StatusCode == http.StatusOK {
		return nil
	}
	if resp.StatusCode == http.StatusGone || (resp.StatusCode == http.StatusBadRequest && strings.Contains(string(payload), "BadDeviceToken")) {
		return fmt.Errorf("invalid_device_token: APNs returned %d: %s", resp.StatusCode, strings.TrimSpace(string(payload)))
	}
	return fmt.Errorf("APNs returned %d: %s", resp.StatusCode, strings.TrimSpace(string(payload)))
}

func pendingNativeAPNSTargets(ctx context.Context) ([]nativeAPNSTarget, error) {
	if db.Pool == nil {
		return nil, nil
	}
	rows, err := db.Pool.Query(ctx,
		`SELECT n.device_id, n.apns_token
		 FROM ios_native_clients n
		 JOIN devices d ON d.id = n.device_id
		 WHERE n.credential_revoked_at IS NULL
		   AND d.removed_at IS NULL
		   AND d.platform = 'ios'
		   AND n.apns_token IS NOT NULL
		   AND btrim(n.apns_token) <> ''
		   AND n.desired_policy_revision > n.applied_policy_revision`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	targets := make([]nativeAPNSTarget, 0)
	for rows.Next() {
		var target nativeAPNSTarget
		if err := rows.Scan(&target.DeviceID, &target.Token); err != nil {
			return nil, err
		}
		targets = append(targets, target)
	}
	return targets, rows.Err()
}

func clearNativeAPNSToken(ctx context.Context, deviceID uuid.UUID, token string) error {
	if db.Pool == nil {
		return nil
	}
	_, err := db.Pool.Exec(ctx,
		`UPDATE ios_native_clients SET apns_token = NULL, updated_at = now()
		 WHERE device_id = $1 AND apns_token = $2`, deviceID, token,
	)
	return err
}

func StartNativeIOSPolicyNudges(ctx context.Context) error {
	config, enabled, err := nativeAPNSConfigFromEnv()
	if err != nil {
		return err
	}
	if !enabled {
		return nil
	}
	sender := newNativeAPNSSender(config)
	SafeGo(func() {
		ticker := time.NewTicker(nativeAPNSPollInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := runNativeAPNSNudgePass(ctx, sender); err != nil && !errors.Is(err, context.Canceled) {
					slog.Warn("native iOS APNs nudge pass failed", "err", err)
				}
			}
		}
	})
	slog.Info("native iOS APNs policy nudges enabled")
	return nil
}

func runNativeAPNSNudgePass(ctx context.Context, sender *nativeAPNSSender) error {
	targets, err := pendingNativeAPNSTargets(ctx)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	for _, target := range targets {
		if !sender.shouldNudge(target.DeviceID, now) {
			continue
		}
		target := target
		SafeGo(func() {
			pushCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			if err := sender.sendPolicyNudge(pushCtx, target); err != nil {
				if strings.HasPrefix(err.Error(), "invalid_device_token:") {
					if clearErr := clearNativeAPNSToken(context.Background(), target.DeviceID, target.Token); clearErr != nil {
						slog.Warn("clear invalid native APNs token failed", "device_id", target.DeviceID, "err", clearErr)
					}
					return
				}
				slog.Warn("native iOS policy nudge failed", "device_id", target.DeviceID, "err", err)
				sender.clearThrottle(target.DeviceID)
			}
		})
	}
	return nil
}

func init() {
	if err := StartNativeIOSPolicyNudges(context.Background()); err != nil {
		slog.Warn("native iOS APNs policy nudges disabled by invalid configuration", "err", err)
	}
}
