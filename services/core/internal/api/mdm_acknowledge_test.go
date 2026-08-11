package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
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

// ── Real NanoMDM v0.9.0 command-report fixtures ──────────────────────────────
//
// These payloads mirror service/webhook/testdata/DeviceInformation.1.json
// and the shape produced by webhook.CommandAndReportResults at the pinned
// commit: {"acknowledge_event":{...,"raw_payload":"base64(plist)",
// "status":"Acknowledged"},...} with topic "mdm.Connect".

func ackEventBody(commandUUID, status, rawPlist string, withCommandUUID bool) string {
	uuidField := ""
	if withCommandUUID {
		uuidField = fmt.Sprintf(`"command_uuid":"%s",`, commandUUID)
	}
	return fmt.Sprintf(`{
		"acknowledge_event": {
			%s
			"ids":{"id":"66ADE930-5FDF-5EC4-8429-15640684C489","type":"Device"},
			"raw_payload":"%s",
			"status":%q
		},
		"created_at":"2026-08-08T00:00:00Z",
		"event_id":"fixture-1",
		"topic":"mdm.Connect"
	}`, uuidField, base64.StdEncoding.EncodeToString([]byte(rawPlist)), status)
}

func deviceInformationReport(commandUUID string) string {
	return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CommandUUID</key>
	<string>` + commandUUID + `</string>
	<key>QueryResponses</key>
	<dict>
		<key>DeviceName</key>
		<string>Test iPad</string>
		<key>OSVersion</key>
		<string>17.5.1</string>
		<key>BuildVersion</key>
		<string>21F90</string>
		<key>ModelName</key>
		<string>iPad</string>
		<key>ProductName</key>
		<string>iPad11,6</string>
		<key>Model</key>
		<string>iPad11,6</string>
		<key>BatteryLevel</key>
		<real>0.84</real>
		<key>DeviceCapacity</key>
		<real>109.0</real>
		<key>AvailableDeviceCapacity</key>
		<real>41.7</real>
	</dict>
	<key>Status</key>
	<string>Acknowledged</string>
	<key>UDID</key>
	<string>66ADE930-5FDF-5EC4-8429-15640684C489</string>
</dict>
</plist>`
}

func profileListReport(commandUUID string, profiles ...string) string {
	var inner strings.Builder
	for index, ident := range profiles {
		inner.WriteString(`<dict>
			<key>PayloadIdentifier</key>
			<string>` + ident + `</string>
			<key>PayloadDisplayName</key>
			<string>` + ident + `</string>
			<key>PayloadUUID</key>
			<string>fixture-profile-` + fmt.Sprint(index+1) + `</string>
			<key>PayloadVersion</key>
			<integer>1</integer>
		</dict>`)
	}
	return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CommandUUID</key>
	<string>` + commandUUID + `</string>
	<key>ProfileList</key>
	<array>` + inner.String() + `</array>
	<key>Status</key>
	<string>Acknowledged</string>
	<key>UDID</key>
	<string>66ADE930-5FDF-5EC4-8429-15640684C489</string>
</dict>
</plist>`
}

func profileListEntry(identifier, profileUUID, displayName, version string) string {
	var entry strings.Builder
	entry.WriteString(`<dict>
		<key>PayloadIdentifier</key>
		<string>` + identifier + `</string>
		<key>PayloadUUID</key>
		<string>` + profileUUID + `</string>`)
	if displayName != "" {
		entry.WriteString(`
		<key>PayloadDisplayName</key>
		<string>` + displayName + `</string>`)
	}
	if version != "" {
		entry.WriteString(`
		<key>PayloadVersion</key>
		<integer>` + version + `</integer>`)
	}
	entry.WriteString(`
	</dict>`)
	return entry.String()
}

func profileListReportWithEntries(commandUUID string, entries ...string) string {
	return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CommandUUID</key>
	<string>` + commandUUID + `</string>
	<key>ProfileList</key>
	<array>` + strings.Join(entries, "") + `</array>
	<key>Status</key>
	<string>Acknowledged</string>
</dict>
</plist>`
}

func installProfileReport(commandUUID string) string {
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CommandUUID</key><string>%s</string>
<key>Status</key><string>Acknowledged</string>
</dict></plist>`, commandUUID)
}

func installedAppsReport(commandUUID string) string {
	return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CommandUUID</key>
	<string>` + commandUUID + `</string>
	<key>InstalledApplicationList</key>
	<array>
		<dict>
			<key>Identifier</key>
			<string>com.apple.mobilesafari</string>
			<key>Name</key>
			<string>Safari</string>
			<key>ShortVersion</key>
			<string>17.5</string>
			<key>Version</key>
			<string>617.5</string>
		</dict>
	</array>
	<key>Status</key>
	<string>Acknowledged</string>
</dict>
</plist>`
}

func errorReport(commandUUID string) string {
	return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CommandUUID</key>
	<string>` + commandUUID + `</string>
	<key>ErrorChain</key>
	<array>
		<dict>
			<key>ErrorCode</key>
			<integer>-100</integer>
			<key>ErrorDomain</key>
			<string>MCPErrorDomain</string>
			<key>LocalizedDescription</key>
			<string>Profile install failed</string>
		</dict>
	</array>
	<key>Status</key>
	<string>Error</string>
</dict>
</plist>`
}

func notNowReport(commandUUID string) string {
	return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CommandUUID</key>
	<string>` + commandUUID + `</string>
	<key>Status</key>
	<string>NotNow</string>
</dict>
</plist>`
}

func statusOnlyReport(commandUUID, status string) string {
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CommandUUID</key><string>%s</string>
<key>Status</key><string>%s</string>
</dict></plist>`, commandUUID, status)
}

// commandRowID returns the device_id/uuid used by test mocks for a command.
func trackCommandRow(deviceID uuid.UUID, commandUUID string, purpose string) mdmCommandRow {
	requestType := "Unknown"
	switch purpose {
	case CommandPurposeDeviceInformation:
		requestType = "DeviceInformation"
	case CommandPurposeProfileList:
		requestType = "ProfileList"
	case CommandPurposeInstalledAppList:
		requestType = "InstalledApplicationList"
	case CommandPurposeWebClipInstall:
		requestType = "InstallProfile"
	case CommandPurposeWebClipRemove:
		requestType = "RemoveProfile"
	}
	return mdmCommandRow{
		ID:                uuid.New(),
		DeviceID:          deviceID,
		EnrollmentID:      "66ADE930-5FDF-5EC4-8429-15640684C489",
		CommandUUID:       uuid.MustParse(commandUUID),
		RequestType:       requestType,
		Purpose:           purpose,
		ProfileIdentifier: "com.vidi.repair.webclip",
		Plist:             string(ProfileListCommandPlist()),
		State:             CommandStatePending,
		DesiredRevision:   desiredRevisionForIdentifier("com.vidi.repair.webclip"),
		CreatedAt:         time.Now(),
	}
}

// mockAckPool returns a MockDB wired for handleAcknowledge + follow-up.
func mockAckPool(deviceID uuid.UUID, commandUUID string, purpose string) *MockDB {
	mock := &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			switch {
			case strings.Contains(sql, "FROM mdm_commands WHERE command_uuid"):
				return &MockRow{ScanFunc: func(dest ...any) error {
					row := trackCommandRow(deviceID, commandUUID, purpose)
					*dest[0].(*uuid.UUID) = row.ID
					*dest[1].(*uuid.UUID) = row.DeviceID
					*dest[2].(*string) = row.EnrollmentID
					*dest[3].(*uuid.UUID) = row.CommandUUID
					*dest[4].(*string) = row.RequestType
					*dest[5].(*string) = row.Purpose
					*dest[6].(*string) = row.ProfileIdentifier
					*dest[7].(*int64) = row.DesiredRevision
					*dest[8].(*string) = row.Plist
					*dest[9].(*string) = row.State
					*dest[10].(*time.Time) = row.CreatedAt
					*dest[11].(**time.Time) = nil
					*dest[12].(**string) = nil
					return nil
				}}
			}
			return &MockRow{}
		},
		ExecFunc: func(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
			return pgconn.NewCommandTag("OK"), nil
		},
	}
	return mock
}

func TestHandleAcknowledge_AcknowledgedCompletesCommand(t *testing.T) {
	deviceID := uuid.New()
	commandUUID := uuid.New().String()
	old := db.Pool
	db.Pool = mockAckPool(deviceID, commandUUID, CommandPurposeProfileList)
	defer func() { db.Pool = old }()

	updated := false
	db.Pool.(*MockDB).ExecFunc = func(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
		if strings.Contains(sql, "UPDATE mdm_commands") && len(args) > 0 && args[0] == CommandStateAcked {
			updated = true
		}
		return pgconn.NewCommandTag("OK"), nil
	}

	body := ackEventBody(commandUUID, "Acknowledged", profileListReport(commandUUID), true)
	err := handleAcknowledge(context.Background(), []byte(body), "66ADE930-5FDF-5EC4-8429-15640684C489")
	require.NoError(t, err)
	assert.True(t, updated, "acknowledged command must be marked acknowledged")
}

func TestHandleAcknowledge_ErrorRecordsFailure(t *testing.T) {
	deviceID := uuid.New()
	commandUUID := uuid.New().String()
	old := db.Pool
	db.Pool = mockAckPool(deviceID, commandUUID, CommandPurposeWebClipInstall)
	defer func() { db.Pool = old }()

	var failedMessage string
	db.Pool.(*MockDB).ExecFunc = func(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
		if strings.Contains(sql, "UPDATE mdm_commands") && len(args) > 0 && args[0] == CommandStateFailed {
			failedMessage = args[1].(string)
		}
		return pgconn.NewCommandTag("OK"), nil
	}

	body := ackEventBody(commandUUID, "Error", errorReport(commandUUID), true)
	require.NoError(t, handleAcknowledge(context.Background(), []byte(body), "66ADE930-5FDF-5EC4-8429-15640684C489"))
	assert.Contains(t, failedMessage, "Profile install failed")
}

func TestHandleAcknowledge_ErrorDoesNotApplyReportFollowUp(t *testing.T) {
	cases := []struct {
		name         string
		purpose      string
		forbiddenSQL string
	}{
		{
			name:         "ProfileList does not clear profiles",
			purpose:      CommandPurposeProfileList,
			forbiddenSQL: "mdm_profiles",
		},
		{
			name:         "InstalledApplicationList does not clear apps",
			purpose:      CommandPurposeInstalledAppList,
			forbiddenSQL: "mdm_installed_apps",
		},
		{
			name:         "DeviceInformation does not overwrite inventory",
			purpose:      CommandPurposeDeviceInformation,
			forbiddenSQL: "mdm_inventory",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			deviceID := uuid.New()
			commandUUID := uuid.New().String()
			mock := mockAckPool(deviceID, commandUUID, tc.purpose)
			followUpMutation := false
			mock.ExecFunc = func(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
				if strings.Contains(sql, tc.forbiddenSQL) {
					followUpMutation = true
				}
				return pgconn.NewCommandTag("OK"), nil
			}
			old := db.Pool
			db.Pool = mock
			defer func() { db.Pool = old }()

			body := ackEventBody(commandUUID, "Error", errorReport(commandUUID), true)
			require.NoError(t, handleAcknowledge(context.Background(), []byte(body), "66ADE930-5FDF-5EC4-8429-15640684C489"))
			assert.False(t, followUpMutation)
		})
	}
}

func TestHandleAcknowledge_WebClipErrorMarksActiveRepairManualAction(t *testing.T) {
	deviceID := uuid.New()
	commandUUID := uuid.New().String()
	jobID := uuid.New()
	mock := mockAckPool(deviceID, commandUUID, CommandPurposeWebClipInstall)
	commandQuery := mock.QueryRowFunc
	mock.QueryRowFunc = func(ctx context.Context, sql string, args ...any) pgx.Row {
		if strings.Contains(sql, "FROM repair_jobs") {
			return &MockRow{ScanFunc: func(dest ...any) error {
				*dest[0].(*uuid.UUID) = jobID
				return nil
			}}
		}
		return commandQuery(ctx, sql, args...)
	}
	manualActionRequired := false
	mock.ExecFunc = func(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
		if strings.Contains(sql, "UPDATE repair_jobs") && len(args) > 1 && args[1] == RepairStatusManualActionRequired {
			manualActionRequired = true
		}
		return pgconn.NewCommandTag("OK"), nil
	}
	old := db.Pool
	db.Pool = mock
	defer func() { db.Pool = old }()

	body := ackEventBody(commandUUID, "Error", errorReport(commandUUID), true)
	require.NoError(t, handleAcknowledge(context.Background(), []byte(body), "66ADE930-5FDF-5EC4-8429-15640684C489"))
	assert.True(t, manualActionRequired)
}

func TestHandleAcknowledge_NotNowIsNotSuccess(t *testing.T) {
	deviceID := uuid.New()
	commandUUID := uuid.New().String()
	old := db.Pool
	db.Pool = mockAckPool(deviceID, commandUUID, CommandPurposeProfileList)
	defer func() { db.Pool = old }()

	var notNow bool
	db.Pool.(*MockDB).ExecFunc = func(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
		if strings.Contains(sql, "UPDATE mdm_commands") && len(args) > 0 && args[0] == CommandStateNotNow {
			notNow = true
		}
		return pgconn.NewCommandTag("OK"), nil
	}

	body := ackEventBody(commandUUID, "NotNow", notNowReport(commandUUID), true)
	require.NoError(t, handleAcknowledge(context.Background(), []byte(body), "66ADE930-5FDF-5EC4-8429-15640684C489"))
	assert.True(t, notNow, "NotNow must persist as not_now, never acknowledged")
}

func TestHandleAcknowledge_UnknownUUIDWithoutCommandIsSkipped(t *testing.T) {
	old := db.Pool
	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			return &MockRow{ScanFunc: func(_ ...any) error { return pgx.ErrNoRows }}
		},
	}
	defer func() { db.Pool = old }()

	body := ackEventBody(uuid.New().String(), "Acknowledged", profileListReport(uuid.New().String()), true)
	require.NoError(t, handleAcknowledge(context.Background(), []byte(body), "66ADE930-5FDF-5EC4-8429-15640684C489"))
}

func TestHandleAcknowledge_EnrollmentMismatchRejectedWithoutMutation(t *testing.T) {
	deviceID := uuid.New()
	commandUUID := uuid.New().String()
	updated := false
	mock := mockAckPool(deviceID, commandUUID, CommandPurposeProfileList)
	mock.ExecFunc = func(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
		if strings.Contains(sql, "UPDATE mdm_commands") {
			updated = true
		}
		return pgconn.NewCommandTag("OK"), nil
	}
	old := db.Pool
	db.Pool = mock
	defer func() { db.Pool = old }()

	body := ackEventBody(commandUUID, "Acknowledged", profileListReport(commandUUID), true)
	err := handleAcknowledge(context.Background(), []byte(body), "wrong-enrollment")
	assert.Error(t, err)
	assert.False(t, updated)
}

func TestHandleAcknowledge_MissingEnrollmentRejected(t *testing.T) {
	deviceID := uuid.New()
	commandUUID := uuid.New().String()
	mock := mockAckPool(deviceID, commandUUID, CommandPurposeProfileList)
	old := db.Pool
	db.Pool = mock
	defer func() { db.Pool = old }()

	body := ackEventBody(commandUUID, "Acknowledged", profileListReport(commandUUID), true)
	body = strings.Replace(body, `"ids":{"id":"66ADE930-5FDF-5EC4-8429-15640684C489","type":"Device"},`, "", 1)
	err := handleAcknowledge(context.Background(), []byte(body), "outer-only-does-not-count")
	assert.Error(t, err)
}

func TestHandleAcknowledge_MissingProfileListRejected(t *testing.T) {
	deviceID := uuid.New()
	commandUUID := uuid.New().String()
	updated := false
	mock := mockAckPool(deviceID, commandUUID, CommandPurposeProfileList)
	mock.ExecFunc = func(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
		if strings.Contains(sql, "UPDATE mdm_commands") {
			updated = true
		}
		return pgconn.NewCommandTag("OK"), nil
	}
	old := db.Pool
	db.Pool = mock
	defer func() { db.Pool = old }()

	body := ackEventBody(commandUUID, "Acknowledged", statusOnlyReport(commandUUID, "Acknowledged"), true)
	err := handleAcknowledge(context.Background(), []byte(body), "66ADE930-5FDF-5EC4-8429-15640684C489")
	assert.Error(t, err)
	assert.False(t, updated)
}

func TestHandleAcknowledge_MalformedProfileListEntryRejected(t *testing.T) {
	deviceID := uuid.New()
	commandUUID := uuid.New().String()
	updated := false
	mock := mockAckPool(deviceID, commandUUID, CommandPurposeProfileList)
	mock.ExecFunc = func(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
		if strings.Contains(sql, "UPDATE mdm_commands") {
			updated = true
		}
		return pgconn.NewCommandTag("OK"), nil
	}
	old := db.Pool
	db.Pool = mock
	defer func() { db.Pool = old }()

	raw := profileListReport(commandUUID, "com.vidi.repair.webclip")
	raw = strings.Replace(raw, "<key>PayloadUUID</key>\n\t\t\t<string>fixture-profile-1</string>", "", 1)
	body := ackEventBody(commandUUID, "Acknowledged", raw, true)
	err := handleAcknowledge(context.Background(), []byte(body), "66ADE930-5FDF-5EC4-8429-15640684C489")
	assert.Error(t, err)
	assert.False(t, updated)
}

func TestValidateProfileList_AllowsMissingOptionalMetadata(t *testing.T) {
	tests := []struct {
		name           string
		entry          string
		versionPresent bool
	}{
		{
			name:           "missing display name",
			entry:          profileListEntry("com.example.with-version", "uuid-with-version", "", "1"),
			versionPresent: true,
		},
		{
			name:           "missing payload version",
			entry:          profileListEntry("com.example.without-version", "uuid-without-version", "", ""),
			versionPresent: false,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			report, err := parseCommandReport(base64.StdEncoding.EncodeToString([]byte(
				profileListReportWithEntries("fixture-optional", tc.entry))))
			require.NoError(t, err)
			require.NoError(t, validateCommandReport("ProfileList", report))
			require.Len(t, report.ProfileList, 1)
			assert.Empty(t, report.ProfileList[0].DisplayName)
			if tc.versionPresent {
				require.NotNil(t, report.ProfileList[0].Version)
				assert.Equal(t, int64(1), *report.ProfileList[0].Version)
			} else {
				assert.Nil(t, report.ProfileList[0].Version)
			}
		})
	}
}

func TestHandleAcknowledge_NullErrorMessage_ProcessedAsAcknowledged(t *testing.T) {
	deviceID := uuid.New()
	commandUUID := uuid.New().String()
	updated := false
	var completedAtArg any
	var acknowledgedAtArg any

	mock := mockAckPool(deviceID, commandUUID, CommandPurposeProfileList)
	mock.ExecFunc = func(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
		if strings.Contains(sql, "UPDATE mdm_commands") && len(args) > 0 && args[0] == CommandStateAcked {
			updated = true
			if len(args) > 3 {
				completedAtArg = args[3]
			}
			if len(args) > 4 {
				acknowledgedAtArg = args[4]
			}
		}
		return pgconn.NewCommandTag("UPDATE 1"), nil
	}
	old := db.Pool
	db.Pool = mock
	defer func() { db.Pool = old }()

	body := ackEventBody(commandUUID, "Acknowledged", profileListReport(commandUUID), true)
	require.NoError(t, handleAcknowledge(context.Background(), []byte(body), "66ADE930-5FDF-5EC4-8429-15640684C489"))
	assert.True(t, updated, "pending command with NULL error_message must still complete")
	assert.Equal(t, true, completedAtArg, "terminal ack must persist completed_at")
	assert.Equal(t, CommandStateAcked, acknowledgedAtArg, "ack must persist acknowledged_at")
}

func TestHandleAcknowledge_NullErrorMessage_ErrorAndNotNowStillHandled(t *testing.T) {
	cases := []struct {
		name       string
		status     string
		report     func(commandUUID string) string
		wantState  string
		wantDetail string
	}{
		{
			name:       "Error cannot scan NULL into string",
			status:     "Error",
			report:     errorReport,
			wantState:  CommandStateFailed,
			wantDetail: "Profile install failed",
		},
		{
			name:       "NotNow cannot scan NULL into string",
			status:     "NotNow",
			report:     notNowReport,
			wantState:  CommandStateNotNow,
			wantDetail: "device busy (NotNow)",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			deviceID := uuid.New()
			commandUUID := uuid.New().String()
			mock := mockAckPool(deviceID, commandUUID, CommandPurposeProfileList)
			gotState := ""
			var gotMessage string
			mock.ExecFunc = func(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
				if strings.Contains(sql, "UPDATE mdm_commands") && len(args) > 0 {
					if state, ok := args[0].(string); ok {
						gotState = state
					}
					gotMessage, _ = args[1].(string)
				}
				return pgconn.NewCommandTag("OK"), nil
			}
			old := db.Pool
			db.Pool = mock
			defer func() { db.Pool = old }()

			body := ackEventBody(commandUUID, tc.status, tc.report(commandUUID), true)
			require.NoError(t, handleAcknowledge(context.Background(), []byte(body), "66ADE930-5FDF-5EC4-8429-15640684C489"))
			assert.Equal(t, tc.wantState, gotState)
			assert.Equal(t, tc.wantDetail, gotMessage)
		})
	}
}

func TestCommandErrorToMessage_NilErrorMessage(t *testing.T) {
	got := commandErrorMessageToMessage(nil, "fallback")
	assert.Equal(t, "fallback", got)
	message := "device reported command error"
	got = commandErrorMessageToMessage(&message, "fallback")
	assert.Equal(t, "device reported command error", got)
}

func TestValidateProfileList_RequiresIdentifierAndUUID(t *testing.T) {
	for _, tc := range []struct {
		name  string
		entry string
	}{
		{name: "missing identifier", entry: profileListEntry("", "uuid-present", "", "")},
		{name: "missing uuid", entry: profileListEntry("com.example.profile", "", "", "")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			report, err := parseCommandReport(base64.StdEncoding.EncodeToString([]byte(
				profileListReportWithEntries("fixture-required", tc.entry))))
			require.NoError(t, err)
			assert.Error(t, validateCommandReport("ProfileList", report))
		})
	}
}

func TestValidateProfileList_EmptyArrayIsValid(t *testing.T) {
	report, err := parseCommandReport(base64.StdEncoding.EncodeToString([]byte(
		profileListReportWithEntries("fixture-empty"))))
	require.NoError(t, err)
	require.NoError(t, validateCommandReport("ProfileList", report))
	assert.Empty(t, report.ProfileList)
}

func TestPersistProfiles_EmptyArrayRecordsCapture(t *testing.T) {
	deviceID := uuid.New()
	captured := false
	old := db.Pool
	db.Pool = &MockDB{
		QueryFunc: func(_ context.Context, _ string, _ ...any) (pgx.Rows, error) {
			return &FuncRows{}, nil
		},
		ExecFunc: func(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
			if strings.Contains(sql, "INSERT INTO mdm_profile_list_inventory") {
				captured = true
			}
			return pgconn.NewCommandTag("OK"), nil
		},
	}
	defer func() { db.Pool = old }()

	require.NoError(t, persistProfilesFromReport(context.Background(), deviceID, nil))
	assert.True(t, captured)
}

func TestPersistProfiles_UnrelatedOptionalMetadataDoesNotRemoveWebClip(t *testing.T) {
	deviceID := uuid.New()
	report, err := parseCommandReport(base64.StdEncoding.EncodeToString([]byte(
		profileListReportWithEntries(
			"fixture-unrelated",
			profileListEntry("com.vidi.repair.webclip", "webclip-uuid", "Vidi", "1"),
			profileListEntry("com.apple.unrelated", "unrelated-uuid", "", ""),
		))))
	require.NoError(t, err)
	require.NoError(t, validateCommandReport("ProfileList", report))

	removedWebClip := false
	var storedOptionalDisplay, storedOptionalVersion any
	old := db.Pool
	db.Pool = &MockDB{
		QueryFunc: func(_ context.Context, sql string, _ ...any) (pgx.Rows, error) {
			if strings.Contains(sql, "SELECT identifier FROM mdm_profiles") {
				return &FuncRows{scanFns: []func(dest ...any) error{
					func(dest ...any) error {
						*dest[0].(*string) = "com.vidi.repair.webclip"
						return nil
					},
				}}, nil
			}
			return &FuncRows{}, nil
		},
		ExecFunc: func(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
			if strings.Contains(sql, "INSERT INTO mdm_profiles") && len(args) >= 5 && args[1] == "com.apple.unrelated" {
				storedOptionalDisplay = args[2]
				storedOptionalVersion = args[4]
			}
			if strings.Contains(sql, "SET installed = EXCLUDED.installed") {
				removedWebClip = true
			}
			return pgconn.NewCommandTag("OK"), nil
		},
	}
	defer func() { db.Pool = old }()

	require.NoError(t, persistProfilesFromReport(context.Background(), deviceID, report.ProfileList))
	assert.False(t, removedWebClip)
	assert.Nil(t, storedOptionalDisplay)
	assert.Nil(t, storedOptionalVersion)
}

func TestHandleAcknowledge_CommandFormatErrorIsTerminalFailure(t *testing.T) {
	deviceID := uuid.New()
	commandUUID := uuid.New().String()
	failed := false
	mock := mockAckPool(deviceID, commandUUID, CommandPurposeProfileList)
	mock.ExecFunc = func(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
		if strings.Contains(sql, "UPDATE mdm_commands") && len(args) > 0 && args[0] == CommandStateFailed {
			failed = true
		}
		return pgconn.NewCommandTag("OK"), nil
	}
	old := db.Pool
	db.Pool = mock
	defer func() { db.Pool = old }()

	body := ackEventBody(commandUUID, "CommandFormatError", statusOnlyReport(commandUUID, "CommandFormatError"), true)
	require.NoError(t, handleAcknowledge(context.Background(), []byte(body), "66ADE930-5FDF-5EC4-8429-15640684C489"))
	assert.True(t, failed)
}

func TestHandleAcknowledge_UnknownStatusIsTerminalFailure(t *testing.T) {
	deviceID := uuid.New()
	commandUUID := uuid.New().String()
	failed := false
	mock := mockAckPool(deviceID, commandUUID, CommandPurposeProfileList)
	mock.ExecFunc = func(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
		if strings.Contains(sql, "UPDATE mdm_commands") && len(args) > 0 && args[0] == CommandStateFailed {
			failed = true
		}
		return pgconn.NewCommandTag("OK"), nil
	}
	old := db.Pool
	db.Pool = mock
	defer func() { db.Pool = old }()

	body := ackEventBody(commandUUID, "FutureStatus", statusOnlyReport(commandUUID, "FutureStatus"), true)
	require.NoError(t, handleAcknowledge(context.Background(), []byte(body), "66ADE930-5FDF-5EC4-8429-15640684C489"))
	assert.True(t, failed)
}

func TestHandleAcknowledge_MalformedPayloadRejected(t *testing.T) {
	old := db.Pool
	db.Pool = &MockDB{}
	defer func() { db.Pool = old }()

	body := `{"acknowledge_event":{"command_uuid":"x","raw_payload":"not-base64","status":"Acknowledged"},"topic":"mdm.Connect"}`
	err := handleAcknowledge(context.Background(), []byte(body), "66ADE930-5FDF-5EC4-8429-15640684C489")
	assert.Error(t, err)
}

func TestHandleAcknowledge_DeviceInformationPersistsInventory(t *testing.T) {
	deviceID := uuid.New()
	commandUUID := uuid.New().String()

	var upserted bool
	mock := mockAckPool(deviceID, commandUUID, CommandPurposeDeviceInformation)
	mock.ExecFunc = func(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
		if strings.Contains(sql, "INSERT INTO mdm_inventory") {
			upserted = true
		}
		return pgconn.NewCommandTag("OK"), nil
	}
	pool := db.Pool
	db.Pool = mock
	defer func() { db.Pool = pool }()

	report, err := parseCommandReport(base64.StdEncoding.EncodeToString([]byte(deviceInformationReport(commandUUID))))
	require.NoError(t, err)
	require.NoError(t, ackFollowUp(context.Background(), trackCommandRow(deviceID, commandUUID, CommandPurposeDeviceInformation), report))
	assert.True(t, upserted, "DeviceInformation ack must persist inventory")
}

func TestHandleAcknowledge_ProfileListPersistsAndReconciles(t *testing.T) {
	deviceID := uuid.New()
	commandUUID := uuid.New().String()

	profileUpsert := false
	displayName := ""
	mock := mockAckPool(deviceID, commandUUID, CommandPurposeProfileList)
	mock.ExecFunc = func(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
		t.Logf("exec: %.80s", sql)
		if strings.Contains(sql, "INSERT INTO mdm_profiles") {
			profileUpsert = true
			if len(args) > 2 {
				displayName, _ = args[2].(string)
			}
		}
		return pgconn.NewCommandTag("OK"), nil
	}

	report, err := parseCommandReport(base64.StdEncoding.EncodeToString([]byte(
		profileListReport(commandUUID, "com.apple.configuration.profile", "com.vidi.repair.webclip", "example.com.profile"))))
	require.NoError(t, err)
	pool := db.Pool
	db.Pool = mock
	defer func() { db.Pool = pool }()

	require.NoError(t, ackFollowUp(context.Background(), trackCommandRow(deviceID, commandUUID, CommandPurposeProfileList), report))
	assert.True(t, profileUpsert)
	assert.Equal(t, "example.com.profile", displayName)
}

func TestHandleAcknowledge_InstalledAppsPersist(t *testing.T) {
	deviceID := uuid.New()
	commandUUID := uuid.New().String()

	deleted := false
	upserted := false
	mock := mockAckPool(deviceID, commandUUID, CommandPurposeInstalledAppList)
	mock.QueryFunc = func(_ context.Context, _ string, _ ...any) (pgx.Rows, error) {
		return &FuncRows{}, nil
	}
	mock.ExecFunc = func(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
		if strings.Contains(sql, "DELETE FROM mdm_installed_apps") {
			deleted = true
		}
		if strings.Contains(sql, "INSERT INTO mdm_installed_apps") {
			upserted = true
		}
		return pgconn.NewCommandTag("OK"), nil
	}
	pool := db.Pool
	db.Pool = mock
	defer func() { db.Pool = pool }()

	report, err := parseCommandReport(base64.StdEncoding.EncodeToString([]byte(installedAppsReport(commandUUID))))
	require.NoError(t, err)
	require.NoError(t, ackFollowUp(context.Background(), trackCommandRow(deviceID, commandUUID, CommandPurposeInstalledAppList), report))
	assert.True(t, deleted)
	assert.True(t, upserted)
}

func TestHandleAcknowledge_EmptyInstalledAppsClearsInventory(t *testing.T) {
	deviceID := uuid.New()
	commandUUID := uuid.New().String()
	deleted := false
	timestampRecorded := false
	mock := mockAckPool(deviceID, commandUUID, CommandPurposeInstalledAppList)
	mock.QueryFunc = func(_ context.Context, _ string, _ ...any) (pgx.Rows, error) {
		return &FuncRows{}, nil
	}
	mock.ExecFunc = func(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
		if strings.Contains(sql, "DELETE FROM mdm_installed_apps") {
			deleted = true
		}
		if strings.Contains(sql, "INSERT INTO mdm_installed_app_inventory") {
			timestampRecorded = true
		}
		return pgconn.NewCommandTag("OK"), nil
	}
	old := db.Pool
	db.Pool = mock
	defer func() { db.Pool = old }()

	report, err := parseCommandReport(base64.StdEncoding.EncodeToString([]byte(installedAppsReport(commandUUID))))
	require.NoError(t, err)
	require.NoError(t, ackFollowUp(context.Background(), trackCommandRow(deviceID, commandUUID, CommandPurposeInstalledAppList), report))
	assert.True(t, deleted)
	assert.True(t, timestampRecorded)
}

func TestHandleAcknowledge_WebClipInstallQueuesProfileVerification(t *testing.T) {
	stubNanoEnqueue(t)
	deviceID := uuid.New()
	commandUUID := uuid.New().String()
	verificationQueued := false
	mock := mockAckPool(deviceID, commandUUID, CommandPurposeWebClipInstall)
	mock.ExecFunc = func(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
		if strings.Contains(sql, "INSERT INTO mdm_commands") && len(args) > 5 && args[5] == CommandPurposeProfileList {
			verificationQueued = true
		}
		return pgconn.NewCommandTag("OK"), nil
	}
	old := db.Pool
	db.Pool = mock
	defer func() { db.Pool = old }()

	body := ackEventBody(commandUUID, "Acknowledged", installProfileReport(commandUUID), true)
	require.NoError(t, handleAcknowledge(context.Background(), []byte(body), "66ADE930-5FDF-5EC4-8429-15640684C489"))
	assert.True(t, verificationQueued)
}

func TestHandleAcknowledge_RemoveProfileDispatchesFromPersistedRequestType(t *testing.T) {
	deviceID := uuid.New()
	commandUUID := uuid.New().String()
	profileStateUpdated := false
	mock := mockAckPool(deviceID, commandUUID, CommandPurposeWebClipRemove)
	mock.ExecFunc = func(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
		if strings.Contains(sql, "INSERT INTO mdm_profiles") {
			profileStateUpdated = true
		}
		return pgconn.NewCommandTag("OK"), nil
	}
	old := db.Pool
	db.Pool = mock
	defer func() { db.Pool = old }()

	body := ackEventBody(commandUUID, "Acknowledged", statusOnlyReport(commandUUID, "Acknowledged"), true)
	require.NoError(t, handleAcknowledge(context.Background(), []byte(body), "66ADE930-5FDF-5EC4-8429-15640684C489"))
	assert.True(t, profileStateUpdated)
}

// ── End-to-end webhook + real fixtures through the HTTP handler ──────────────

func TestHandleMdmEvent_CommandResult_ValidFixture(t *testing.T) {
	oldKey := nanomdmWebhookKey
	nanomdmWebhookKey = "secret"
	defer func() { nanomdmWebhookKey = oldKey }()

	deviceID := uuid.New()
	commandUUID := uuid.New().String()
	studentID := uuid.New()
	oldReconcile := iosPostEnrollmentReconcileFunc
	reconcileDone := make(chan struct{})
	iosPostEnrollmentReconcileFunc = func(context.Context, uuid.UUID, string, string) {
		close(reconcileDone)
	}
	defer func() { iosPostEnrollmentReconcileFunc = oldReconcile }()

	old := db.Pool
	db.Pool = &MockDB{
		QueryRowFunc: func(_ context.Context, sql string, _ ...any) pgx.Row {
			if strings.Contains(sql, "SELECT id, student_id, platform, status") {
				return &MockRow{ScanFunc: func(dest ...any) error {
					*dest[0].(*uuid.UUID) = deviceID
					*dest[1].(*uuid.UUID) = studentID
					*dest[2].(*string) = "ios"
					*dest[3].(*string) = "active"
					return nil
				}}
			}
			if strings.Contains(sql, "FROM mdm_commands WHERE command_uuid") {
				return &MockRow{ScanFunc: func(dest ...any) error {
					row := trackCommandRow(deviceID, commandUUID, CommandPurposeDeviceInformation)
					*dest[0].(*uuid.UUID) = row.ID
					*dest[1].(*uuid.UUID) = row.DeviceID
					*dest[2].(*string) = row.EnrollmentID
					*dest[3].(*uuid.UUID) = row.CommandUUID
					*dest[4].(*string) = "DeviceInformation"
					*dest[5].(*string) = row.Purpose
					*dest[6].(*string) = row.ProfileIdentifier
					*dest[7].(*int64) = row.DesiredRevision
					*dest[8].(*string) = row.Plist
					*dest[9].(*string) = row.State
					*dest[10].(*time.Time) = row.CreatedAt
					*dest[11].(**time.Time) = nil
					*dest[12].(**string) = nil
					return nil
				}}
			}
			return &MockRow{}
		},
		ExecFunc: func(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
			return pgconn.NewCommandTag("UPDATE 1"), nil
		},
	}
	defer func() { db.Pool = old }()

	body := ackEventBody(commandUUID, "Acknowledged", deviceInformationReport(commandUUID), true)
	req := httptest.NewRequest(http.MethodPost, "/api/mdm/event", bytes.NewReader([]byte(body)))
	mdmWebhookSig(req, body, "secret")
	rec := httptest.NewRecorder()
	HandleMdmEvent(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)
	select {
	case <-reconcileDone:
	case <-time.After(time.Second):
		t.Fatal("command-result Connect should schedule post-enrollment reconciliation")
	}
}

func TestHandleMdmEvent_CommandResult_InvalidHmacRejected(t *testing.T) {
	oldKey := nanomdmWebhookKey
	nanomdmWebhookKey = "secret"
	defer func() { nanomdmWebhookKey = oldKey }()

	body := ackEventBody(uuid.New().String(), "Acknowledged", profileListReport(uuid.New().String()), true)
	req := httptest.NewRequest(http.MethodPost, "/api/mdm/event", bytes.NewReader([]byte(body)))
	// Deliberately wrong signature.
	mdmWebhookSig(req, body, "wrong")
	rec := httptest.NewRecorder()
	HandleMdmEvent(rec, req)

	assert.Equal(t, http.StatusUnauthorized, rec.Code)
}
