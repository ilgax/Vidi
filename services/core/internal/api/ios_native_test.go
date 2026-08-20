package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"core/internal/db"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func nativeRequest(method, target, credential string) *http.Request {
	req := httptest.NewRequest(method, target, nil)
	if credential != "" {
		req.Header.Set("Authorization", "Bearer "+credential)
	}
	return req
}

func TestNativeCredential_IsRandomAndStoredAsHashOnly(t *testing.T) {
	first, firstHash, err := newNativeCredential()
	require.NoError(t, err)
	second, secondHash, err := newNativeCredential()
	require.NoError(t, err)
	assert.NotEqual(t, first, second)
	assert.NotEqual(t, firstHash, secondHash)
	assert.NotEqual(t, first, firstHash)
	assert.Equal(t, nativeCredentialHash(first), firstHash)
	assert.Len(t, firstHash, 64)
}

func TestNativeCredential_DeviceUUIDAloneIsInsufficient(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "/api/native/ios/policy?device_id="+uuid.NewString(), nil)
	_, err := authenticateIOSNativeClient(context.Background(), request)
	assert.ErrorIs(t, err, errNativeCredentialInvalid)
}

func TestNativeCredential_AuthenticatesExactlyResolvedDevice(t *testing.T) {
	credential, hash, err := newNativeCredential()
	require.NoError(t, err)
	deviceA := uuid.New()
	deviceB := uuid.New()
	previousPool := db.Pool
	t.Cleanup(func() { db.Pool = previousPool })
	db.Pool = &MockDB{QueryRowFunc: func(_ context.Context, sql string, args ...any) pgx.Row {
		assert.Contains(t, sql, "ios_native_clients")
		assert.Equal(t, hash, args[0])
		return &MockRow{ScanFunc: func(dest ...any) error {
			*dest[0].(*uuid.UUID) = deviceA
			*dest[1].(*int64) = 12
			return nil
		}}
	}}

	auth, err := authenticateIOSNativeClient(context.Background(), nativeRequest(http.MethodGet, "/api/native/ios/policy?device_id="+deviceB.String(), credential))
	require.NoError(t, err)
	assert.Equal(t, deviceA, auth.DeviceID)
	assert.NotEqual(t, deviceB, auth.DeviceID)
	assert.EqualValues(t, 12, auth.DesiredRevision)
}

func TestNativeCredential_RejectsWrongOrRemovedDevice(t *testing.T) {
	credential, _, err := newNativeCredential()
	require.NoError(t, err)
	previousPool := db.Pool
	t.Cleanup(func() { db.Pool = previousPool })
	db.Pool = &MockDB{QueryRowFunc: func(_ context.Context, _ string, _ ...any) pgx.Row {
		// The production lookup includes d.removed_at IS NULL, so no row covers
		// both a wrong credential and a removed native binding.
		return &MockRow{ScanFunc: func(_ ...any) error { return pgx.ErrNoRows }}
	}}

	_, err = authenticateIOSNativeClient(context.Background(), nativeRequest(http.MethodGet, "/api/native/ios/policy", credential))
	assert.ErrorIs(t, err, errNativeCredentialInvalid)
}

func TestValidateNativeIOSStatus_BoundsClientOwnedFieldsAndRevision(t *testing.T) {
	desired := int64(8)
	version := "1.2.3"
	status := "authorized"
	enforcement := "active"
	result := "applied"
	code := "managed_settings_apply_failed"
	apns := "0123456789abcdef0123456789abcdef"
	validated, err := validateNativeIOSStatus(nativeIOSStatusRequest{
		ClientVersion:             &version,
		FamilyControlsStatus:      &status,
		EnforcementStatus:         &enforcement,
		LastAppliedPolicyRevision: &desired,
		LastApplyResult:           &result,
		ErrorCode:                 &code,
		APNSToken:                 &apns,
	}, desired)
	require.NoError(t, err)
	assert.Equal(t, "1.2.3", *validated.ClientVersion)

	future := desired + 1
	_, err = validateNativeIOSStatus(nativeIOSStatusRequest{LastAppliedPolicyRevision: &future}, desired)
	assert.Error(t, err)
	badStatus := "teacher_override"
	_, err = validateNativeIOSStatus(nativeIOSStatusRequest{FamilyControlsStatus: &badStatus}, desired)
	assert.Error(t, err)
	badAPNS := "not allowed!"
	_, err = validateNativeIOSStatus(nativeIOSStatusRequest{APNSToken: &badAPNS}, desired)
	assert.Error(t, err)
}

func TestNativeStatusUpdate_PersistsOnlyAuthenticatedDeviceState(t *testing.T) {
	deviceA := uuid.New()
	version := "1.2.3"
	applied := int64(4)
	previousPool := db.Pool
	t.Cleanup(func() { db.Pool = previousPool })
	db.Pool = &MockDB{ExecFunc: func(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
		assert.Contains(t, sql, "UPDATE ios_native_clients")
		assert.Equal(t, deviceA, args[0])
		assert.Equal(t, &version, args[1])
		assert.Equal(t, &applied, args[4])
		return pgconn.NewCommandTag("UPDATE 1"), nil
	}}
	require.NoError(t, nativeStatusUpdate(context.Background(), nativeIOSAuth{DeviceID: deviceA, DesiredRevision: 5}, nativeIOSStatusRequest{
		ClientVersion:             &version,
		LastAppliedPolicyRevision: &applied,
		PolicySyncSucceeded:       true,
	}))
}

func TestNativeStatusUpdate_RejectsARevokedBindingRace(t *testing.T) {
	previousPool := db.Pool
	t.Cleanup(func() { db.Pool = previousPool })
	db.Pool = &MockDB{ExecFunc: func(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
		return pgconn.NewCommandTag("UPDATE 0"), nil
	}}

	err := nativeStatusUpdate(context.Background(), nativeIOSAuth{DeviceID: uuid.New()}, nativeIOSStatusRequest{})
	assert.ErrorIs(t, err, errNativeCredentialInvalid)
}

func TestIOSDeviceStatus_DoesNotSerializeCredentialMaterial(t *testing.T) {
	status := iosDeviceStatus{
		NativeAppState:        "installed",
		FamilyControls:        "authorized",
		Enforcement:           "active",
		DesiredPolicyRevision: 7,
		APNsRegistered:        true,
	}
	encoded, err := json.Marshal(status)
	require.NoError(t, err)
	assert.Contains(t, string(encoded), `"native_app_state":"installed"`)
	assert.NotContains(t, string(encoded), "credential")
	assert.NotContains(t, string(encoded), "apns_token")
}

func TestNativeIOSPolicy_ExcludesExpiredTemporaryAndUnsupportedRules(t *testing.T) {
	now := time.Date(2026, 8, 14, 10, 0, 0, 0, time.UTC)
	t.Setenv("IOS_NATIVE_APP_BUNDLE_ID", "com.vidi.native")
	past := now.Add(-time.Minute)
	future := now.Add(time.Hour)
	policy, err := nativeIOSAppBlockPolicyFromResolved(&AppBlockPolicy{
		Revision: 9,
		Platform: appBlockIOS,
		Apps: []AppBlockAppPolicy{
			{PackageName: "com.example.always", AlwaysBlock: true},
			{PackageName: "dev.ilgax.vidi", AlwaysBlock: true},
			{PackageName: "com.vidi.native", AlwaysBlock: true},
			{PackageName: "com.example.future", TemporaryBlockUntil: &future},
			{PackageName: "com.example.expired", TemporaryBlockUntil: &past},
			{PackageName: "com.example.unsupported", DailyAllowanceMS: ptrInt64(30000)},
		},
	}, now)
	require.NoError(t, err)
	assert.EqualValues(t, 9, policy.Revision)
	assert.Equal(t, now, policy.ServerTime)
	require.Len(t, policy.Apps, 2)
	assert.Equal(t, "com.example.always", policy.Apps[0].Identifier)
	assert.Equal(t, "com.example.future", policy.Apps[1].Identifier)
	assert.Equal(t, future, *policy.Apps[1].TemporaryBlockUntil)
}

func TestIOSNativeAppConfig_IsOptionalUntilBothAppStoreSettingsExist(t *testing.T) {
	t.Setenv("IOS_NATIVE_APP_STORE_ID", "")
	t.Setenv("IOS_NATIVE_APP_BUNDLE_ID", "")
	_, enabled, err := iosNativeAppConfigFromEnv()
	require.NoError(t, err)
	assert.False(t, enabled)

	t.Setenv("IOS_NATIVE_APP_STORE_ID", "123456789")
	_, _, err = iosNativeAppConfigFromEnv()
	assert.Error(t, err)

	t.Setenv("IOS_NATIVE_APP_BUNDLE_ID", "com.vidi.native")
	t.Setenv("IOS_NATIVE_API_BASE", "http://core.example.test")
	_, _, err = iosNativeAppConfigFromEnv()
	assert.Error(t, err)
}

func TestNativeCredentialRateLimitKey_HashesBearerCredential(t *testing.T) {
	credential := strings.Repeat("a", 48)
	key := nativeCredentialRateLimitKey(nativeRequest(http.MethodGet, "/", credential))
	assert.Equal(t, "native-credential:"+nativeCredentialHash(credential), key)
	assert.NotContains(t, key, credential)
}

func ptrInt64(value int64) *int64 { return &value }

func TestRotateIOSNativeCredential_StagesPendingWithoutReplacingCurrent(t *testing.T) {
	deviceID := uuid.New()
	var capturedSQL string
	var capturedArgs []any
	previousPool := db.Pool
	t.Cleanup(func() { db.Pool = previousPool })
	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, args ...any) pgx.Row {
			assert.Contains(t, sql, "pending_credential_hash IS NOT NULL")
			var hasPending bool
			return &MockRow{ScanFunc: func(dest ...any) error {
				*dest[0].(*bool) = hasPending
				return nil
			}}
		},
		ExecFunc: func(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
			capturedSQL = sql
			capturedArgs = args
			return pgconn.NewCommandTag("INSERT 0 1"), nil
		},
	}

	_, err := rotateIOSNativeCredential(context.Background(), deviceID)
	require.NoError(t, err)

	assert.Contains(t, capturedSQL, "pending_credential_hash")
	assert.Contains(t, capturedSQL, "pending_credential_hash IS NULL")
	assert.NotContains(t, capturedSQL, "previous_credential_hash")
	assert.Equal(t, deviceID, capturedArgs[0])
	assert.Len(t, capturedArgs[1].(string), 64)
}

func TestRotateIOSNativeCredential_RefusesToOverwriteExistingPending(t *testing.T) {
	deviceID := uuid.New()
	previousPool := db.Pool
	t.Cleanup(func() { db.Pool = previousPool })
	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, _ string, _ ...any) pgx.Row {
			return &MockRow{ScanFunc: func(dest ...any) error {
				*dest[0].(*bool) = true
				return nil
			}}
		},
		ExecFunc: func(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
			t.Fatal("must not stage a replacement when a pending credential already exists")
			return pgconn.NewCommandTag("INSERT 0 1"), nil
		},
	}

	_, err := rotateIOSNativeCredential(context.Background(), deviceID)
	assert.ErrorIs(t, err, errNativeCredentialRotationPending)
}

func TestRotateIOSNativeCredential_NoPendingButInsertAffectedZeroRows(t *testing.T) {
	deviceID := uuid.New()
	previousPool := db.Pool
	t.Cleanup(func() { db.Pool = previousPool })
	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, _ string, _ ...any) pgx.Row {
			return &MockRow{ScanFunc: func(dest ...any) error {
				*dest[0].(*bool) = false
				return nil
			}}
		},
		ExecFunc: func(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
			return pgconn.NewCommandTag("INSERT 0 0"), nil
		},
	}

	_, err := rotateIOSNativeCredential(context.Background(), deviceID)
	assert.ErrorIs(t, err, errNativeCredentialRotationPending)
}

func TestPromoteIOSNativeCredential_MovesCurrentToPreviousGrace(t *testing.T) {
	deviceID := uuid.New()
	var capturedSQLs []string
	previousPool := db.Pool
	t.Cleanup(func() { db.Pool = previousPool })
	db.Pool = &MockDB{ExecFunc: func(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
		capturedSQLs = append(capturedSQLs, sql)
		return pgconn.NewCommandTag("UPDATE 1"), nil
	}}

	require.NoError(t, promoteIOSNativeCredential(context.Background(), deviceID, nativeCredentialHash("pending")))

	joined := strings.Join(capturedSQLs, "\n")
	assert.Contains(t, joined, "previous_credential_hash = credential_hash")
	assert.Contains(t, joined, "credential_hash = pending_credential_hash")
	assert.Contains(t, joined, "pending_credential_hash = NULL")
	assert.Contains(t, joined, "pg_advisory_xact_lock")
}

func TestPromoteIOSNativeCredential_ZeroRowsAffectedReturnsInvalid(t *testing.T) {
	deviceID := uuid.New()
	previousPool := db.Pool
	t.Cleanup(func() { db.Pool = previousPool })
	db.Pool = &MockDB{ExecFunc: func(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
		if strings.Contains(sql, "pg_advisory_xact_lock") {
			return pgconn.NewCommandTag("SELECT 1"), nil
		}
		return pgconn.NewCommandTag("UPDATE 0"), nil
	}}

	err := promoteIOSNativeCredential(context.Background(), deviceID, nativeCredentialHash("pending"))
	assert.ErrorIs(t, err, errNativeCredentialInvalid)
}

func TestAuthenticateIOSNativeClient_PromotesPendingCredential(t *testing.T) {
	deviceID := uuid.New()
	pending := "pending-credential-value-abcdefghijklmnop"
	pendingHash := nativeCredentialHash(pending)

	var updateSQL string
	var updateArgs []any
	previousPool := db.Pool
	t.Cleanup(func() { db.Pool = previousPool })
	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, args ...any) pgx.Row {
			assert.Contains(t, sql, "pending_credential_hash")
			assert.Equal(t, pendingHash, args[0])
			return &MockRow{ScanFunc: func(dest ...any) error {
				*dest[0].(*uuid.UUID) = deviceID
				*dest[1].(*int64) = 7
				*dest[2].(**string) = nil // current hash nil
				*dest[3].(**string) = &pendingHash
				return nil
			}}
		},
		ExecFunc: func(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
			updateSQL = sql
			updateArgs = args
			return pgconn.NewCommandTag("UPDATE 1"), nil
		},
	}

	auth, err := authenticateIOSNativeClient(context.Background(), nativeRequest(http.MethodGet, "/api/native/ios/policy", pending))
	require.NoError(t, err)
	assert.Equal(t, deviceID, auth.DeviceID)
	assert.EqualValues(t, 7, auth.DesiredRevision)
	assert.Contains(t, updateSQL, "credential_hash = pending_credential_hash")
	assert.Equal(t, pendingHash, updateArgs[1])
}

func TestAuthenticateIOSNativeClient_PromotionZeroRowsRereadsCurrentAndSucceeds(t *testing.T) {
	deviceID := uuid.New()
	pending := "pending-credential-value-abcdefghijklmnop"
	pendingHash := nativeCredentialHash(pending)

	previousPool := db.Pool
	t.Cleanup(func() { db.Pool = previousPool })
	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			if strings.Contains(sql, "pending_credential_hash") {
				// Initial lookup: seen as pending.
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(*uuid.UUID) = deviceID
					*dest[1].(*int64) = 7
					*dest[2].(**string) = nil
					*dest[3].(**string) = &pendingHash
					return nil
				}}
			}
			// Re-read after promotion affected zero rows: now current.
			return &MockRow{ScanFunc: func(dest ...any) error {
				*dest[0].(**string) = &pendingHash
				*dest[1].(*bool) = false
				return nil
			}}
		},
		ExecFunc: func(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
			if strings.Contains(sql, "pg_advisory_xact_lock") {
				return pgconn.NewCommandTag("SELECT 1"), nil
			}
			return pgconn.NewCommandTag("UPDATE 0"), nil
		},
	}

	auth, err := authenticateIOSNativeClient(context.Background(), nativeRequest(http.MethodGet, "/api/native/ios/policy", pending))
	require.NoError(t, err)
	assert.Equal(t, deviceID, auth.DeviceID)
	assert.EqualValues(t, 7, auth.DesiredRevision)
}

func TestAuthenticateIOSNativeClient_PromotionZeroRowsRereadsAndRejectsIfNotCurrent(t *testing.T) {
	deviceID := uuid.New()
	pending := "pending-credential-value-abcdefghijklmnop"
	pendingHash := nativeCredentialHash(pending)
	other := "other-credential-value-abcdefghijklmnop"
	otherHash := nativeCredentialHash(other)

	previousPool := db.Pool
	t.Cleanup(func() { db.Pool = previousPool })
	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			if strings.Contains(sql, "pending_credential_hash") {
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(*uuid.UUID) = deviceID
					*dest[1].(*int64) = 7
					*dest[2].(**string) = nil
					*dest[3].(**string) = &pendingHash
					return nil
				}}
			}
			// Re-read shows a different hash is now current (or none).
			return &MockRow{ScanFunc: func(dest ...any) error {
				*dest[0].(**string) = &otherHash
				*dest[1].(*bool) = false
				return nil
			}}
		},
		ExecFunc: func(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
			if strings.Contains(sql, "pg_advisory_xact_lock") {
				return pgconn.NewCommandTag("SELECT 1"), nil
			}
			return pgconn.NewCommandTag("UPDATE 0"), nil
		},
	}

	_, err := authenticateIOSNativeClient(context.Background(), nativeRequest(http.MethodGet, "/api/native/ios/policy", pending))
	assert.ErrorIs(t, err, errNativeCredentialInvalid)
}

func TestAuthenticateIOSNativeClient_CurrentCredentialDoesNotPromote(t *testing.T) {
	deviceID := uuid.New()
	current := "current-credential-value-abcdefghijklmn"
	currentHash := nativeCredentialHash(current)

	promotionCalled := false
	previousPool := db.Pool
	t.Cleanup(func() { db.Pool = previousPool })
	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, _ string, _ ...any) pgx.Row {
			return &MockRow{ScanFunc: func(dest ...any) error {
				*dest[0].(*uuid.UUID) = deviceID
				*dest[1].(*int64) = 7
				*dest[2].(**string) = &currentHash
				*dest[3].(**string) = nil // no pending
				return nil
			}}
		},
		ExecFunc: func(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
			promotionCalled = true
			return pgconn.NewCommandTag("UPDATE 1"), nil
		},
	}

	auth, err := authenticateIOSNativeClient(context.Background(), nativeRequest(http.MethodGet, "/api/native/ios/policy", current))
	require.NoError(t, err)
	assert.Equal(t, deviceID, auth.DeviceID)
	assert.False(t, promotionCalled, "current credential must not trigger promotion")
}

func TestAssociateIOSNativeCredentialCommand_TiedToExactHash(t *testing.T) {
	deviceID := uuid.New()
	cmdUUID := uuid.New()
	hash := nativeCredentialHash("pending")

	var capturedArgs []any
	previousPool := db.Pool
	t.Cleanup(func() { db.Pool = previousPool })
	db.Pool = &MockDB{ExecFunc: func(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
		assert.Contains(t, sql, "pending_credential_hash = $2")
		assert.Contains(t, sql, "pending_credential_command_uuid IS NULL")
		capturedArgs = args
		return pgconn.NewCommandTag("UPDATE 1"), nil
	}}

	require.NoError(t, associateIOSNativeCredentialCommand(context.Background(), deviceID, hash, cmdUUID))
	assert.Equal(t, deviceID, capturedArgs[0])
	assert.Equal(t, hash, capturedArgs[1])
	assert.Equal(t, cmdUUID, capturedArgs[2])
}

func TestAssociateIOSNativeCredentialCommand_ZeroRowsReported(t *testing.T) {
	deviceID := uuid.New()
	cmdUUID := uuid.New()
	hash := nativeCredentialHash("pending")

	previousPool := db.Pool
	t.Cleanup(func() { db.Pool = previousPool })
	db.Pool = &MockDB{ExecFunc: func(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
		return pgconn.NewCommandTag("UPDATE 0"), nil
	}}

	err := associateIOSNativeCredentialCommand(context.Background(), deviceID, hash, cmdUUID)
	assert.ErrorIs(t, err, errNativeCredentialPendingStateChanged)
}

func TestClearIOSNativePendingCredential_ExactHashOnly(t *testing.T) {
	deviceID := uuid.New()
	hash := nativeCredentialHash("pending")
	wrongHash := nativeCredentialHash("other")

	var capturedArgs []any
	previousPool := db.Pool
	t.Cleanup(func() { db.Pool = previousPool })
	db.Pool = &MockDB{ExecFunc: func(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
		if strings.Contains(sql, "pg_advisory_xact_lock") {
			return pgconn.NewCommandTag("SELECT 1"), nil
		}
		assert.NotContains(t, sql, "SET credential_hash")
		assert.NotContains(t, sql, "previous_credential_hash")
		assert.Contains(t, sql, "pending_credential_hash = NULL")
		capturedArgs = args
		return pgconn.NewCommandTag("UPDATE 1"), nil
	}}

	require.NoError(t, clearIOSNativePendingCredential(context.Background(), deviceID, hash, nil))
	assert.Equal(t, deviceID, capturedArgs[0])
	assert.Equal(t, hash, capturedArgs[1])

	// Wrong hash must not clear.
	db.Pool = &MockDB{ExecFunc: func(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
		if strings.Contains(sql, "pg_advisory_xact_lock") {
			return pgconn.NewCommandTag("SELECT 1"), nil
		}
		return pgconn.NewCommandTag("UPDATE 0"), nil
	}}
	err := clearIOSNativePendingCredential(context.Background(), deviceID, wrongHash, nil)
	assert.ErrorIs(t, err, errNativeCredentialPendingStateChanged)
}

func TestClearIOSNativePendingCredential_WithCommandUUIDGuard(t *testing.T) {
	deviceID := uuid.New()
	hash := nativeCredentialHash("pending")
	cmdUUID := uuid.New()

	var capturedArgs []any
	previousPool := db.Pool
	t.Cleanup(func() { db.Pool = previousPool })
	db.Pool = &MockDB{ExecFunc: func(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
		if strings.Contains(sql, "pg_advisory_xact_lock") {
			return pgconn.NewCommandTag("SELECT 1"), nil
		}
		assert.Contains(t, sql, "pending_credential_command_uuid = $3")
		capturedArgs = args
		return pgconn.NewCommandTag("UPDATE 1"), nil
	}}

	require.NoError(t, clearIOSNativePendingCredential(context.Background(), deviceID, hash, &cmdUUID))
	assert.Equal(t, cmdUUID, capturedArgs[2])
}

func TestClearIOSNativePendingCredentialByCommand_StaleCommandDoesNotClear(t *testing.T) {
	deviceID := uuid.New()
	cmdUUID := uuid.New()

	previousPool := db.Pool
	t.Cleanup(func() { db.Pool = previousPool })
	db.Pool = &MockDB{ExecFunc: func(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
		if strings.Contains(sql, "pg_advisory_xact_lock") {
			return pgconn.NewCommandTag("SELECT 1"), nil
		}
		assert.Contains(t, sql, "pending_credential_command_uuid = $2")
		// The associated command UUID does not match cmdUUID.
		return pgconn.NewCommandTag("UPDATE 0"), nil
	}}

	err := clearIOSNativePendingCredentialByCommand(context.Background(), deviceID, cmdUUID)
	assert.ErrorIs(t, err, errNativeCredentialPendingStateChanged)
}

func TestClearIOSNativePendingForFailedCommand_ClearsMatchingPurpose(t *testing.T) {
	deviceID := uuid.New()
	cmdUUID := uuid.New()

	previousPool := db.Pool
	t.Cleanup(func() { db.Pool = previousPool })
	var cleared bool
	db.Pool = &MockDB{ExecFunc: func(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
		if strings.Contains(sql, "pg_advisory_xact_lock") {
			return pgconn.NewCommandTag("SELECT 1"), nil
		}
		if strings.Contains(sql, "pending_credential_command_uuid = $2") {
			cleared = true
			return pgconn.NewCommandTag("UPDATE 1"), nil
		}
		return pgconn.NewCommandTag("OK"), nil
	}}

	cmd := mdmCommandRow{DeviceID: deviceID, CommandUUID: cmdUUID, Purpose: CommandPurposeNativeAppConfig}
	require.NoError(t, clearNativePendingForFailedCommand(context.Background(), cmd))
	assert.True(t, cleared)
}

func TestClearIOSNativePendingForFailedCommand_NonCredentialPurposeNoop(t *testing.T) {
	deviceID := uuid.New()
	cmdUUID := uuid.New()

	previousPool := db.Pool
	t.Cleanup(func() { db.Pool = previousPool })
	mutated := false
	db.Pool = &MockDB{ExecFunc: func(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
		if strings.Contains(sql, "pending_credential_hash") {
			mutated = true
		}
		return pgconn.NewCommandTag("OK"), nil
	}}

	cmd := mdmCommandRow{DeviceID: deviceID, CommandUUID: cmdUUID, Purpose: CommandPurposeProfileList}
	require.NoError(t, clearNativePendingForFailedCommand(context.Background(), cmd))
	assert.False(t, mutated)
}
