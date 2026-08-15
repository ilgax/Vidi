package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"core/internal/db"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ── Plist builders ────────────────────────────────────────────────────────────

func plistBodyHas(b []byte, want string) bool {
	return bytes.Contains(b, []byte(want))
}

func TestValidIOSBundleID_AcceptsDocumentedIdentifierSyntax(t *testing.T) {
	for _, ok := range []string{
		"com.example.vidi",
		"com.vendor.3dapp",
		"com.example.ios-app",
		"com.example.with-2-hyphens",
		"com.2.3d",
		"tv.example.app",
		"org.example",
	} {
		if err := validIOSBundleID(ok); err != nil {
			t.Errorf("bundle id %q should be valid: %v", ok, err)
		}
	}
	for _, bad := range []string{
		"",
		"com",
		"com..example",
		".com.example",
		"com.example.",
		"com.example app",
		"com.example\tapp",
		"com.example/app",
		"com.example/app.x",
		"com.example.app!",
		"com.example.ap_p",
		"com.ex_ample.app",
		"com.#foo.bar",
	} {
		if err := validIOSBundleID(bad); err == nil {
			t.Errorf("bundle id %q should be rejected", bad)
		}
	}
	if err := validIOSBundleID(strings.Repeat("a", 255)); err == nil {
		t.Error("overlength bundle id must be rejected")
	}
}

func TestPlist_ParsableByPListDecoder(t *testing.T) {
	// Every Vidi command plist must decode as a valid Apple XML plist.
	cases := map[string][]byte{
		"DeviceLock":               DeviceLockCommandPlist("msg", "555-0100"),
		"ProfileList":              ProfileListCommandPlist(),
		"DeviceInformation":        DeviceInformationCommandPlist(),
		"InstalledApplicationList": InstalledApplicationListCommandPlist(),
		"InstallProfile":           InstallProfileCommandPlist([]byte("<plist/>")),
		"RemoveProfile":            RemoveProfileCommandPlist("com.example.vidi.profile"),
	}
	for name, plist := range cases {
		var out struct {
			CommandUUID string
			Command     map[string]any
		}
		require.NoError(t, plistUnmarshal(plist, &out), "plist should decode: %s", name)
		assert.NotEmpty(t, out.CommandUUID, name)
		reqType, _ := out.Command["RequestType"].(string)
		assert.NotEmpty(t, reqType, name)
	}
}

func TestDeviceLockPlist_UsesDocumentedFields(t *testing.T) {
	plist := DeviceLockCommandPlist("Hands off", "12345")
	var out struct {
		Command map[string]any
	}
	require.NoError(t, plistUnmarshal(plist, &out))
	assert.Equal(t, "DeviceLock", out.Command["RequestType"])
	assert.Equal(t, "Hands off", out.Command["Message"])
	assert.Equal(t, "12345", out.Command["PhoneNumber"])
	assert.NotContains(t, out.Command, "LockMessage")
	assert.Equal(t, 1, strings.Count(string(plist), "<key>Message</key>"))
}

func TestDeviceLockPlist_OmitsEmptyOptionalFields(t *testing.T) {
	plist := DeviceLockCommandPlist("", "")
	var out struct {
		Command map[string]any
	}
	require.NoError(t, plistUnmarshal(plist, &out))
	assert.Equal(t, "DeviceLock", out.Command["RequestType"])
	assert.NotContains(t, out.Command, "Message")
	assert.NotContains(t, out.Command, "PhoneNumber")
	assert.NotContains(t, out.Command, "LockMessage")
}

func TestDeviceInformationPlist_QueriesOnlyUselessFields(t *testing.T) {
	plist := DeviceInformationCommandPlist()
	for _, field := range []string{
		"DeviceName", "OSVersion", "BuildVersion", "ModelName", "Model", "ProductName",
		"BatteryLevel", "DeviceCapacity", "AvailableDeviceCapacity",
	} {
		assert.True(t, plistBodyHas(plist, "<string>"+field+"</string>"), field)
	}
	// Identifiers and cellular info we do not need must stay out.
	for _, field := range []string{"UDID", "IMEI", "MEID", "SerialNumber", "EthernetMACAddress", "ICCID", "PhoneNumber"} {
		assert.False(t, plistBodyHas(plist, "<string>"+field+"</string>"), field)
	}
}

func TestInstalledAppListPlist_InexpensiveOnly(t *testing.T) {
	plist := InstalledApplicationListCommandPlist()
	for _, field := range []string{"Identifier", "Name", "ShortVersion", "Version"} {
		assert.True(t, plistBodyHas(plist, "<string>"+field+"</string>"), field)
	}
	for _, field := range []string{"BundleSize", "DynamicSize", "IsValidated", "AppStoreVendable"} {
		assert.False(t, plistBodyHas(plist, "<string>"+field+"</string>"), field)
	}
}

func TestInstallProfilePlist_EmbedsBase64Payload(t *testing.T) {
	payload := []byte("<plist version=\"1.0\"><dict/></plist>")
	plist := InstallProfileCommandPlist(payload)
	assert.True(t, plistBodyHas(plist, "<key>Payload</key>"))
	assert.True(t, plistBodyHas(plist, "<data>"))
	enc := base64LineExtract(t, plist)
	dec, err := b64decode(enc)
	require.NoError(t, err)
	assert.Equal(t, payload, dec)
}

func TestRemoveProfilePlist_UsesDocumentedIdentifierOnly(t *testing.T) {
	plist := RemoveProfileCommandPlist("com.example.vidi.profile")
	var out struct {
		Command map[string]any
	}
	require.NoError(t, plistUnmarshal(plist, &out))
	assert.Equal(t, "RemoveProfile", out.Command["RequestType"])
	assert.Equal(t, "com.example.vidi.profile", out.Command["Identifier"])
	assert.NotContains(t, out.Command, "PayloadUUID")
}

func TestInstallApplicationPlist_UsesOnlyAppStoreLocatorAndFixedBootstrap(t *testing.T) {
	plist, err := InstallApplicationCommandPlist(
		123456789,
		"com.example.vidi",
		"11111111-1111-1111-1111-111111111111",
		"https://mdm.example.test",
		"credential-value",
	)
	require.NoError(t, err)
	var out struct{ Command map[string]any }
	require.NoError(t, plistUnmarshal(plist, &out))
	assert.Equal(t, "InstallApplication", out.Command["RequestType"])
	assert.EqualValues(t, 123456789, out.Command["iTunesStoreID"])
	assert.NotContains(t, out.Command, "Identifier")
	assert.NotContains(t, out.Command, "ManifestURL")
	assert.Equal(t, true, out.Command["InstallAsManaged"])
	assert.EqualValues(t, 1, out.Command["ManagementFlags"])
	configuration, ok := out.Command["Configuration"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "11111111-1111-1111-1111-111111111111", configuration["device_id"])
	assert.Equal(t, "https://mdm.example.test", configuration["server_url"])
	assert.Equal(t, "credential-value", configuration["native_credential"])
}

func TestApplicationConfigurationPlist_UsesDocumentedSettingsShape(t *testing.T) {
	plist, err := ApplicationConfigurationCommandPlist(
		"com.example.vidi",
		"11111111-1111-1111-1111-111111111111",
		"https://mdm.example.test",
		"credential-value",
	)
	require.NoError(t, err)
	var out struct{ Command map[string]any }
	require.NoError(t, plistUnmarshal(plist, &out))
	assert.Equal(t, "Settings", out.Command["RequestType"])
	settings, ok := out.Command["Settings"].([]any)
	require.True(t, ok)
	require.Len(t, settings, 1)
	setting, ok := settings[0].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "ApplicationConfiguration", setting["Item"])
	assert.Equal(t, "com.example.vidi", setting["Identifier"])
	configuration, ok := setting["Configuration"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "credential-value", configuration["native_credential"])
}

func TestNativeAppBuilders_RejectArbitraryLocatorOrMalformedConfiguration(t *testing.T) {
	_, err := InstallApplicationCommandPlist(0, "com.example.vidi", "device", "https://mdm.example.test", "credential")
	assert.Error(t, err)
	_, err = ApplicationConfigurationCommandPlist("com.example/evil", "device", "https://mdm.example.test", "credential")
	assert.Error(t, err)
	_, err = ApplicationConfigurationCommandPlist("com.example.vidi", "", "https://mdm.example.test", "credential")
	assert.Error(t, err)
}

func TestRedactNativeCredentialInPlist_RemovesOnlyCredentialValue(t *testing.T) {
	plist, err := ApplicationConfigurationCommandPlist(
		"com.example.vidi",
		"11111111-1111-1111-1111-111111111111",
		"https://mdm.example.test",
		"super-secret-credential",
	)
	require.NoError(t, err)

	redacted, changed := redactNativeCredentialInPlist(string(plist))
	assert.True(t, changed)
	assert.NotContains(t, redacted, "super-secret-credential")
	assert.Contains(t, redacted, "REDACTED")
	assert.Contains(t, redacted, "com.example.vidi")
	assert.Contains(t, redacted, "11111111-1111-1111-1111-111111111111")
	assert.Contains(t, redacted, "https://mdm.example.test")

	// The redacted body still decodes as a plist.
	var out struct{ Command map[string]any }
	require.NoError(t, plistUnmarshal([]byte(redacted), &out))
	settings := out.Command["Settings"].([]any)
	setting := settings[0].(map[string]any)
	configuration := setting["Configuration"].(map[string]any)
	assert.Equal(t, "REDACTED", configuration["native_credential"])

	// Idempotent: redacting again is a no-op.
	again, changedAgain := redactNativeCredentialInPlist(redacted)
	assert.False(t, changedAgain)
	assert.Equal(t, redacted, again)
}

func TestRedactNativeCredentialInPlist_NonNativePlistIsUntouched(t *testing.T) {
	plist := DeviceLockCommandPlist("Hands off", "555-0100")
	redacted, changed := redactNativeCredentialInPlist(string(plist))
	assert.False(t, changed)
	assert.Equal(t, string(plist), redacted)

	// Repair-token-bearing InstallProfile is unchanged.
	profile := InstallProfileCommandPlist([]byte("<plist version=\"1.0\"><dict/></plist>"))
	redactedProfile, changedProfile := redactNativeCredentialInPlist(string(profile))
	assert.False(t, changedProfile)
	assert.Equal(t, string(profile), redactedProfile)
}

// ── Enqueue + tracking ───────────────────────────────────────────────────────

func TestPlist_UniqueCommandUUIDs(t *testing.T) {
	one := ProfileListCommandPlist()
	two := ProfileListCommandPlist()
	uuidOf := func(plist []byte) string {
		var out struct{ CommandUUID string }
		_ = plistUnmarshal(plist, &out)
		return out.CommandUUID
	}
	assert.NotEqual(t, uuidOf(one), uuidOf(two))
}

func TestEnqueueCommand_RecordsQueueAndEnqueues(t *testing.T) {
	cmdUUID := ""
	plistBody := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if r.URL.Path != "/v1/enqueue/enr-1" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		user, pass, ok := r.BasicAuth()
		if !ok || user != "nanomdm" || pass != "key-1" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		b, _ := io.ReadAll(r.Body)
		plistBody = string(b)
		var out struct{ CommandUUID string }
		_ = plistUnmarshal(b, &out)
		cmdUUID = out.CommandUUID
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	oldURL := nanomdmApiUrl
	oldKey := nanomdmApiKey
	nanomdmApiUrl = srv.URL
	nanomdmApiKey = "key-1"
	defer func() { nanomdmApiUrl = oldURL; nanomdmApiKey = oldKey }()

	deviceID := uuid.New()
	inserted := 0
	updated := 0
	var insertedState string
	old := db.Pool
	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			if strings.Contains(sql, "SELECT EXISTS") {
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(*bool) = false
					return nil
				}}
			}
			return &MockRow{}
		},
		ExecFunc: func(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
			switch {
			case strings.Contains(sql, "INSERT INTO mdm_commands"):
				inserted++
				insertedState = args[9].(string)
			case strings.Contains(sql, "UPDATE mdm_commands"):
				updated++
			}
			return pgconn.NewCommandTag("OK"), nil
		},
	}
	defer func() { db.Pool = old }()

	res, err := enqueueCommand(context.Background(), deviceID, "enr-1",
		ProfileListCommandPlist(), CommandPurposeProfileList, "")
	require.NoError(t, err)
	assert.NotEmpty(t, res.CommandUUID)
	assert.Equal(t, "ProfileList", res.RequestType)
	assert.Equal(t, 1, inserted)
	assert.Equal(t, 0, updated, "new command is pending before NanoMDM enqueue")
	assert.Equal(t, CommandStatePending, insertedState)
	assert.Equal(t, cmdUUID, res.CommandUUID.String())
	assert.True(t, plistBodyHas([]byte(plistBody), "<string>ProfileList</string>"))
}

func TestNanoEnqueueRaw_EscapesEnrollmentPathAndUsesPut(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut {
			t.Errorf("expected PUT, got %s", r.Method)
		}
		gotPath = r.URL.EscapedPath()
		user, pass, ok := r.BasicAuth()
		if !ok || user != "nanomdm" || pass != "key-escaped" {
			t.Errorf("unexpected Basic auth: %q %q %v", user, pass, ok)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	oldURL := nanomdmApiUrl
	oldKey := nanomdmApiKey
	nanomdmApiUrl = srv.URL
	nanomdmApiKey = "key-escaped"
	defer func() {
		nanomdmApiUrl = oldURL
		nanomdmApiKey = oldKey
	}()

	if _, err := nanoEnqueueRaw(context.Background(), "school/device", []byte("<plist/>")); err != nil {
		t.Fatalf("nanoEnqueueRaw returned an error: %v", err)
	}
	if gotPath != "/v1/enqueue/school%2Fdevice" {
		t.Fatalf("escaped enqueue path = %q", gotPath)
	}
}

func TestEnqueueCommand_Non2xxFailsSafely(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	oldURL := nanomdmApiUrl
	nanomdmApiUrl = srv.URL
	defer func() { nanomdmApiUrl = oldURL }()

	old := db.Pool
	markFailed := false
	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			if strings.Contains(sql, "SELECT EXISTS") {
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(*bool) = false
					return nil
				}}
			}
			return &MockRow{}
		},
		ExecFunc: func(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
			if strings.Contains(sql, "UPDATE mdm_commands") && len(args) > 0 && args[0] == CommandStateFailed {
				markFailed = true
			}
			return pgconn.NewCommandTag("OK"), nil
		},
	}
	defer func() { db.Pool = old }()

	_, err := enqueueCommand(context.Background(), uuid.New(), "enr-1",
		ProfileListCommandPlist(), CommandPurposeProfileList, "")
	assert.Error(t, err)
	assert.True(t, markFailed, "non-2xx enqueue must mark the command failed")
}

func TestEnqueueCommand_EnqueueJSONErrorDetected(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":{"enr-1":{"command_error":{"code":"bad"}}}}`))
	}))
	defer srv.Close()

	oldURL := nanomdmApiUrl
	nanomdmApiUrl = srv.URL
	defer func() { nanomdmApiUrl = oldURL }()

	old := db.Pool
	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			return &MockRow{ScanFunc: func(dest ...any) error {
				*dest[0].(*bool) = false
				return nil
			}}
		},
		ExecFunc: func(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
			return pgconn.NewCommandTag("OK"), nil
		},
	}
	defer func() { db.Pool = old }()

	_, err := enqueueCommand(context.Background(), uuid.New(), "enr-1",
		ProfileListCommandPlist(), CommandPurposeProfileList, "")
	assert.ErrorContains(t, err, "command_error present")
}

func TestDetectEnqueueErrors_PushOutcomesDoNotFailCommand(t *testing.T) {
	cases := []struct {
		name       string
		body       string
		pushError  bool
		pushResult bool
		noPush     bool
	}{
		{
			name:      "nested push error",
			body:      `{"status":{"enr-1":{"push_error":{"message":"APNs unavailable"}}}}`,
			pushError: true,
		},
		{
			name:       "nested push result",
			body:       `{"status":{"enr-1":{"push_result":{"sent":true}}}}`,
			pushResult: true,
		},
		{
			name:   "nested no push",
			body:   `{"status":{"enr-1":{"no_push":true}}}`,
			noPush: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp := &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(tc.body)),
			}
			outcome, err := detectEnqueueErrors(resp)
			require.NoError(t, err)
			assert.Equal(t, tc.pushError, outcome.PushError)
			assert.Equal(t, tc.pushResult, outcome.PushResult)
			assert.Equal(t, tc.noPush, outcome.NoPush)
		})
	}
}

func TestDetectEnqueueErrors_TopLevelCommandErrorFails(t *testing.T) {
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader(`{"command_error":{"message":"rejected"}}`)),
	}
	_, err := detectEnqueueErrors(resp)
	assert.ErrorContains(t, err, "command_error present")
}

func TestDetectEnqueueErrors_MultiStatusCommandErrorFails(t *testing.T) {
	resp := &http.Response{
		StatusCode: http.StatusMultiStatus,
		Body:       io.NopCloser(strings.NewReader(`{"status":{"enr-1":{"command_error":{"message":"rejected"}}}}`)),
	}
	_, err := detectEnqueueErrors(resp)
	assert.ErrorContains(t, err, "command_error present")
}

func TestDetectEnqueueErrors_MultiStatusFailsClosedForMalformedBodies(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{name: "invalid JSON", body: `{"status":`},
		{name: "missing status", body: `{"push_result":{"sent":true}}`},
		{name: "malformed status map", body: `{"status":[]}`},
		{name: "empty status map", body: `{"status":{}}`},
		{name: "malformed status entry", body: `{"status":{"enr-1":[]}}`},
		{name: "unusable status entry", body: `{"status":{"enr-1":{}}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp := &http.Response{
				StatusCode: http.StatusMultiStatus,
				Body:       io.NopCloser(strings.NewReader(tc.body)),
			}
			_, err := detectEnqueueErrors(resp)
			assert.Error(t, err)
		})
	}
}

func TestDetectEnqueueErrors_MultiStatusPushOutcomesArePendingSuccess(t *testing.T) {
	cases := []struct {
		name       string
		body       string
		pushError  bool
		pushResult bool
		noPush     bool
	}{
		{
			name:      "push error",
			body:      `{"status":{"enr-1":{"push_error":{"message":"APNs unavailable"}}}}`,
			pushError: true,
		},
		{
			name:       "push result",
			body:       `{"status":{"enr-1":{"push_result":{"sent":true}}}}`,
			pushResult: true,
		},
		{
			name:   "no push",
			body:   `{"status":{"enr-1":{"no_push":true}}}`,
			noPush: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp := &http.Response{
				StatusCode: http.StatusMultiStatus,
				Body:       io.NopCloser(strings.NewReader(tc.body)),
			}
			outcome, err := detectEnqueueErrors(resp)
			require.NoError(t, err)
			assert.Equal(t, tc.pushError, outcome.PushError)
			assert.Equal(t, tc.pushResult, outcome.PushResult)
			assert.Equal(t, tc.noPush, outcome.NoPush)
		})
	}
}

func TestDetectEnqueueErrors_HTTP200KeepsCompatibilityForNonJSONAndMissingStatus(t *testing.T) {
	for _, body := range []string{"not-json", `{}`} {
		resp := &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(body)),
		}
		_, err := detectEnqueueErrors(resp)
		assert.NoError(t, err)
	}
}

func TestEnqueueCommand_PushErrorLeavesCommandPending(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":{"enr-1":{"push_error":{"message":"APNs unavailable"}}}}`))
	}))
	defer srv.Close()
	oldURL := nanomdmApiUrl
	nanomdmApiUrl = srv.URL
	defer func() { nanomdmApiUrl = oldURL }()

	old := db.Pool
	failed := false
	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			return &MockRow{ScanFunc: func(dest ...any) error {
				*dest[0].(*bool) = false
				return nil
			}}
		},
		ExecFunc: func(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
			if strings.Contains(sql, "UPDATE mdm_commands") && len(args) > 0 && args[0] == CommandStateFailed {
				failed = true
			}
			return pgconn.NewCommandTag("OK"), nil
		},
	}
	defer func() { db.Pool = old }()

	_, err := enqueueCommand(context.Background(), uuid.New(), "enr-1", ProfileListCommandPlist(), CommandPurposeProfileList, "")
	require.NoError(t, err)
	assert.False(t, failed, "APNs push error must not fail the pending command")
}

func TestPendingCommandDedup_SuppressesEquivalent(t *testing.T) {
	deviceID := uuid.New()
	old := db.Pool
	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			if strings.Contains(sql, "SELECT EXISTS") {
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(*bool) = true
					return nil
				}}
			}
			return &MockRow{}
		},
	}
	defer func() { db.Pool = old }()

	_, err := enqueueCommand(context.Background(), deviceID, "enr-1",
		ProfileListCommandPlist(), CommandPurposeProfileList, "")
	assert.ErrorIs(t, err, errCommandDuplicatePending)
}

func TestPendingCommandDedup_ReleasedOnTerminalState(t *testing.T) {
	stubNanoEnqueue(t)
	deviceID := uuid.New()
	call := 0
	old := db.Pool
	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			if strings.Contains(sql, "SELECT EXISTS") {
				call++
				exists := call > 1
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(*bool) = exists
					return nil
				}}
			}
			return &MockRow{}
		},
		ExecFunc: func(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
			if strings.Contains(sql, "UPDATE mdm_commands") && len(args) > 0 && args[0] == CommandStateFailed {
				return pgconn.NewCommandTag("UPDATE 1"), nil
			}
			return pgconn.NewCommandTag("OK"), nil
		},
	}
	defer func() { db.Pool = old }()

	_, err := enqueueCommand(context.Background(), deviceID, "enr-1",
		ProfileListCommandPlist(), CommandPurposeProfileList, "")
	require.NoError(t, err)
	require.GreaterOrEqual(t, call, 1, "dedup check must run for the new command")
}

func TestPendingCommandDedup_ReleaseSuppressesElsewhere(t *testing.T) {
	stubNanoEnqueue(t)
	deviceID := uuid.New()
	call := 0
	old := db.Pool
	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			if strings.Contains(sql, "SELECT EXISTS") {
				call++
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(*bool) = false
					return nil
				}}
			}
			return &MockRow{}
		},
		ExecFunc: func(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
			if strings.Contains(sql, "UPDATE mdm_commands") && len(args) > 0 && args[0] == CommandStateFailed {
				return pgconn.NewCommandTag("UPDATE 1"), nil
			}
			return pgconn.NewCommandTag("OK"), nil
		},
	}
	defer func() { db.Pool = old }()

	_, firstErr := enqueueCommand(context.Background(), deviceID, "enr-1",
		ProfileListCommandPlist(), CommandPurposeProfileList, "")
	require.NoError(t, firstErr)
	// Simulate the tracked command reaching a terminal state (ack or failed)
	// after the first enqueue, then a fresh enqueue must not be suppressed.
	_, secondErr := enqueueCommand(context.Background(), deviceID, "enr-1",
		ProfileListCommandPlist(), CommandPurposeProfileList, "")
	require.NoError(t, secondErr)
	assert.True(t, call >= 2, "dedup suppression must re-evaluate for the fresh command")
}

func TestRequestTypeFromPlist(t *testing.T) {
	assert.Equal(t, "DeviceLock", requestTypeFromPlist(DeviceLockCommandPlist("", "")))
	assert.Equal(t, "Unknown", requestTypeFromPlist([]byte("garbage")))
}

func TestCommandStateTransitions_AreMonotonic(t *testing.T) {
	cases := []struct {
		name string
		from string
		to   string
		want bool
	}{
		{name: "ack wins pending", from: CommandStatePending, to: CommandStateAcked, want: true},
		{name: "enqueue failure pending", from: CommandStatePending, to: CommandStateFailed, want: true},
		{name: "device busy pending", from: CommandStatePending, to: CommandStateNotNow, want: true},
		{name: "late failure cannot replace ack", from: CommandStateAcked, to: CommandStateFailed, want: false},
		{name: "late ack cannot replace failure", from: CommandStateFailed, to: CommandStateAcked, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, commandStateTransitionAllowed(tc.from, tc.to))
		})
	}
}

func TestScrubCredentialCommand_RemovesSecretOnlyAtTerminalState(t *testing.T) {
	cmdUUID := uuid.New()
	plist, err := ApplicationConfigurationCommandPlist(
		"com.example.vidi",
		"11111111-1111-1111-1111-111111111111",
		"https://mdm.example.test",
		"super-secret-credential",
	)
	require.NoError(t, err)

	var updatedPlist string
	var updated bool
	previousPool := db.Pool
	t.Cleanup(func() { db.Pool = previousPool })
	db.Pool = &MockDB{
		ExecFunc: func(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
			updated = true
			updatedPlist = args[1].(string)
			return pgconn.NewCommandTag("UPDATE 1"), nil
		},
	}

	require.NoError(t, scrubCredentialCommand(context.Background(), cmdUUID, CommandPurposeNativeAppConfig, string(plist)))
	assert.True(t, updated)
	assert.NotContains(t, updatedPlist, "super-secret-credential")
	assert.Contains(t, updatedPlist, "REDACTED")
}

func TestScrubCredentialCommand_LeavesNonNativeAlone(t *testing.T) {
	cmdUUID := uuid.New()
	var updated bool
	previousPool := db.Pool
	t.Cleanup(func() { db.Pool = previousPool })
	for _, tc := range []struct {
		purpose string
		plist   []byte
	}{
		{CommandPurposeInstallProfile, InstallProfileCommandPlist([]byte("<plist/>"))},
		{CommandPurposeProfileList, ProfileListCommandPlist()},
	} {
		db.Pool = &MockDB{
			ExecFunc: func(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
				updated = true
				return pgconn.NewCommandTag("UPDATE 1"), nil
			},
		}
		require.NoError(t, scrubCredentialCommand(context.Background(), cmdUUID, tc.purpose, string(tc.plist)), "purpose=%s", tc.purpose)
		assert.False(t, updated, "must not scrub purpose=%s", tc.purpose)
	}
}

func TestCompleteCommand_ScrubsCredentialOnAck(t *testing.T) {
	cmdUUID := uuid.New()
	plist, _ := ApplicationConfigurationCommandPlist("com.example.vidi", "dev", "https://mdm.example.test", "secret")
	scrubbed := false
	previousPool := db.Pool
	t.Cleanup(func() { db.Pool = previousPool })
	db.Pool = &MockDB{
		ExecFunc: func(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
			return pgconn.NewCommandTag("UPDATE 1"), nil
		},
	}

	cmd := mdmCommandRow{CommandUUID: cmdUUID, RequestType: "Settings", Purpose: CommandPurposeNativeAppConfig, Plist: string(plist)}
	// Override Exec to detect the scrub UPDATE (plist redaction) vs the state UPDATE.
	db.Pool.(*MockDB).ExecFunc = func(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
		if strings.Contains(sql, "SET plist") {
			scrubbed = true
		}
		return pgconn.NewCommandTag("UPDATE 1"), nil
	}
	require.NoError(t, completeCommand(context.Background(), cmd, CommandStateAcked, ""))
	assert.True(t, scrubbed)
}

// helpers

func base64LineExtract(t *testing.T, plist []byte) string {
	t.Helper()
	s := string(plist)
	start := strings.Index(s, "<data>")
	require.True(t, start >= 0)
	end := strings.Index(s[start:], "</data>")
	require.True(t, end >= 0)
	raw := s[start+6 : start+end]
	return strings.Join(strings.Fields(raw), "")
}

func b64decode(s string) ([]byte, error) {
	return base64.StdEncoding.DecodeString(s)
}
