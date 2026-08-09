package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"core/internal/db"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// ── Device-scoped repair capability tokens ────────────────────────────────────
//
// The Fix Issue Web Clip opens a public page whose URL contains a capability
// token valid only for one device. The token:
//
//   - is cryptographically random, high-entropy (32 bytes),
//   - is indexed in repair_tokens by a SHA-256 hash; the active raw value also
//     exists inside the latest persisted InstallProfile plist so its URL can
//     be reused during reconciliation,
//   - can read repair status and create repair jobs for its own device only,
//   - cannot read teacher information, enumerate devices, manage locks,
//     alter students, or issue arbitrary MDM commands,
//   - is revocable and rate-limited.
//
// The raw token is user-visible by design (the Web Clip URL can be inspected),
// which is why it grants only the minimal repair surface.

const repairTokenEntropyBytes = 32

var errRepairTokenInvalid = fmt.Errorf("invalid repair token")

// createRepairToken generates a new random repair token for a device and
// stores its SHA-256 hash; the InstallProfile command layer may persist the
// raw URL-bearing command body as sensitive server-side data.
func createRepairToken(deviceID uuid.UUID) (string, error) {
	return createRepairTokenWithPool(context.Background(), db.Pool, deviceID)
}

func createRepairTokenWithPool(ctx context.Context, pool db.DB, deviceID uuid.UUID) (string, error) {
	return createRepairTokenWithExecutor(ctx, pool, deviceID)
}

func createRepairTokenWithExecutor(ctx context.Context, exec sqlExecutor, deviceID uuid.UUID) (string, error) {
	raw := make([]byte, repairTokenEntropyBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("generate repair token: %w", err)
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	hash := repairTokenHash(token)
	_, err := exec.Exec(ctx,
		`INSERT INTO repair_tokens (id, device_id, token_hash, revoked, created_at)
		 VALUES ($1, $2, $3, false, now())`,
		uuid.New(), deviceID, hash,
	)
	if err != nil {
		return "", fmt.Errorf("store repair token: %w", err)
	}
	return token, nil
}

// repairTokenHash returns the hex SHA-256 of a raw repair token. The hash is
// the lookup value in repair_tokens; active command recovery reads the raw
// token from the latest persisted InstallProfile plist when needed.
func repairTokenHash(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// verifyRepairToken resolves the device for a raw repair token, rejecting
// revoked, expired, or unknown tokens.
func verifyRepairToken(raw string) (uuid.UUID, bool, error) {
	raw = strings.TrimSpace(raw)
	if len(raw) < 16 {
		return uuid.Nil, false, errRepairTokenInvalid
	}
	hash := repairTokenHash(raw)
	var deviceID uuid.UUID
	var revoked bool
	var expiresAt *time.Time
	var lastUsedAt *time.Time
	err := db.Pool.QueryRow(context.Background(),
		`SELECT device_id, revoked, expires_at, last_used_at FROM repair_tokens WHERE token_hash = $1`,
		hash,
	).Scan(&deviceID, &revoked, &expiresAt, &lastUsedAt)
	if err != nil {
		if err == pgx.ErrNoRows {
			return uuid.Nil, false, errRepairTokenInvalid
		}
		return uuid.Nil, false, fmt.Errorf("read repair token: %w", err)
	}
	if revoked || (expiresAt != nil && expiresAt.Before(time.Now())) {
		return uuid.Nil, false, errRepairTokenInvalid
	}
	_ = lastUsedAt
	return deviceID, true, nil
}

// getOrCreateRepairToken returns the active token embedded in the latest
// persisted Web Clip command when it can be recovered, or creates a new token
// when no active Web Clip credential exists. Rebuilding the same profile must
// not revoke the URL that is already on the device.
func getOrCreateRepairToken(ctx context.Context, deviceID uuid.UUID) (string, error) {
	var token string
	err := withDBTransaction(ctx, func(exec sqlExecutor) error {
		lockKey := fmt.Sprintf("repair-token:%s", deviceID)
		if _, err := exec.Exec(ctx,
			`SELECT pg_advisory_xact_lock(hashtextextended($1::text, 0))`, lockKey,
		); err != nil {
			return fmt.Errorf("lock repair token scope: %w", err)
		}

		var err error
		token, err = recoverRepairTokenFromExecutor(ctx, exec, deviceID)
		if err != nil || token != "" {
			return err
		}
		if _, err := exec.Exec(ctx,
			`UPDATE repair_tokens SET revoked = true WHERE device_id = $1 AND revoked = false`,
			deviceID,
		); err != nil {
			return fmt.Errorf("rotate repair token: %w", err)
		}
		token, err = createRepairTokenWithExecutor(ctx, exec, deviceID)
		return err
	})
	if err != nil {
		return "", err
	}
	return token, nil
}

func recoverRepairTokenFromCommand(ctx context.Context, deviceID uuid.UUID) (string, error) {
	return recoverRepairTokenFromExecutor(ctx, dbForContext(ctx), deviceID)
}

func recoverRepairTokenFromExecutor(ctx context.Context, exec sqlExecutor, deviceID uuid.UUID) (string, error) {
	var commandPlist string
	err := exec.QueryRow(ctx,
		`SELECT plist FROM mdm_commands
		 WHERE device_id = $1 AND purpose = $2
		 ORDER BY created_at DESC LIMIT 1`,
		deviceID, CommandPurposeWebClipInstall,
	).Scan(&commandPlist)
	if err == pgx.ErrNoRows {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read persisted Web Clip command: %w", err)
	}
	if commandPlist == "" {
		return "", nil
	}

	var command struct {
		Command struct {
			Payload []byte `plist:"Payload"`
		} `plist:"Command"`
	}
	if err := plistUnmarshal([]byte(commandPlist), &command); err != nil || len(command.Command.Payload) == 0 {
		return "", nil
	}

	var profile struct {
		PayloadContent []struct {
			URL string `plist:"URL"`
		} `plist:"PayloadContent"`
	}
	if err := plistUnmarshal(command.Command.Payload, &profile); err != nil || len(profile.PayloadContent) == 0 {
		return "", nil
	}
	token := repairTokenFromURL(profile.PayloadContent[0].URL)
	if token == "" {
		return "", nil
	}

	var revoked bool
	var expiresAt *time.Time
	err = exec.QueryRow(ctx,
		`SELECT revoked, expires_at FROM repair_tokens
		 WHERE device_id = $1 AND token_hash = $2
		 ORDER BY created_at DESC LIMIT 1`,
		deviceID, repairTokenHash(token),
	).Scan(&revoked, &expiresAt)
	if err == pgx.ErrNoRows {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("verify persisted Web Clip token: %w", err)
	}
	if revoked || (expiresAt != nil && expiresAt.Before(time.Now())) {
		return "", nil
	}
	return token, nil
}

func repairTokenFromURL(raw string) string {
	const marker = "/fix-issue/"
	idx := strings.LastIndex(raw, marker)
	if idx < 0 {
		return ""
	}
	token := raw[idx+len(marker):]
	if token == "" || strings.ContainsAny(token, "/?#&") {
		return ""
	}
	return token
}
