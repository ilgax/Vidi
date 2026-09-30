package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"core/internal/db"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// ── Device-scoped repair capability tokens ────────────────────────────────────
//
// The Fix Issue page uses a URL whose path carries a capability token valid
// only for one device. The token:
//
//   - is cryptographically random, high-entropy (32 bytes),
//   - is indexed in repair_tokens by a SHA-256 hash,
//   - can read repair status and create repair jobs for its own device only,
//   - cannot read teacher information, enumerate devices, manage locks,
//     alter students, or issue arbitrary MDM commands,
//   - is revocable and rate-limited.
//
// The raw token is user-visible by design (the Fix Issue URL can be
// inspected), which is why it grants only the minimal repair surface.

const repairTokenEntropyBytes = 32

var errRepairTokenInvalid = fmt.Errorf("invalid repair token")

// createRepairToken generates a new random repair token for a device and
// stores its SHA-256 hash.
func createRepairToken(deviceID uuid.UUID) (string, error) {
	return createRepairTokenWithExecutor(context.Background(), db.Pool, deviceID)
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
// the lookup value in repair_tokens.
func repairTokenHash(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// verifyRepairToken resolves the device for a raw repair token, rejecting
// revoked, expired, or unknown tokens.
func verifyRepairToken(ctx context.Context, raw string) (uuid.UUID, error) {
	raw = strings.TrimSpace(raw)
	if len(raw) < 16 {
		return uuid.Nil, errRepairTokenInvalid
	}
	var deviceID uuid.UUID
	var revoked bool
	var expiresAt *time.Time
	err := dbForContext(ctx).QueryRow(ctx,
		`SELECT device_id, revoked, expires_at FROM repair_tokens WHERE token_hash = $1`,
		repairTokenHash(raw),
	).Scan(&deviceID, &revoked, &expiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, errRepairTokenInvalid
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("read repair token: %w", err)
	}
	if revoked || (expiresAt != nil && expiresAt.Before(time.Now())) {
		return uuid.Nil, errRepairTokenInvalid
	}
	return deviceID, nil
}
