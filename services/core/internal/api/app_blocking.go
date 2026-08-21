package api

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"

	// Embed the IANA timezone database so SCHOOL_TIMEZONE policy evaluation works in minimal containers.
	_ "time/tzdata"

	"core/internal/db"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const (
	appBlockAlways           = "always_block"
	appBlockTemporary        = "temporary_block"
	appBlockDaily            = "daily_allowance"
	appBlockWeekly           = "weekly_allowance"
	appBlockCurfew           = "curfew"
	appBlockConfigured       = "configured"
	appBlockDisabled         = "disabled"
	appBlockInherited        = "inherit"
	appBlockMaxAttempts      = 100
	appBlockMaxPackage       = 255
	appBlockMaxAppLabel      = 200
	appBlockMaxReason        = 120
	appBlockFutureSkew       = 5 * time.Minute
	appBlockAttemptAge       = 90 * 24 * time.Hour
	appBlockMinDuration      = 1
	appBlockMaxDuration      = 10080
	appBlockPolicyLimit      = 32 * 1024
	appBlockAttemptLimit     = 32 * 1024
	defaultNativeIOSBundleID = "dev.ilgax.vidi"
	appBlockAndroid          = "android"
	appBlockIOS              = "ios"
)

var appBlockRuleTypes = []string{
	appBlockAlways,
	appBlockTemporary,
	appBlockDaily,
	appBlockWeekly,
	appBlockCurfew,
}

type AppBlockAttempt struct {
	ClientEventID string    `json:"client_event_id"`
	PackageName   string    `json:"package_name"`
	AppLabel      *string   `json:"app_label"`
	AttemptedAt   time.Time `json:"attempted_at"`
	Reason        string    `json:"reason"`
}

type AppBlockAttemptAck struct {
	CommittedEventIDs []string `json:"committed_event_ids"`
	RejectedEventIDs  []string `json:"rejected_event_ids,omitempty"`
}

type AppBlockCurfew struct {
	Start string `json:"start"`
	End   string `json:"end"`
	Days  []int  `json:"days"`
}

type AppBlockAppPolicy struct {
	PackageName         string          `json:"package_name"`
	AppLabel            *string         `json:"app_label,omitempty"`
	AlwaysBlock         bool            `json:"always_block,omitempty"`
	TemporaryBlockUntil *time.Time      `json:"temporary_block_until,omitempty"`
	DailyAllowanceMS    *int64          `json:"daily_allowance_ms,omitempty"`
	WeeklyAllowanceMS   *int64          `json:"weekly_allowance_ms,omitempty"`
	Curfew              *AppBlockCurfew `json:"curfew,omitempty"`
}

type AppBlockPolicy struct {
	Revision       int64               `json:"revision"`
	Platform       string              `json:"platform"`
	SchoolTimezone string              `json:"school_timezone"`
	Apps           []AppBlockAppPolicy `json:"apps"`
}

type appBlockRuleRecord struct {
	ID          uuid.UUID
	PackageName string
	RuleType    string
	Mode        string
	Config      map[string]any
	AppLabel    *string
	StudentID   *uuid.UUID
	DeviceID    *uuid.UUID
	Level       int
}

type appBlockRuleRequest struct {
	Platform                 string          `json:"platform,omitempty"`
	PackageName              string          `json:"package_name"`
	AppLabel                 *string         `json:"app_label"`
	Scope                    string          `json:"scope"`
	StudentID                *uuid.UUID      `json:"student_id"`
	DeviceID                 *uuid.UUID      `json:"device_id"`
	RuleType                 string          `json:"rule_type"`
	Mode                     string          `json:"mode"`
	Config                   json.RawMessage `json:"config"`
	TemporaryDurationMinutes *int64          `json:"duration_minutes,omitempty"`
}

type appBlockRuleView struct {
	Mode          string         `json:"mode"`
	EffectiveMode string         `json:"effective_mode"`
	Source        string         `json:"source"`
	Config        map[string]any `json:"config,omitempty"`
}

type appBlockAppView struct {
	Platform           string                      `json:"platform"`
	PackageName        string                      `json:"package_name"`
	AppLabel           *string                     `json:"app_label,omitempty"`
	Observed           bool                        `json:"observed"`
	SupportedRuleTypes []string                    `json:"supported_rule_types"`
	Rules              map[string]appBlockRuleView `json:"rules"`
}

type appBlockAttemptView struct {
	ClientEventID string    `json:"client_event_id"`
	DeviceID      string    `json:"device_id"`
	PackageName   string    `json:"package_name"`
	AppLabel      *string   `json:"app_label,omitempty"`
	AttemptedAt   time.Time `json:"attempted_at"`
	Reason        string    `json:"reason"`
}

type appBlockTeacherResponse struct {
	Platform string                `json:"platform"`
	Apps     []appBlockAppView     `json:"apps"`
	Attempts []appBlockAttemptView `json:"attempts"`
}

// nativeIOSAppBlockPolicy is intentionally distinct from the Android check-in
// type. iOS carries MDM inventory bundle identifiers, and Phase 1 exposes only
// rules the native ManagedSettings client can enforce today.
type nativeIOSAppBlockPolicy struct {
	Revision   int64                  `json:"revision"`
	Platform   string                 `json:"platform"`
	ServerTime time.Time              `json:"server_time"`
	Apps       []nativeIOSAppBlockApp `json:"apps"`
}

type nativeIOSAppBlockApp struct {
	Identifier          string     `json:"identifier"`
	DisplayName         *string    `json:"display_name,omitempty"`
	AlwaysBlock         bool       `json:"always_block"`
	TemporaryBlockUntil *time.Time `json:"temporary_block_until,omitempty"`
}

func appBlockPlatform(raw string) (string, error) {
	platform := strings.ToLower(strings.TrimSpace(raw))
	if platform == "" {
		return appBlockAndroid, nil
	}
	if platform != appBlockAndroid && platform != appBlockIOS {
		return "", fmt.Errorf("platform must be android or ios")
	}
	return platform, nil
}

func appBlockSupportedRuleTypes(platform string) []string {
	if platform == appBlockIOS {
		return []string{appBlockAlways, appBlockTemporary}
	}
	return append([]string(nil), appBlockRuleTypes...)
}

func appBlockIdentifier(platform, raw string) (string, error) {
	if platform == appBlockIOS {
		if err := validIOSBundleID(raw); err != nil {
			return "", err
		}
		return strings.TrimSpace(raw), nil
	}
	return appBlockPackageName(raw)
}

func appBlockPackageName(raw string) (string, error) {
	value := strings.TrimSpace(raw)
	if value == "" || len(value) > appBlockMaxPackage || strings.ContainsAny(value, " \t\r\n/") {
		return "", fmt.Errorf("invalid Android package name")
	}
	for _, part := range strings.Split(value, ".") {
		if part == "" {
			return "", fmt.Errorf("invalid Android package name")
		}
		for i, r := range part {
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r == '_' || (i > 0 && r >= '0' && r <= '9') {
				continue
			}
			return "", fmt.Errorf("invalid Android package name")
		}
	}
	return value, nil
}

func isProtectedAppPackage(packageName string) bool {
	switch strings.ToLower(packageName) {
	case "com.vidi.android", "dev.ilgax.vidi", "android", "com.android.systemui", "com.android.settings",
		"com.android.permissioncontroller", "com.google.android.permissioncontroller",
		"com.android.packageinstaller", "com.google.android.packageinstaller", "com.android.recovery":
		return true
	default:
		return false
	}
}

func isProtectedIOSBundleID(bundleID string) bool {
	value := strings.TrimSpace(bundleID)
	if strings.EqualFold(value, defaultNativeIOSBundleID) {
		return true
	}
	configured := strings.TrimSpace(os.Getenv("IOS_NATIVE_APP_BUNDLE_ID"))
	return configured != "" && strings.EqualFold(value, configured)
}

func validateAppBlockRuleRequest(body appBlockRuleRequest, now time.Time) (string, map[string]any, error) {
	platform, err := appBlockPlatform(body.Platform)
	if err != nil {
		return "", nil, err
	}
	packageName, err := appBlockIdentifier(platform, body.PackageName)
	if err != nil {
		return "", nil, err
	}
	if platform == appBlockAndroid && isProtectedAppPackage(packageName) {
		return "", nil, fmt.Errorf("protected Android package cannot be blocked")
	}
	if platform == appBlockIOS && isProtectedIOSBundleID(packageName) {
		return "", nil, fmt.Errorf("protected iOS bundle identifier cannot be blocked")
	}
	if !containsString(appBlockRuleTypes, body.RuleType) {
		return "", nil, fmt.Errorf("unknown app rule type")
	}
	if body.Mode != appBlockConfigured && body.Mode != appBlockDisabled && body.Mode != appBlockInherited {
		return "", nil, fmt.Errorf("invalid app rule mode")
	}
	if platform == appBlockIOS && body.RuleType != appBlockAlways && body.RuleType != appBlockTemporary {
		return "", nil, fmt.Errorf("%s is not supported on iOS", body.RuleType)
	}
	if body.AppLabel != nil {
		label := strings.TrimSpace(*body.AppLabel)
		if len([]rune(label)) > appBlockMaxAppLabel {
			return "", nil, fmt.Errorf("app label is too long")
		}
		body.AppLabel = &label
	}
	if body.TemporaryDurationMinutes != nil &&
		(body.RuleType != appBlockTemporary || body.Mode != appBlockConfigured) {
		return "", nil, fmt.Errorf("duration_minutes is only valid for configured temporary blocks")
	}
	if body.Mode != appBlockConfigured {
		return packageName, nil, nil
	}
	config := map[string]any{}
	if len(body.Config) > appBlockPolicyLimit {
		return "", nil, fmt.Errorf("app rule configuration is too large")
	}
	if len(body.Config) > 0 && string(body.Config) != "null" {
		if err := json.Unmarshal(body.Config, &config); err != nil {
			return "", nil, fmt.Errorf("invalid app rule configuration")
		}
	}
	if body.RuleType == appBlockAlways {
		return packageName, config, nil
	}
	if body.RuleType == appBlockTemporary {
		if body.TemporaryDurationMinutes == nil {
			return "", nil, fmt.Errorf("temporary block requires duration_minutes")
		}
		minutes := *body.TemporaryDurationMinutes
		if minutes < appBlockMinDuration || minutes > appBlockMaxDuration {
			return "", nil, fmt.Errorf("temporary block duration must be between %d and %d minutes", appBlockMinDuration, appBlockMaxDuration)
		}
		config["expires_at"] = now.Add(time.Duration(minutes) * time.Minute).UTC().Format(time.RFC3339)
		return packageName, config, nil
	}
	if body.RuleType == appBlockDaily || body.RuleType == appBlockWeekly {
		limit, ok := config["limit_minutes"].(float64)
		if !ok || limit != float64(int64(limit)) || limit <= 0 || limit > 10080 {
			return "", nil, fmt.Errorf("allowance requires a positive limit_minutes")
		}
		config["limit_minutes"] = int64(limit)
		return packageName, config, nil
	}

	start, startOK := config["start"].(string)
	end, endOK := config["end"].(string)
	days, daysOK := config["days"].([]any)
	if !startOK || !endOK || !daysOK || len(days) == 0 || len(days) > 7 {
		return "", nil, fmt.Errorf("curfew requires start, end, and days")
	}
	if _, err := time.Parse("15:04", start); err != nil {
		return "", nil, fmt.Errorf("curfew start must be HH:MM")
	}
	if _, err := time.Parse("15:04", end); err != nil {
		return "", nil, fmt.Errorf("curfew end must be HH:MM")
	}
	seenDays := make(map[int]bool, len(days))
	cleanDays := make([]int, 0, len(days))
	for _, rawDay := range days {
		day, ok := rawDay.(float64)
		if !ok || day != float64(int(day)) || day < 0 || day > 6 || seenDays[int(day)] {
			return "", nil, fmt.Errorf("curfew days must be unique values from 0 to 6")
		}
		seenDays[int(day)] = true
		cleanDays = append(cleanDays, int(day))
	}
	sort.Ints(cleanDays)
	clean := make([]any, len(cleanDays))
	for i, day := range cleanDays {
		clean[i] = day
	}
	config["days"] = clean
	return packageName, config, nil
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func appBlockLimitString(value string, max int) string {
	runes := []rune(value)
	if len(runes) > max {
		return string(runes[:max])
	}
	return value
}

func appBlockTarget(r *http.Request, t teacherCtx) (*uuid.UUID, *uuid.UUID, error) {
	studentID, err := parseOptionalStudentID(r.URL.Query().Get("student_id"))
	if err != nil {
		return nil, nil, err
	}
	deviceRaw := strings.TrimSpace(r.URL.Query().Get("device_id"))
	if deviceRaw == "" {
		if studentID != nil {
			owned, err := studentOwned(r.Context(), db.Pool, *studentID, t)
			if err != nil {
				return nil, nil, fmt.Errorf("student not found")
			}
			if !owned {
				return nil, nil, fmt.Errorf("forbidden")
			}
		}
		return studentID, nil, nil
	}
	deviceID, err := uuid.Parse(deviceRaw)
	if err != nil {
		return nil, nil, fmt.Errorf("invalid device id")
	}
	owned, err := deviceOwned(r.Context(), db.Pool, deviceID, t)
	if err != nil {
		return nil, nil, fmt.Errorf("device not found")
	}
	if !owned {
		return nil, nil, fmt.Errorf("forbidden")
	}
	var deviceStudent uuid.UUID
	if err := db.Pool.QueryRow(r.Context(), "SELECT student_id FROM devices WHERE id = $1", deviceID).Scan(&deviceStudent); err != nil {
		return nil, nil, fmt.Errorf("device not found")
	}
	if studentID != nil && *studentID != deviceStudent {
		return nil, nil, fmt.Errorf("device does not belong to student")
	}
	return &deviceStudent, &deviceID, nil
}

func appBlockPolicyLocation() string {
	if value := strings.TrimSpace(os.Getenv("SCHOOL_TIMEZONE")); value != "" {
		if _, err := time.LoadLocation(value); err == nil {
			return value
		}
	}
	return "UTC"
}

func appBlockPolicyForDevice(ctx context.Context, deviceID uuid.UUID) (*AppBlockPolicy, error) {
	var revision int64
	var studentID, teacherID uuid.UUID
	var platform string
	if err := dbForContext(ctx).QueryRow(ctx,
		`SELECT d.app_block_policy_revision, d.student_id, u.created_by
		       , d.platform
		 FROM devices d JOIN users u ON u.id = d.student_id WHERE d.id = $1`, deviceID,
	).Scan(&revision, &studentID, &teacherID, &platform); err != nil {
		return nil, err
	}
	if _, err := appBlockPlatform(platform); err != nil {
		return nil, err
	}
	rows, err := dbForContext(ctx).Query(ctx,
		`SELECT id, package_name, rule_type, mode, config, app_label, student_id, device_id
		 FROM app_block_rules
		 WHERE created_by = $1
		   AND platform = $4
		   AND ((student_id IS NULL AND device_id IS NULL)
		        OR (student_id = $2 AND device_id IS NULL)
		        OR device_id = $3)
		 ORDER BY package_name, rule_type`,
		teacherID, studentID, deviceID, platform,
	)
	if err != nil {
		return nil, err
	}
	records, err := scanAppBlockRules(rows)
	if err != nil {
		return nil, err
	}
	return resolveAppBlockPolicyForPlatform(revision, platform, appBlockPolicyLocation(), records), nil
}

func scanAppBlockRules(rows pgx.Rows) ([]appBlockRuleRecord, error) {
	defer rows.Close()
	records := make([]appBlockRuleRecord, 0)
	for rows.Next() {
		var record appBlockRuleRecord
		var config []byte
		if err := rows.Scan(
			&record.ID, &record.PackageName, &record.RuleType, &record.Mode, &config,
			&record.AppLabel, &record.StudentID, &record.DeviceID,
		); err != nil {
			return nil, err
		}
		if record.DeviceID != nil {
			record.Level = 3
		} else if record.StudentID != nil {
			record.Level = 2
		} else {
			record.Level = 1
		}
		if len(config) > 0 {
			if err := json.Unmarshal(config, &record.Config); err != nil {
				return nil, fmt.Errorf("invalid stored app rule configuration: %w", err)
			}
		}
		records = append(records, record)
	}
	return records, rows.Err()
}

func resolveAppBlockPolicy(revision int64, timezone string, records []appBlockRuleRecord) *AppBlockPolicy {
	return resolveAppBlockPolicyForPlatform(revision, appBlockAndroid, timezone, records)
}

func resolveAppBlockPolicyForPlatform(revision int64, platform, timezone string, records []appBlockRuleRecord) *AppBlockPolicy {
	groups := make(map[string][]appBlockRuleRecord)
	for _, record := range records {
		if platform == appBlockIOS && isProtectedIOSBundleID(record.PackageName) {
			continue
		}
		groups[record.PackageName+"\x00"+record.RuleType] = append(groups[record.PackageName+"\x00"+record.RuleType], record)
	}
	byPackage := make(map[string]AppBlockAppPolicy)
	for key, group := range groups {
		sort.SliceStable(group, func(i, j int) bool { return group[i].Level > group[j].Level })
		var selected *appBlockRuleRecord
		for i := range group {
			if group[i].Mode == appBlockInherited {
				continue
			}
			selected = &group[i]
			break
		}
		if selected == nil || selected.Mode != appBlockConfigured {
			continue
		}
		packageName := strings.SplitN(key, "\x00", 2)[0]
		policy := byPackage[packageName]
		policy.PackageName = packageName
		if policy.AppLabel == nil && strings.TrimSpace(derefString(selected.AppLabel)) != "" {
			label := strings.TrimSpace(*selected.AppLabel)
			policy.AppLabel = &label
		}
		switch selected.RuleType {
		case appBlockAlways:
			policy.AlwaysBlock = true
		case appBlockTemporary:
			if value, ok := selected.Config["expires_at"].(string); ok {
				if parsed, err := time.Parse(time.RFC3339, value); err == nil {
					policy.TemporaryBlockUntil = &parsed
				}
			}
		case appBlockDaily:
			if value, ok := selected.Config["limit_minutes"].(float64); ok {
				ms := int64(value) * int64(time.Minute/time.Millisecond)
				policy.DailyAllowanceMS = &ms
			}
		case appBlockWeekly:
			if value, ok := selected.Config["limit_minutes"].(float64); ok {
				ms := int64(value) * int64(time.Minute/time.Millisecond)
				policy.WeeklyAllowanceMS = &ms
			}
		case appBlockCurfew:
			start, startOK := selected.Config["start"].(string)
			end, endOK := selected.Config["end"].(string)
			if startOK && endOK {
				curfew := AppBlockCurfew{Start: start, End: end}
				if days, ok := selected.Config["days"].([]any); ok {
					for _, day := range days {
						if value, ok := day.(float64); ok {
							curfew.Days = append(curfew.Days, int(value))
						}
					}
				}
				policy.Curfew = &curfew
			}
		}
		byPackage[packageName] = policy
	}
	apps := make([]AppBlockAppPolicy, 0, len(byPackage))
	for _, policy := range byPackage {
		apps = append(apps, policy)
	}
	sort.Slice(apps, func(i, j int) bool { return apps[i].PackageName < apps[j].PackageName })
	return &AppBlockPolicy{Revision: revision, Platform: platform, SchoolTimezone: timezone, Apps: apps}
}

func nativeIOSAppBlockPolicyForDevice(ctx context.Context, deviceID uuid.UUID) (*nativeIOSAppBlockPolicy, error) {
	policy, err := appBlockPolicyForDevice(ctx, deviceID)
	if err != nil {
		return nil, err
	}
	return nativeIOSAppBlockPolicyFromResolved(policy, time.Now().UTC())
}

func nativeIOSAppBlockPolicyFromResolved(policy *AppBlockPolicy, now time.Time) (*nativeIOSAppBlockPolicy, error) {
	if policy == nil {
		return nil, fmt.Errorf("iOS policy is unavailable")
	}
	if policy.Platform != appBlockIOS {
		return nil, fmt.Errorf("device is not iOS")
	}
	apps := make([]nativeIOSAppBlockApp, 0, len(policy.Apps))
	for _, app := range policy.Apps {
		if isProtectedIOSBundleID(app.PackageName) {
			continue
		}
		var temporary *time.Time
		if app.TemporaryBlockUntil != nil && app.TemporaryBlockUntil.After(now) {
			until := app.TemporaryBlockUntil.UTC()
			temporary = &until
		}
		if !app.AlwaysBlock && temporary == nil {
			continue
		}
		apps = append(apps, nativeIOSAppBlockApp{
			Identifier:          app.PackageName,
			DisplayName:         app.AppLabel,
			AlwaysBlock:         app.AlwaysBlock,
			TemporaryBlockUntil: temporary,
		})
	}
	return &nativeIOSAppBlockPolicy{Revision: policy.Revision, Platform: appBlockIOS, ServerTime: now.UTC(), Apps: apps}, nil
}

func validateAppBlockAttempt(attempt AppBlockAttempt, now time.Time) (AppBlockAttempt, error) {
	id, err := uuid.Parse(attempt.ClientEventID)
	if err != nil || id == uuid.Nil {
		return AppBlockAttempt{}, fmt.Errorf("invalid app block client event id")
	}
	packageName, packageErr := appBlockPackageName(attempt.PackageName)
	if packageErr != nil || isProtectedAppPackage(packageName) {
		return AppBlockAttempt{}, fmt.Errorf("invalid app block package")
	}
	attempt.PackageName = packageName
	attempt.Reason = strings.TrimSpace(attempt.Reason)
	if len(attempt.Reason) == 0 || len(attempt.Reason) > appBlockMaxReason {
		return AppBlockAttempt{}, fmt.Errorf("invalid app block reason")
	}
	if attempt.AttemptedAt.IsZero() || attempt.AttemptedAt.After(now.Add(appBlockFutureSkew)) || attempt.AttemptedAt.Before(now.Add(-appBlockAttemptAge)) {
		return AppBlockAttempt{}, fmt.Errorf("invalid app block attempt timestamp")
	}
	return attempt, nil
}

func classifyAppBlockAttempts(attempts []AppBlockAttempt, now time.Time) ([]AppBlockAttempt, []string) {
	valid := make([]AppBlockAttempt, 0, min(len(attempts), appBlockMaxAttempts))
	rejected := make([]string, 0)
	seen := make(map[uuid.UUID]struct{}, len(attempts))
	appendRejected := func(eventID string) {
		if strings.TrimSpace(eventID) == "" || containsString(rejected, eventID) {
			return
		}
		rejected = append(rejected, eventID)
	}
	for index, raw := range attempts {
		if index >= appBlockMaxAttempts {
			appendRejected(raw.ClientEventID)
			continue
		}
		normalized, err := validateAppBlockAttempt(raw, now)
		if err != nil {
			appendRejected(raw.ClientEventID)
			continue
		}
		id, _ := uuid.Parse(normalized.ClientEventID)
		if _, exists := seen[id]; exists {
			appendRejected(raw.ClientEventID)
			continue
		}
		seen[id] = struct{}{}
		valid = append(valid, normalized)
	}
	return valid, rejected
}

func validateAppBlockAttempts(attempts []AppBlockAttempt, now time.Time) error {
	valid, rejected := classifyAppBlockAttempts(attempts, now)
	if len(rejected) > 0 || len(valid) != len(attempts) {
		return fmt.Errorf("invalid app block attempt batch")
	}
	return nil
}

func persistAppBlockAttempts(ctx context.Context, deviceID uuid.UUID, attempts []AppBlockAttempt, now time.Time) (AppBlockAttemptAck, error) {
	valid, rejected := classifyAppBlockAttempts(attempts, now)
	ack := AppBlockAttemptAck{
		CommittedEventIDs: make([]string, 0, len(valid)),
		RejectedEventIDs:  rejected,
	}
	if len(valid) == 0 {
		return ack, nil
	}
	err := withDBTransaction(ctx, func(executor sqlExecutor) error {
		for _, attempt := range valid {
			clientID := uuid.MustParse(attempt.ClientEventID)
			label := appBlockLimitString(strings.TrimSpace(derefString(attempt.AppLabel)), appBlockMaxAppLabel)
			_, err := executor.Exec(ctx,
				`INSERT INTO app_block_attempts
				 (id, client_event_id, device_id, package_name, app_label, reason, attempted_at)
				 VALUES ($1, $2, $3, $4, NULLIF($5, ''), $6, $7)
				 ON CONFLICT (device_id, client_event_id) DO NOTHING`,
				uuid.New(), clientID, deviceID, attempt.PackageName, label, strings.TrimSpace(attempt.Reason), attempt.AttemptedAt.UTC(),
			)
			if err != nil {
				return err
			}
			ack.CommittedEventIDs = append(ack.CommittedEventIDs, attempt.ClientEventID)
		}
		return nil
	})
	if err != nil {
		ack.CommittedEventIDs = nil
	}
	return ack, err
}

func HandleTeacherListAppBlocking(w http.ResponseWriter, r *http.Request) {
	t := teacherFromCtx(r.Context())
	studentID, deviceID, err := appBlockTarget(r, t)
	if err != nil {
		status := http.StatusBadRequest
		if err.Error() == "forbidden" {
			status = http.StatusForbidden
		} else if strings.Contains(err.Error(), "not found") {
			status = http.StatusNotFound
		}
		http.Error(w, err.Error(), status)
		return
	}
	platform, err := appBlockPlatformForTarget(r.Context(), r, deviceID)
	if err != nil {
		http.Error(w, err.Error(), statusForAppBlockError(err))
		return
	}

	query := ""
	identifierColumn := ""
	labelOrder := ""
	if platform == appBlockIOS {
		query = `SELECT DISTINCT ON (a.bundle_id) a.bundle_id, a.name
			FROM mdm_installed_apps a
			JOIN devices d ON d.id = a.device_id
			JOIN users u ON u.id = d.student_id
			WHERE d.platform = 'ios'`
		identifierColumn = "a.bundle_id"
		labelOrder = "a.name"
	} else {
		query = `SELECT DISTINCT ON (e.package_name) e.package_name, e.app_label
			FROM screen_time_entries e
			JOIN screen_time_requests q ON q.id = e.request_id
			JOIN devices d ON d.id = q.device_id
			JOIN users u ON u.id = d.student_id
			WHERE q.status = 'completed' AND d.platform = 'android' AND q.captured_at > now() - interval '30 days'`
		identifierColumn = "e.package_name"
		labelOrder = "e.app_label"
	}
	args := []any{}
	if t.Role != "dev" {
		query += " AND u.created_by = $1"
		args = append(args, t.ID)
	}
	if deviceID != nil {
		query += fmt.Sprintf(" AND d.id = $%d", len(args)+1)
		args = append(args, *deviceID)
	} else if studentID != nil {
		query += fmt.Sprintf(" AND d.student_id = $%d", len(args)+1)
		args = append(args, *studentID)
	}
	if platform == appBlockIOS {
		query += " ORDER BY " + identifierColumn + ", " + labelOrder + " ASC"
	} else {
		query += " ORDER BY " + identifierColumn + ", (NULLIF(" + labelOrder + ", '') IS NOT NULL) DESC, q.captured_at DESC"
	}
	rows, err := db.Pool.Query(r.Context(), query, args...)
	if err != nil {
		http.Error(w, "app catalog unavailable", http.StatusServiceUnavailable)
		return
	}
	apps := make(map[string]*appBlockAppView)
	for rows.Next() {
		var packageName string
		var label *string
		if err := rows.Scan(&packageName, &label); err != nil {
			rows.Close()
			http.Error(w, "app catalog unavailable", http.StatusServiceUnavailable)
			return
		}
		if platform == appBlockIOS && isProtectedIOSBundleID(packageName) {
			continue
		}
		apps[packageName] = &appBlockAppView{Platform: platform, PackageName: packageName, AppLabel: label, Observed: true, SupportedRuleTypes: appBlockSupportedRuleTypes(platform), Rules: make(map[string]appBlockRuleView)}
	}
	rows.Close()

	rows, err = appBlockRowsForTarget(r.Context(), t, studentID, deviceID, platform)
	if err != nil {
		http.Error(w, "app policy unavailable", http.StatusServiceUnavailable)
		return
	}
	records, err := scanAppBlockRules(rows)
	if err != nil {
		http.Error(w, "app policy unavailable", http.StatusServiceUnavailable)
		return
	}
	for _, record := range records {
		if platform == appBlockIOS && isProtectedIOSBundleID(record.PackageName) {
			continue
		}
		app := apps[record.PackageName]
		if app == nil {
			app = &appBlockAppView{Platform: platform, PackageName: record.PackageName, AppLabel: record.AppLabel, SupportedRuleTypes: appBlockSupportedRuleTypes(platform), Rules: make(map[string]appBlockRuleView)}
			apps[record.PackageName] = app
		}
		if app.AppLabel == nil && record.AppLabel != nil {
			app.AppLabel = record.AppLabel
		}
	}
	for _, app := range apps {
		for _, ruleType := range appBlockSupportedRuleTypes(platform) {
			app.Rules[ruleType] = appBlockRuleView{Mode: appBlockInherited, EffectiveMode: "none", Source: "none"}
		}
	}
	populateAppBlockViews(apps, records, studentID, deviceID, platform)

	attempts := []appBlockAttemptView{}
	if platform == appBlockAndroid {
		attempts, err = listAppBlockAttempts(r.Context(), t, studentID, deviceID)
		if err != nil {
			http.Error(w, "app attempt history unavailable", http.StatusServiceUnavailable)
			return
		}
	}
	appList := make([]appBlockAppView, 0, len(apps))
	for _, app := range apps {
		appList = append(appList, *app)
	}
	sort.Slice(appList, func(i, j int) bool { return appList[i].PackageName < appList[j].PackageName })
	writeJSON(w, http.StatusOK, appBlockTeacherResponse{Platform: platform, Apps: appList, Attempts: attempts})
}

func appBlockPlatformForTarget(ctx context.Context, r *http.Request, deviceID *uuid.UUID) (string, error) {
	platform, err := appBlockPlatform(r.URL.Query().Get("platform"))
	if err != nil {
		return "", err
	}
	if deviceID == nil {
		return platform, nil
	}
	var devicePlatform string
	if err := dbForContext(ctx).QueryRow(ctx, "SELECT platform FROM devices WHERE id = $1", *deviceID).Scan(&devicePlatform); err != nil {
		return "", fmt.Errorf("device not found")
	}
	if devicePlatform != platform {
		return "", fmt.Errorf("device platform does not match app policy platform")
	}
	return platform, nil
}

func appBlockRowsForTarget(ctx context.Context, t teacherCtx, studentID, deviceID *uuid.UUID, platform string) (pgx.Rows, error) {
	query := `SELECT id, package_name, rule_type, mode, config, app_label, student_id, device_id
		FROM app_block_rules WHERE created_by = $1 AND platform = $2`
	args := []any{t.ID, platform}
	if deviceID != nil {
		query += " AND ((student_id IS NULL AND device_id IS NULL) OR (student_id = $3 AND device_id IS NULL) OR device_id = $4)"
		args = append(args, *studentID, *deviceID)
	} else if studentID != nil {
		query += " AND ((student_id IS NULL AND device_id IS NULL) OR (student_id = $3 AND device_id IS NULL))"
		args = append(args, *studentID)
	} else {
		query += " AND student_id IS NULL AND device_id IS NULL"
	}
	query += " ORDER BY package_name, rule_type"
	return db.Pool.Query(ctx, query, args...)
}

func populateAppBlockViews(apps map[string]*appBlockAppView, records []appBlockRuleRecord, studentID, deviceID *uuid.UUID, platform string) {
	byKey := make(map[string][]appBlockRuleRecord)
	for _, record := range records {
		byKey[record.PackageName+"\x00"+record.RuleType] = append(byKey[record.PackageName+"\x00"+record.RuleType], record)
	}
	maxLevel := 1
	if studentID != nil {
		maxLevel = 2
	}
	if deviceID != nil {
		maxLevel = 3
	}
	for packageName, app := range apps {
		for _, ruleType := range appBlockSupportedRuleTypes(platform) {
			group := byKey[packageName+"\x00"+ruleType]
			sort.SliceStable(group, func(i, j int) bool { return group[i].Level > group[j].Level })
			view := appBlockRuleView{Mode: appBlockInherited, EffectiveMode: "none", Source: "none"}
			for _, record := range group {
				if record.Level == maxLevel {
					view.Mode = record.Mode
				}
				if record.Mode == appBlockInherited {
					continue
				}
				view.Source = map[int]string{1: "teacher", 2: "student", 3: "device"}[record.Level]
				view.EffectiveMode = record.Mode
				view.Config = record.Config
				break
			}
			app.Rules[ruleType] = view
		}
	}
}

func listAppBlockAttempts(ctx context.Context, t teacherCtx, studentID, deviceID *uuid.UUID) ([]appBlockAttemptView, error) {
	query := `SELECT a.client_event_id, a.device_id, a.package_name, a.app_label, a.attempted_at, a.reason
		FROM app_block_attempts a JOIN devices d ON d.id = a.device_id JOIN users u ON u.id = d.student_id
		WHERE 1 = 1`
	args := []any{}
	if t.Role != "dev" {
		query += " AND u.created_by = $1"
		args = append(args, t.ID)
	}
	if deviceID != nil {
		query += fmt.Sprintf(" AND a.device_id = $%d", len(args)+1)
		args = append(args, *deviceID)
	} else if studentID != nil {
		query += fmt.Sprintf(" AND d.student_id = $%d", len(args)+1)
		args = append(args, *studentID)
	}
	query += " ORDER BY a.attempted_at DESC LIMIT 100"
	rows, err := db.Pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	attempts := make([]appBlockAttemptView, 0)
	for rows.Next() {
		var attempt appBlockAttemptView
		var clientID, device uuid.UUID
		if err := rows.Scan(&clientID, &device, &attempt.PackageName, &attempt.AppLabel, &attempt.AttemptedAt, &attempt.Reason); err != nil {
			return nil, err
		}
		attempt.ClientEventID = clientID.String()
		attempt.DeviceID = device.String()
		attempts = append(attempts, attempt)
	}
	return attempts, rows.Err()
}

func HandleTeacherUpsertAppBlockRule(w http.ResponseWriter, r *http.Request) {
	t := teacherFromCtx(r.Context())
	limitBody(w, r, appBlockPolicyLimit)
	var body appBlockRuleRequest
	if err := decodeSingleJSON(r, &body); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	studentID, deviceID, err := normalizeAppBlockScope(r.Context(), t, body)
	if err != nil {
		http.Error(w, err.Error(), statusForAppBlockError(err))
		return
	}
	platform, err := appBlockPlatform(body.Platform)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if deviceID != nil {
		var devicePlatform string
		if err := dbForContext(r.Context()).QueryRow(r.Context(), "SELECT platform FROM devices WHERE id = $1", *deviceID).Scan(&devicePlatform); err != nil {
			http.Error(w, "device not found", http.StatusNotFound)
			return
		}
		if devicePlatform != platform {
			http.Error(w, "device platform does not match app policy platform", http.StatusBadRequest)
			return
		}
	}
	packageName, config, err := validateAppBlockRuleRequest(body, time.Now().UTC())
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	appLabel := (*string)(nil)
	if body.AppLabel != nil {
		label := strings.TrimSpace(*body.AppLabel)
		if label != "" {
			appLabel = &label
		}
	}
	configJSON, err := json.Marshal(config)
	if err != nil {
		http.Error(w, "invalid app rule configuration", http.StatusBadRequest)
		return
	}

	var nudgeTokens []string
	err = withDBTransaction(r.Context(), func(executor sqlExecutor) error {
		query := `INSERT INTO app_block_rules
			(id, platform, package_name, rule_type, mode, config, app_label, created_by, student_id, device_id, created_at, updated_at)
			VALUES ($1, $2, $3, $4, $5, NULLIF($6::jsonb, '{}'::jsonb), $7, $8, $9, $10, now(), now())`
		if studentID == nil && deviceID == nil {
			query += ` ON CONFLICT (created_by, platform, package_name, rule_type) WHERE student_id IS NULL AND device_id IS NULL
				DO UPDATE SET mode = EXCLUDED.mode, config = EXCLUDED.config, app_label = COALESCE(EXCLUDED.app_label, app_block_rules.app_label), updated_at = now()`
		} else if deviceID == nil {
			query += ` ON CONFLICT (created_by, student_id, platform, package_name, rule_type) WHERE student_id IS NOT NULL AND device_id IS NULL
				DO UPDATE SET mode = EXCLUDED.mode, config = EXCLUDED.config, app_label = COALESCE(EXCLUDED.app_label, app_block_rules.app_label), updated_at = now()`
		} else {
			query += ` ON CONFLICT (created_by, device_id, platform, package_name, rule_type) WHERE device_id IS NOT NULL
				DO UPDATE SET mode = EXCLUDED.mode, config = EXCLUDED.config, app_label = COALESCE(EXCLUDED.app_label, app_block_rules.app_label), updated_at = now()`
		}
		if _, err := executor.Exec(r.Context(), query, uuid.New(), platform, packageName, body.RuleType, body.Mode, configJSON, appLabel, t.ID, studentID, deviceID); err != nil {
			return err
		}
		condition, args := appBlockAffectedDevices(t, studentID, deviceID, platform)
		rows, err := executor.Query(r.Context(),
			`UPDATE devices d SET app_block_policy_revision = d.app_block_policy_revision + 1
			 WHERE `+condition+` RETURNING d.id, d.push_token`, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id uuid.UUID
			var token *string
			if err := rows.Scan(&id, &token); err != nil {
				return err
			}
			if platform == appBlockAndroid && token != nil && strings.TrimSpace(*token) != "" {
				nudgeTokens = append(nudgeTokens, *token)
			}
		}
		if err := rows.Err(); err != nil {
			return err
		}
		rows.Close()
		if platform == appBlockIOS {
			if _, err := executor.Exec(r.Context(),
				`UPDATE ios_native_clients n
				 SET desired_policy_revision = d.app_block_policy_revision, updated_at = now()
				 FROM devices d
				 WHERE n.device_id = d.id AND `+condition,
				args...,
			); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		slog.Error("app block rule persistence failed", "err", err)
		http.Error(w, "app policy unavailable", http.StatusServiceUnavailable)
		return
	}
	for _, token := range nudgeTokens {
		token := token
		SafeGo(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if err := sendAndroidCommand(ctx, token, map[string]string{"action": "checkin"}); err != nil {
				slog.Warn("app policy check-in nudge failed", "err", err)
			}
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"platform": platform, "package_name": packageName, "rule_type": body.RuleType, "mode": body.Mode, "student_id": studentID, "device_id": deviceID})
}

func normalizeAppBlockScope(ctx context.Context, t teacherCtx, body appBlockRuleRequest) (*uuid.UUID, *uuid.UUID, error) {
	scope := strings.ToLower(strings.TrimSpace(body.Scope))
	switch scope {
	case "teacher":
		if body.StudentID != nil || body.DeviceID != nil {
			return nil, nil, fmt.Errorf("teacher scope cannot target a student or device")
		}
		return nil, nil, nil
	case "student":
		if body.StudentID == nil || body.DeviceID != nil {
			return nil, nil, fmt.Errorf("student scope requires a student")
		}
		owned, err := studentOwned(ctx, db.Pool, *body.StudentID, t)
		if err != nil {
			return nil, nil, fmt.Errorf("student not found")
		}
		if !owned {
			return nil, nil, fmt.Errorf("forbidden")
		}
		return body.StudentID, nil, nil
	case "device":
		if body.StudentID == nil || body.DeviceID == nil {
			return nil, nil, fmt.Errorf("device scope requires a student and device")
		}
		owned, err := deviceOwned(ctx, db.Pool, *body.DeviceID, t)
		if err != nil {
			return nil, nil, fmt.Errorf("device not found")
		}
		if !owned {
			return nil, nil, fmt.Errorf("forbidden")
		}
		var actualStudent uuid.UUID
		if err := db.Pool.QueryRow(ctx, "SELECT student_id FROM devices WHERE id = $1", *body.DeviceID).Scan(&actualStudent); err != nil {
			return nil, nil, fmt.Errorf("device not found")
		}
		if actualStudent != *body.StudentID {
			return nil, nil, fmt.Errorf("device does not belong to student")
		}
		return body.StudentID, body.DeviceID, nil
	default:
		return nil, nil, fmt.Errorf("scope must be teacher, student, or device")
	}
}

func statusForAppBlockError(err error) int {
	switch err.Error() {
	case "forbidden":
		return http.StatusForbidden
	case "student not found", "device not found":
		return http.StatusNotFound
	default:
		return http.StatusBadRequest
	}
}

func appBlockAffectedDevices(t teacherCtx, studentID, deviceID *uuid.UUID, platform string) (string, []any) {
	condition := "d.platform = $1"
	args := []any{platform}
	if deviceID != nil {
		return condition + " AND d.id = $2", append(args, *deviceID)
	}
	if studentID != nil {
		return condition + " AND d.student_id = $2", append(args, *studentID)
	}
	if t.Role == "dev" {
		return condition + " AND d.student_id IN (SELECT id FROM users WHERE role = 'student')", args
	}
	return condition + " AND d.student_id IN (SELECT id FROM users WHERE role = 'student' AND created_by = $2)", append(args, t.ID)
}
