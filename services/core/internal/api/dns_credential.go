package api

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"os"

	"github.com/google/uuid"

	"core/internal/db"
)

// The database stores a random nonce and a verifier, never a DNS bearer secret.
// HMAC turns 256 bits of fresh entropy into a reproducible pseudorandom token.
// DNS_CREDENTIAL_KEY lives outside the database and must survive profile retries.
func enrollmentDNSSecret(device uuid.UUID, nonce []byte) (string, error) {
	key, err := hex.DecodeString(os.Getenv("DNS_CREDENTIAL_KEY"))
	if err != nil || len(key) != 32 || len(nonce) != 32 {
		return "", errors.New("DNS credential key is unavailable")
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("vidi-dns-v2\x00"))
	mac.Write(device[:])
	mac.Write(nonce)
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}

func reserveDNSCredential(ctx context.Context, token, device uuid.UUID) (string, error) {
	nonce := make([]byte, 32)
	if _, err := rand.Read(nonce); err != nil {
		return "", errors.New("DNS credential generation failed")
	}
	// Validate the external key before changing the reservation.
	if _, err := enrollmentDNSSecret(device, nonce); err != nil {
		return "", err
	}
	var secret string
	err := withDBTransaction(ctx, func(tx sqlExecutor) error {
		err := tx.QueryRow(ctx, `UPDATE enrollment_tokens SET dns_credential_nonce=COALESCE(dns_credential_nonce,$2)
 WHERE id=$1 AND pre_device_id=$3 AND used_at IS NULL AND expires_at>now()
 RETURNING dns_credential_nonce`, token, nonce, device).Scan(&nonce)
		if err != nil {
			return errors.New("DNS credential reservation unavailable")
		}
		secret, err = enrollmentDNSSecret(device, nonce)
		if err != nil {
			return err
		}
		hash := sha256.Sum256([]byte(secret))
		_, err = tx.Exec(ctx, `UPDATE enrollment_tokens SET dns_credential_hash=$2,
 dns_credential_created_at=COALESCE(dns_credential_created_at,now()) WHERE id=$1`, token, hash[:])
		return err
	})
	if err != nil {
		return "", err
	}
	return secret, nil
}

// RotateDNSCredential is backend support for controlled profile replacement.
// The caller must deliver this one-time value securely; never serialize it into
// teacher APIs, audit metadata or an MDM command stored as plaintext in the DB.
func RotateDNSCredential(ctx context.Context, device uuid.UUID) (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", errors.New("DNS credential generation failed")
	}
	secret := base64.RawURLEncoding.EncodeToString(raw)
	hash := sha256.Sum256([]byte(secret))
	result, err := db.Pool.Exec(ctx, `UPDATE devices SET dns_credential_hash=$2,dns_credential_created_at=now(),dns_credential_last_used_at=NULL WHERE id=$1 AND removed_at IS NULL AND ios_dns_config->>'auth_mode'='url_credential_v2'`, device, hash[:])
	if err != nil {
		return "", errors.New("DNS credential rotation failed")
	}
	if result.RowsAffected() != 1 {
		return "", errors.New("active DNS v2 device required")
	}
	return secret, nil
}
