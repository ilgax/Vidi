package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Native iOS clients are bound to the existing MDM-created devices row. The
// credential is a narrow device capability: it can fetch or acknowledge only
// that device's policy and report client-owned enforcement state. It is never a
// teacher/admin credential and is never an MDM command capability.
const (
	nativeCredentialEntropyBytes = 32
	nativeVersionMaxLength       = 128
	nativeAPNSTokenMaxLength     = 512
	nativeResultMaxLength        = 64
	nativeErrorCodeMaxLength     = 128
)

var errNativeCredentialInvalid = errors.New("invalid native credential")

// errNativeCredentialRotationPending signals that a device already has an
// active pending native credential. A rotation must never overwrite it, so the
// caller reports "already pending" instead of staging a replacement.
var errNativeCredentialRotationPending = errors.New("native credential rotation already pending")

// errNativeCredentialPendingStateChanged signals that a credential-state write
// (association or clear) matched zero rows: the pending credential was already
// promoted, cleared, or replaced by a concurrent request. It is distinct from
// errNativeCredentialInvalid so callers can react to a lost race without
// treating a genuinely unknown credential the same way.
var errNativeCredentialPendingStateChanged = errors.New("native credential pending state changed")

// stagedNativeCredential carries both the raw credential (only ever entered
// into the trusted MDM command body) and its hash (used purely for internal
// correlation and never exposed to a teacher API).
type stagedNativeCredential struct {
	Raw  string
	Hash string
}

type iosNativeAppConfiguration struct {
	AppStoreID int64
	BundleID   string
	ServerURL  string
}

type nativeIOSAuth struct {
	DeviceID        uuid.UUID
	DesiredRevision int64
}

type nativeIOSStatusRequest struct {
	ClientVersion             *string `json:"client_version,omitempty"`
	FamilyControlsStatus      *string `json:"family_controls_status,omitempty"`
	EnforcementStatus         *string `json:"enforcement_status,omitempty"`
	LastAppliedPolicyRevision *int64  `json:"last_applied_policy_revision,omitempty"`
	LastApplyResult           *string `json:"last_apply_result,omitempty"`
	ErrorCode                 *string `json:"error_code,omitempty"`
	APNSToken                 *string `json:"apns_token,omitempty"`
	PolicySyncSucceeded       bool    `json:"policy_sync_succeeded,omitempty"`
}

type nativeIOSPolicyAckRequest struct {
	Revision int64 `json:"revision"`
}

// iosNativeAppConfigFromEnv deliberately keeps native-app rollout optional.
// Existing iOS MDM enrollment remains unchanged until both App Store settings
// are configured. IOS_NATIVE_API_BASE defaults to the public MDM/Core base so
// installations do not need an independent identity endpoint.
func iosNativeAppConfigFromEnv() (iosNativeAppConfiguration, bool, error) {
	appStoreRaw := strings.TrimSpace(os.Getenv("IOS_NATIVE_APP_STORE_ID"))
	bundleID := strings.TrimSpace(os.Getenv("IOS_NATIVE_APP_BUNDLE_ID"))
	if appStoreRaw == "" && bundleID == "" {
		return iosNativeAppConfiguration{}, false, nil
	}
	if appStoreRaw == "" || bundleID == "" {
		return iosNativeAppConfiguration{}, false, fmt.Errorf("IOS_NATIVE_APP_STORE_ID and IOS_NATIVE_APP_BUNDLE_ID must be configured together")
	}
	appStoreID, err := strconv.ParseInt(appStoreRaw, 10, 64)
	if err != nil || appStoreID <= 0 {
		return iosNativeAppConfiguration{}, false, fmt.Errorf("IOS_NATIVE_APP_STORE_ID must be a positive integer")
	}
	if err := validIOSBundleID(bundleID); err != nil {
		return iosNativeAppConfiguration{}, false, err
	}
	serverURL := strings.TrimSpace(os.Getenv("IOS_NATIVE_API_BASE"))
	if serverURL == "" {
		serverURL = strings.TrimSpace(mdmServerURL)
	}
	parsed, err := url.Parse(serverURL)
	if err != nil || !strings.EqualFold(parsed.Scheme, "https") || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return iosNativeAppConfiguration{}, false, fmt.Errorf("IOS_NATIVE_API_BASE must be an absolute HTTPS public URL")
	}
	return iosNativeAppConfiguration{
		AppStoreID: appStoreID,
		BundleID:   bundleID,
		ServerURL:  strings.TrimRight(parsed.String(), "/"),
	}, true, nil
}

func newNativeCredential() (string, string, error) {
	raw := make([]byte, nativeCredentialEntropyBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", "", fmt.Errorf("generate native credential: %w", err)
	}
	credential := base64.RawURLEncoding.EncodeToString(raw)
	return credential, nativeCredentialHash(credential), nil
}

func nativeCredentialHash(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// rotateIOSNativeCredential stages a replacement credential without touching
// the current one. Staging is the single safe mutation point before MDM
// delivery: the current hash stays authoritative (still authenticates), the new
// hash is stored in the pending slot, and the previous-credential grace slot is
// left untouched until the app proves possession of the pending credential.
//
// A device may hold at most ONE active pending credential. If a pending
// credential already exists, the rotation refuses to stage a replacement and
// returns errNativeCredentialRotationPending, leaving the existing pending
// credential intact.
//
// A failed or delayed MDM command therefore strands nothing: the current
// credential remains valid until the native app authenticates with the pending
// credential and Core atomically promotes it. The raw value exists only in the
// trusted MDM command body sent for this rotation and is never returned to a
// teacher API.
func rotateIOSNativeCredential(ctx context.Context, deviceID uuid.UUID) (stagedNativeCredential, error) {
	credential, hash, err := newNativeCredential()
	if err != nil {
		return stagedNativeCredential{}, err
	}
	err = withDBTransaction(ctx, func(exec sqlExecutor) error {
		var hasPending bool
		if err := exec.QueryRow(ctx,
			`SELECT EXISTS(
				SELECT 1 FROM ios_native_clients
				WHERE device_id = $1
				  AND pending_credential_hash IS NOT NULL
				  AND credential_revoked_at IS NULL
			)`,
			deviceID,
		).Scan(&hasPending); err != nil {
			return fmt.Errorf("check pending native credential: %w", err)
		}
		if hasPending {
			return errNativeCredentialRotationPending
		}
		tag, err := exec.Exec(ctx,
			`INSERT INTO ios_native_clients
			 (device_id, pending_credential_hash, pending_credential_rotated_at, desired_policy_revision, created_at, updated_at)
			 SELECT $1, $2, now(), d.app_block_policy_revision, now(), now()
			 FROM devices d
			 WHERE d.id = $1 AND d.platform = 'ios' AND d.removed_at IS NULL
			 ON CONFLICT (device_id) DO UPDATE
			 SET pending_credential_hash = EXCLUDED.pending_credential_hash,
			     pending_credential_rotated_at = now(),
			     desired_policy_revision = EXCLUDED.desired_policy_revision,
			     updated_at = now()
			 WHERE ios_native_clients.credential_revoked_at IS NULL
			   AND ios_native_clients.pending_credential_hash IS NULL`,
			deviceID, hash,
		)
		if err != nil {
			return fmt.Errorf("store native credential hash: %w", err)
		}
		if tag.RowsAffected() != 1 {
			return errNativeCredentialRotationPending
		}
		return nil
	})
	if err != nil {
		return stagedNativeCredential{}, err
	}
	return stagedNativeCredential{Raw: credential, Hash: hash}, nil
}

// associateIOSNativeCredentialCommand links the staged pending credential to the
// MDM command that carries it. The association is tied to the exact pending
// credential hash that produced the command, so a command can never be linked
// to a different (newer) pending credential. It is best-effort auditing only:
// promotion is driven by proof of possession (authentication), never by this
// link or by a NanoMDM enqueue acceptance.
func associateIOSNativeCredentialCommand(ctx context.Context, deviceID uuid.UUID, pendingHash string, cmdUUID uuid.UUID) error {
	tag, err := dbForContext(ctx).Exec(ctx,
		`UPDATE ios_native_clients
		 SET pending_credential_command_uuid = $3
		 WHERE device_id = $1
		   AND pending_credential_hash = $2
		   AND pending_credential_command_uuid IS NULL
		   AND credential_revoked_at IS NULL`,
		deviceID, pendingHash, cmdUUID,
	)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return errNativeCredentialPendingStateChanged
	}
	return nil
}

// clearIOSNativePendingCredential safely clears a pending native credential for
// the specified device. It runs under the same per-device advisory transaction
// lock used for promotion and clears nothing unless the pending credential hash
// exactly matches the supplied expected pending hash (and, when provided, the
// associated command UUID matches). The current and previous-credential grace
// slots are never touched. The supplied expected pending hash is the hash of
// the credential this caller intends to clear; using the wrong hash affects
// nothing.
func clearIOSNativePendingCredential(ctx context.Context, deviceID uuid.UUID, expectedPendingHash string, expectedCommandUUID *uuid.UUID) error {
	return withDBTransaction(ctx, func(exec sqlExecutor) error {
		if _, err := exec.Exec(ctx,
			`SELECT pg_advisory_xact_lock(hashtextextended($1::text, 0))`, deviceID.String(),
		); err != nil {
			return fmt.Errorf("lock native credential clear: %w", err)
		}

		query := `UPDATE ios_native_clients
			 SET pending_credential_hash = NULL,
			     pending_credential_rotated_at = NULL,
			     pending_credential_command_uuid = NULL,
			     updated_at = now()
			 WHERE device_id = $1
			   AND credential_revoked_at IS NULL
			   AND pending_credential_hash = $2`
		args := []any{deviceID, expectedPendingHash}
		if expectedCommandUUID != nil {
			query += ` AND pending_credential_command_uuid = $3`
			args = append(args, *expectedCommandUUID)
		}
		tag, err := exec.Exec(ctx, query, args...)
		if err != nil {
			return fmt.Errorf("clear native pending credential: %w", err)
		}
		if tag.RowsAffected() != 1 {
			return errNativeCredentialPendingStateChanged
		}
		return nil
	})
}

// clearIOSNativePendingCredentialByCommand safely clears a pending native
// credential whose associated command UUID matches the supplied UUID. It is the
// device-reported-failure counterpart to clearIOSNativePendingCredential: it
// runs under the same per-device advisory lock and clears nothing unless the
// stored pending_credential_command_uuid equals the failed command's UUID, so a
// stale/old failed command can never clear a newer pending credential. The
// current and previous-credential grace slots are never touched.
func clearIOSNativePendingCredentialByCommand(ctx context.Context, deviceID uuid.UUID, cmdUUID uuid.UUID) error {
	return withDBTransaction(ctx, func(exec sqlExecutor) error {
		if _, err := exec.Exec(ctx,
			`SELECT pg_advisory_xact_lock(hashtextextended($1::text, 0))`, deviceID.String(),
		); err != nil {
			return fmt.Errorf("lock native credential clear: %w", err)
		}
		tag, err := exec.Exec(ctx,
			`UPDATE ios_native_clients
			 SET pending_credential_hash = NULL,
			     pending_credential_rotated_at = NULL,
			     pending_credential_command_uuid = NULL,
			     updated_at = now()
			 WHERE device_id = $1
			   AND credential_revoked_at IS NULL
			   AND pending_credential_command_uuid = $2
			   AND pending_credential_hash IS NOT NULL`,
			deviceID, cmdUUID,
		)
		if err != nil {
			return fmt.Errorf("clear native pending credential by command: %w", err)
		}
		if tag.RowsAffected() != 1 {
			return errNativeCredentialPendingStateChanged
		}
		return nil
	})
}

// promoteIOSNativeCredential atomically moves the pending hash into the current
// slot and demotes the previous current hash into the previous-credential grace
// slot. It runs under an advisory lock keyed on the device and only advances
// when the pending hash differs from the current hash, so concurrent or
// repeated authentications are safe and idempotent. The row is never left with
// a partially-promoted credential because the write is a single UPDATE.
//
// If no row matches (for example a concurrent request already cleared or
// replaced the pending slot between the authentication SELECT and this write),
// it returns errNativeCredentialInvalid so the caller cannot report a
// successful authentication for a credential that was never actually promoted.
func promoteIOSNativeCredential(ctx context.Context, deviceID uuid.UUID, pendingHash string) error {
	return withDBTransaction(ctx, func(exec sqlExecutor) error {
		if _, err := exec.Exec(ctx,
			`SELECT pg_advisory_xact_lock(hashtextextended($1::text, 0))`, deviceID.String(),
		); err != nil {
			return fmt.Errorf("lock native credential promotion: %w", err)
		}
		tag, err := exec.Exec(ctx,
			`UPDATE ios_native_clients
			 SET previous_credential_hash = credential_hash,
			     previous_credential_expires_at = now() + interval '15 minutes',
			     credential_hash = pending_credential_hash,
			     pending_credential_hash = NULL,
			     pending_credential_rotated_at = NULL,
			     pending_credential_command_uuid = NULL,
			     credential_rotated_at = now(),
			     updated_at = now()
			 WHERE device_id = $1
			   AND credential_revoked_at IS NULL
			   AND pending_credential_hash IS NOT NULL
			   AND pending_credential_hash = $2
			   AND credential_hash IS DISTINCT FROM pending_credential_hash`,
			deviceID, pendingHash,
		)
		if err != nil {
			return fmt.Errorf("promote native credential: %w", err)
		}
		if tag.RowsAffected() != 1 {
			return errNativeCredentialInvalid
		}
		return nil
	})
}

func nativeMDMCommandPending(ctx context.Context, deviceID uuid.UUID, purpose string) (bool, error) {
	var pending bool
	err := dbForContext(ctx).QueryRow(ctx,
		`SELECT EXISTS(
			SELECT 1 FROM mdm_commands
			WHERE device_id = $1 AND purpose = $2 AND state = ANY($3::text[])
		)`,
		deviceID, purpose, cmdPendingStates(),
	).Scan(&pending)
	return pending, err
}

// HandleTeacherInstallIOSNativeApp installs Vidi's configured App Store app
// and embeds only the fixed bootstrap configuration in the trusted MDM command.
func HandleTeacherInstallIOSNativeApp(w http.ResponseWriter, r *http.Request) {
	t := teacherFromCtx(r.Context())
	deviceID, enrollmentID, _, ok := ownedIOSDevice(w, r, t)
	if !ok {
		return
	}
	config, enabled, err := iosNativeAppConfigFromEnv()
	if err != nil {
		http.Error(w, "native iOS app configuration is invalid", http.StatusServiceUnavailable)
		return
	}
	if !enabled {
		http.Error(w, "native iOS app installation is not configured", http.StatusConflict)
		return
	}
	pending, err := nativeMDMCommandPending(r.Context(), deviceID, CommandPurposeInstallNativeApp)
	if err != nil {
		http.Error(w, "native app command state unavailable", http.StatusServiceUnavailable)
		return
	}
	if pending {
		writeJSON(w, http.StatusAccepted, map[string]string{"delivery": "pending_reconciliation"})
		return
	}
	staged, err := rotateIOSNativeCredential(r.Context(), deviceID)
	if err != nil {
		if errors.Is(err, errNativeCredentialRotationPending) {
			writeJSON(w, http.StatusAccepted, map[string]string{"delivery": "pending_reconciliation"})
			return
		}
		http.Error(w, "native app binding unavailable", http.StatusServiceUnavailable)
		return
	}
	plist, err := InstallApplicationCommandPlist(config.AppStoreID, config.BundleID, deviceID.String(), config.ServerURL, staged.Raw)
	if err != nil {
		http.Error(w, "native app configuration is invalid", http.StatusServiceUnavailable)
		return
	}
	result, err := enqueueCommand(r.Context(), deviceID, enrollmentID, plist, CommandPurposeInstallNativeApp, config.BundleID)
	if err != nil {
		if errors.Is(err, errCommandDuplicatePending) {
			if clearErr := clearIOSNativePendingCredential(r.Context(), deviceID, staged.Hash, nil); clearErr != nil {
				slog.Warn("native app install: could not clear orphaned pending credential after duplicate", "device_id", deviceID, "err", clearErr)
			}
			writeJSON(w, http.StatusAccepted, map[string]string{"delivery": "pending_reconciliation"})
			return
		}
		if clearErr := clearIOSNativePendingCredential(r.Context(), deviceID, staged.Hash, nil); clearErr != nil {
			slog.Warn("native app install: could not clear pending credential after enqueue failure", "device_id", deviceID, "err", clearErr)
		}
		http.Error(w, "mdm command failed", http.StatusServiceUnavailable)
		return
	}
	if err := associateIOSNativeCredentialCommand(r.Context(), deviceID, staged.Hash, result.CommandUUID); err != nil {
		slog.Warn("native app install: could not associate pending credential command", "device_id", deviceID, "err", err)
	}
	auditActorID, auditActorRole := auditActor(t)
	auditEvent(r.Context(), auditActorID.String(), auditActorRole, "ios_native_app_install", "device", deviceID.String())
	writeJSON(w, http.StatusAccepted, map[string]string{"delivery": "pending_reconciliation"})
}

// HandleTeacherRotateIOSNativeCredential issues the documented Settings /
// ApplicationConfiguration command. It gives an operator a deliberate recovery
// path without exposing raw credentials or allowing arbitrary plist input.
func HandleTeacherRotateIOSNativeCredential(w http.ResponseWriter, r *http.Request) {
	t := teacherFromCtx(r.Context())
	deviceID, enrollmentID, _, ok := ownedIOSDevice(w, r, t)
	if !ok {
		return
	}
	config, enabled, err := iosNativeAppConfigFromEnv()
	if err != nil {
		http.Error(w, "native iOS app configuration is invalid", http.StatusServiceUnavailable)
		return
	}
	if !enabled {
		http.Error(w, "native iOS app installation is not configured", http.StatusConflict)
		return
	}
	pending, err := nativeMDMCommandPending(r.Context(), deviceID, CommandPurposeNativeAppConfig)
	if err != nil {
		http.Error(w, "native app command state unavailable", http.StatusServiceUnavailable)
		return
	}
	if pending {
		writeJSON(w, http.StatusAccepted, map[string]string{"delivery": "pending_reconciliation"})
		return
	}
	staged, err := rotateIOSNativeCredential(r.Context(), deviceID)
	if err != nil {
		if errors.Is(err, errNativeCredentialRotationPending) {
			writeJSON(w, http.StatusAccepted, map[string]string{"delivery": "pending_reconciliation"})
			return
		}
		http.Error(w, "native app binding unavailable", http.StatusServiceUnavailable)
		return
	}
	plist, err := ApplicationConfigurationCommandPlist(config.BundleID, deviceID.String(), config.ServerURL, staged.Raw)
	if err != nil {
		http.Error(w, "native app configuration is invalid", http.StatusServiceUnavailable)
		return
	}
	result, err := enqueueCommand(r.Context(), deviceID, enrollmentID, plist, CommandPurposeNativeAppConfig, config.BundleID)
	if err != nil {
		if errors.Is(err, errCommandDuplicatePending) {
			if clearErr := clearIOSNativePendingCredential(r.Context(), deviceID, staged.Hash, nil); clearErr != nil {
				slog.Warn("native app rotate: could not clear orphaned pending credential after duplicate", "device_id", deviceID, "err", clearErr)
			}
			writeJSON(w, http.StatusAccepted, map[string]string{"delivery": "pending_reconciliation"})
			return
		}
		if clearErr := clearIOSNativePendingCredential(r.Context(), deviceID, staged.Hash, nil); clearErr != nil {
			slog.Warn("native app rotate: could not clear pending credential after enqueue failure", "device_id", deviceID, "err", clearErr)
		}
		http.Error(w, "mdm command failed", http.StatusServiceUnavailable)
		return
	}
	if err := associateIOSNativeCredentialCommand(r.Context(), deviceID, staged.Hash, result.CommandUUID); err != nil {
		slog.Warn("native app rotate: could not associate pending credential command", "device_id", deviceID, "err", err)
	}
	auditActorID, auditActorRole := auditActor(t)
	auditEvent(r.Context(), auditActorID.String(), auditActorRole, "ios_native_credential_rotate", "device", deviceID.String())
	writeJSON(w, http.StatusAccepted, map[string]string{"delivery": "pending_reconciliation"})
}

func nativeCredentialFromRequest(r *http.Request) (string, error) {
	authorization := strings.TrimSpace(r.Header.Get("Authorization"))
	if !strings.HasPrefix(authorization, "Bearer ") {
		return "", errNativeCredentialInvalid
	}
	credential := strings.TrimSpace(strings.TrimPrefix(authorization, "Bearer "))
	if len(credential) < 32 || len(credential) > 256 {
		return "", errNativeCredentialInvalid
	}
	return credential, nil
}

func authenticateIOSNativeClient(ctx context.Context, r *http.Request) (nativeIOSAuth, error) {
	credential, err := nativeCredentialFromRequest(r)
	if err != nil {
		return nativeIOSAuth{}, err
	}
	hash := nativeCredentialHash(credential)
	var auth nativeIOSAuth
	var currentHash, pendingHash *string
	err = dbForContext(ctx).QueryRow(ctx,
		`SELECT n.device_id, d.app_block_policy_revision, n.credential_hash, n.pending_credential_hash
		 FROM ios_native_clients n
		 JOIN devices d ON d.id = n.device_id
		 WHERE n.credential_revoked_at IS NULL
		   AND d.platform = 'ios'
		   AND d.removed_at IS NULL
		   AND (n.credential_hash = $1
		        OR n.pending_credential_hash = $1
		        OR (n.previous_credential_hash = $1 AND n.previous_credential_expires_at > now()))`,
		hash,
	).Scan(&auth.DeviceID, &auth.DesiredRevision, &currentHash, &pendingHash)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nativeIOSAuth{}, errNativeCredentialInvalid
		}
		return nativeIOSAuth{}, fmt.Errorf("read native credential: %w", err)
	}
	// A valid pending credential proves possession: atomically promote it. The
	// current credential (and its grace predecessor) otherwise remain valid.
	if pendingHash != nil && hash == *pendingHash && (currentHash == nil || *currentHash != hash) {
		if err := promoteIOSNativeCredential(ctx, auth.DeviceID, hash); err != nil {
			if !errors.Is(err, errNativeCredentialInvalid) {
				return nativeIOSAuth{}, fmt.Errorf("promote native credential: %w", err)
			}
			// Promotion affected zero rows: either another request already
			// promoted the same credential, or the pending slot changed. Re-read
			// THIS SAME device and accept only if the supplied hash is now the
			// current credential. Never re-search globally by hash.
			var currentNow *string
			var removed bool
			if err := dbForContext(ctx).QueryRow(ctx,
				`SELECT n.credential_hash, d.removed_at IS NOT NULL
				 FROM ios_native_clients n
				 JOIN devices d ON d.id = n.device_id
				 WHERE n.device_id = $1 AND n.credential_revoked_at IS NULL`,
				auth.DeviceID,
			).Scan(&currentNow, &removed); err != nil {
				if errors.Is(err, pgx.ErrNoRows) {
					return nativeIOSAuth{}, errNativeCredentialInvalid
				}
				return nativeIOSAuth{}, fmt.Errorf("re-read native credential: %w", err)
			}
			if removed || currentNow == nil || *currentNow != hash {
				return nativeIOSAuth{}, errNativeCredentialInvalid
			}
		}
	}
	return auth, nil
}

func nativeText(value *string, limit int, field string) (*string, error) {
	if value == nil {
		return nil, nil
	}
	normalized := strings.TrimSpace(*value)
	if normalized == "" {
		return nil, nil
	}
	if len([]rune(normalized)) > limit || strings.ContainsAny(normalized, "\r\n") {
		return nil, fmt.Errorf("invalid %s", field)
	}
	return &normalized, nil
}

func nativeEnum(value *string, allowed map[string]bool, field string) (*string, error) {
	normalized, err := nativeText(value, nativeResultMaxLength, field)
	if err != nil || normalized == nil {
		return normalized, err
	}
	if !allowed[*normalized] {
		return nil, fmt.Errorf("invalid %s", field)
	}
	return normalized, nil
}

func nativeAPNSToken(value *string) (*string, error) {
	normalized, err := nativeText(value, nativeAPNSTokenMaxLength, "APNs token")
	if err != nil || normalized == nil {
		return normalized, err
	}
	for _, r := range *normalized {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '-' && r != '_' && r != '.' {
			return nil, fmt.Errorf("invalid APNs token")
		}
	}
	return normalized, nil
}

func validateNativeIOSStatus(req nativeIOSStatusRequest, desiredRevision int64) (nativeIOSStatusRequest, error) {
	var err error
	if req.ClientVersion, err = nativeText(req.ClientVersion, nativeVersionMaxLength, "client version"); err != nil {
		return req, err
	}
	if req.FamilyControlsStatus, err = nativeEnum(req.FamilyControlsStatus, map[string]bool{
		"authorized": true, "denied": true, "not_determined": true, "unknown": true,
	}, "FamilyControls status"); err != nil {
		return req, err
	}
	if req.EnforcementStatus, err = nativeEnum(req.EnforcementStatus, map[string]bool{
		"active": true, "stale": true, "error": true, "unavailable": true, "unknown": true,
	}, "enforcement status"); err != nil {
		return req, err
	}
	if req.LastApplyResult, err = nativeEnum(req.LastApplyResult, map[string]bool{
		"applied": true, "no_change": true, "failed": true, "unavailable": true, "unknown": true,
	}, "apply result"); err != nil {
		return req, err
	}
	if req.ErrorCode, err = nativeText(req.ErrorCode, nativeErrorCodeMaxLength, "error code"); err != nil {
		return req, err
	}
	if req.APNSToken, err = nativeAPNSToken(req.APNSToken); err != nil {
		return req, err
	}
	if req.LastAppliedPolicyRevision != nil && (*req.LastAppliedPolicyRevision < 0 || *req.LastAppliedPolicyRevision > desiredRevision) {
		return req, fmt.Errorf("invalid applied policy revision")
	}
	return req, nil
}

func nativeStatusUpdate(ctx context.Context, auth nativeIOSAuth, req nativeIOSStatusRequest) error {
	tag, err := dbForContext(ctx).Exec(ctx,
		`UPDATE ios_native_clients
		 SET client_version = COALESCE($2, client_version),
		     family_controls_status = COALESCE($3, family_controls_status),
		     enforcement_status = COALESCE($4, enforcement_status),
		     applied_policy_revision = CASE
		         WHEN $5::bigint IS NULL THEN applied_policy_revision
		         ELSE GREATEST(applied_policy_revision, $5::bigint)
		     END,
		     last_apply_result = COALESCE($6, last_apply_result),
		     last_error_code = COALESCE($7, last_error_code),
		     apns_token = COALESCE($8, apns_token),
		     last_native_contact = now(),
		     last_policy_sync = CASE WHEN $9 THEN now() ELSE last_policy_sync END,
		     desired_policy_revision = $10,
		     updated_at = now()
		 WHERE device_id = $1 AND credential_revoked_at IS NULL`,
		auth.DeviceID, req.ClientVersion, req.FamilyControlsStatus, req.EnforcementStatus,
		req.LastAppliedPolicyRevision, req.LastApplyResult, req.ErrorCode, req.APNSToken,
		req.PolicySyncSucceeded, auth.DesiredRevision,
	)
	if err != nil {
		return fmt.Errorf("persist native status: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return errNativeCredentialInvalid
	}
	return nil
}

// HandleNativeIOSStatus persists only client-observed state. Desired policy is
// taken from Core's device revision, never supplied by the native client.
func HandleNativeIOSStatus(w http.ResponseWriter, r *http.Request) {
	limitBody(w, r, 8*1024)
	auth, err := authenticateIOSNativeClient(r.Context(), r)
	if err != nil {
		http.Error(w, "invalid native credential", http.StatusUnauthorized)
		return
	}
	var req nativeIOSStatusRequest
	if err := decodeSingleJSON(r, &req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	req, err = validateNativeIOSStatus(req, auth.DesiredRevision)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := nativeStatusUpdate(r.Context(), auth, req); err != nil {
		if errors.Is(err, errNativeCredentialInvalid) {
			http.Error(w, "invalid native credential", http.StatusUnauthorized)
			return
		}
		http.Error(w, "native status unavailable", http.StatusServiceUnavailable)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func updateNativePolicyContact(ctx context.Context, auth nativeIOSAuth, synced bool) error {
	tag, err := dbForContext(ctx).Exec(ctx,
		`UPDATE ios_native_clients
		 SET last_native_contact = now(),
		     last_policy_sync = CASE WHEN $2 THEN now() ELSE last_policy_sync END,
		     desired_policy_revision = $3,
		     updated_at = now()
		 WHERE device_id = $1 AND credential_revoked_at IS NULL`,
		auth.DeviceID, synced, auth.DesiredRevision,
	)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return errNativeCredentialInvalid
	}
	return nil
}

// HandleNativeIOSPolicy returns only the authenticated device's effective
// always/temporary bundle-ID policy. APNs is intentionally not required: the
// native app reconciles this endpoint on startup, foreground, and APNs nudges.
func HandleNativeIOSPolicy(w http.ResponseWriter, r *http.Request) {
	auth, err := authenticateIOSNativeClient(r.Context(), r)
	if err != nil {
		http.Error(w, "invalid native credential", http.StatusUnauthorized)
		return
	}
	policy, err := nativeIOSAppBlockPolicyForDevice(r.Context(), auth.DeviceID)
	if err != nil {
		http.Error(w, "native policy unavailable", http.StatusServiceUnavailable)
		return
	}
	if err := updateNativePolicyContact(r.Context(), auth, true); err != nil {
		if errors.Is(err, errNativeCredentialInvalid) {
			http.Error(w, "invalid native credential", http.StatusUnauthorized)
			return
		}
		http.Error(w, "native policy unavailable", http.StatusServiceUnavailable)
		return
	}
	policy.ServerTime = time.Now().UTC()
	writeJSON(w, http.StatusOK, policy)
}

// HandleNativeIOSPolicyAck tracks the device-reported successful application
// separately from policy issuance. A future revision is rejected and an older
// acknowledgement never regresses the durable applied revision.
func HandleNativeIOSPolicyAck(w http.ResponseWriter, r *http.Request) {
	limitBody(w, r, 1024)
	auth, err := authenticateIOSNativeClient(r.Context(), r)
	if err != nil {
		http.Error(w, "invalid native credential", http.StatusUnauthorized)
		return
	}
	var req nativeIOSPolicyAckRequest
	if err := decodeSingleJSON(r, &req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	if req.Revision < 0 || req.Revision > auth.DesiredRevision {
		http.Error(w, "invalid applied policy revision", http.StatusBadRequest)
		return
	}
	if tag, err := dbForContext(r.Context()).Exec(r.Context(),
		`UPDATE ios_native_clients
		 SET applied_policy_revision = GREATEST(applied_policy_revision, $2),
		     last_native_contact = now(), last_policy_sync = now(),
		     desired_policy_revision = $3, updated_at = now()
		 WHERE device_id = $1 AND credential_revoked_at IS NULL`,
		auth.DeviceID, req.Revision, auth.DesiredRevision,
	); err != nil {
		http.Error(w, "native status unavailable", http.StatusServiceUnavailable)
		return
	} else if tag.RowsAffected() != 1 {
		http.Error(w, "invalid native credential", http.StatusUnauthorized)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// nativeCredentialRateLimitKey hashes the bearer credential before it reaches
// the in-memory limiter. It avoids retaining a raw capability token in process
// memory while still preventing one compromised client from flooding Core.
func nativeCredentialRateLimitKey(r *http.Request) string {
	credential, err := nativeCredentialFromRequest(r)
	if err != nil {
		return "native-ip:" + requestClientIP(r)
	}
	return "native-credential:" + nativeCredentialHash(credential)
}
