package api

import (
	"context"
	"errors"
	"math"
	"net/http"
	"time"

	"core/internal/db"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

// ── Teacher iOS status + on-demand inventory endpoints ───────────────────────
//
// All endpoints reuse teacher ownership checks and issue only trusted Vidi
// commands. Teachers never submit arbitrary MDM plists or profiles.

// iosDeviceStatus is the iOS enrichment added to the teacher device detail
// response. All values are server-derived; nothing here reads student
// identifiers or cellular information.
type iosDeviceStatus struct {
	MdmState           string           `json:"mdm_state"`
	LastMdmContact     *time.Time       `json:"last_mdm_contact"`
	OsVersion          *string          `json:"os_version,omitempty"`
	Model              *string          `json:"model,omitempty"`
	BatteryLevel       *float64         `json:"battery_level,omitempty"`
	AvailableStorage   any              `json:"available_storage,omitempty"`
	Profiles           []profileSummary `json:"profiles,omitempty"`
	InventoryTimestamp *time.Time       `json:"inventory_timestamp,omitempty"`
	InstalledAppsAt    *time.Time       `json:"installed_apps_timestamp,omitempty"`
	InventoryState     string           `json:"inventory_state"`
	ProfilesState      string           `json:"profiles_state"`
	AppsState          string           `json:"apps_state"`
	DNSState           string           `json:"dns_state"`
	DNSLastActivity    *time.Time       `json:"dns_last_activity,omitempty"`
	ManagementRemoved  bool             `json:"management_removed"`
}

// attachIOSStatus fills ios fields from the persisted inventory/profiles for
// an iOS device. Cheap and read-only.
func attachIOSStatus(ctx context.Context, d *deviceResponse) {
	deviceID, err := uuid.Parse(d.ID)
	if err != nil {
		return
	}
	ios := iosDeviceStatus{
		MdmState:       "enrolled",
		InventoryState: "not_requested",
		ProfilesState:  "not_requested",
		AppsState:      "not_requested",
		DNSState:       "not_requested",
	}
	if fields, capturedAt, err := loadInventoryFields(ctx, deviceID); err == nil {
		ios.InventoryTimestamp = capturedAt
		ios.InventoryState = "success"
		ios.OsVersion = nullableString(fields, "OSVersion", d.OsVersion)
		model := resolveIOSModel(stringField(fields, "ProductName"), stringField(fields, "ModelName"), stringField(fields, "Model"))
		if model != "" {
			ios.Model = &model
		} else {
			ios.Model = d.Model
		}
		ios.BatteryLevel = batteryLevelFromFields(fields)
		ios.AvailableStorage = fieldValue(fields, "AvailableDeviceCapacity")
	}
	ios.LastMdmContact = d.LastManagementCheckin
	// Profile-only operation does not depend on dormant companion telemetry.
	summaries, err := collectProfileSummaries(ctx, deviceID)
	if err == nil {
		ios.Profiles = summaries
	}
	var profileListAt *time.Time
	if err := dbForContext(ctx).QueryRow(ctx,
		`SELECT COALESCE(
			(SELECT captured_at FROM mdm_profile_list_inventory WHERE device_id = $1),
			(SELECT MAX(last_profile_list_at) FROM mdm_profiles WHERE device_id = $1)
		)`, deviceID,
	).Scan(&profileListAt); err == nil && profileListAt != nil {
		ios.ProfilesState = "success"
	} else {
		ios.ProfilesState = latestMDMRequestState(ctx, deviceID, []string{"ProfileList"})
	}
	var appsAt *time.Time
	if err := dbForContext(ctx).QueryRow(ctx,
		`SELECT captured_at FROM mdm_installed_app_inventory WHERE device_id = $1`, deviceID,
	).Scan(&appsAt); err == nil && appsAt != nil {
		ios.InstalledAppsAt = appsAt
		ios.AppsState = "success"
	} else {
		ios.AppsState = latestMDMRequestState(ctx, deviceID, []string{"InstalledApplicationList"})
	}
	activity, activityErr := loadRecentDNSActivity(ctx, deviceID)
	ios.DNSLastActivity = activity.lastActivity
	graceInfo, graceErr := loadDNSGraceInfo(ctx, deviceID)
	if activityErr != nil || graceErr != nil {
		// A database read failure must never manufacture a healthy DNS state.
		ios.DNSState = "waiting"
	} else {
		ios.DNSState = dnsStateForActivity(activity, graceInfo, time.Now())
	}
	if d.EnrollmentStatus == "removed" {
		ios.MdmState = "removed"
		ios.ManagementRemoved = true
	}
	d.IOS = &ios
}

func latestMDMRequestState(ctx context.Context, deviceID uuid.UUID, requestTypes []string) string {
	var state string
	err := dbForContext(ctx).QueryRow(ctx,
		`SELECT state FROM mdm_commands
		 WHERE device_id = $1 AND request_type = ANY($2::text[]) AND purpose NOT IN ('ios:AppCompliance','ios:AppRemediation')
		 ORDER BY created_at DESC LIMIT 1`,
		deviceID, requestTypes,
	).Scan(&state)
	if err != nil {
		return "not_requested"
	}
	switch state {
	case CommandStateQueued, CommandStatePending, CommandStateNotNow, CommandStateAcked:
		return "pending"
	case CommandStateFailed:
		return "failed"
	default:
		return "not_requested"
	}
}

func nullableString(fields map[string]any, key string, fallback *string) *string {
	if v, ok := fields[key].(string); ok && v != "" {
		return &v
	}
	return fallback
}

func fieldValue(fields map[string]any, key string) any {
	if v, ok := fields[key]; ok {
		return v
	}
	return nil
}

// batteryLevelFromFields converts Apple's 0.0–1.0 BatteryLevel response to a
// nullable server value. Apple uses -1.0 when MDM cannot determine the level;
// invalid or legacy integer values are also treated as unknown.
func batteryLevelFromFields(fields map[string]any) *float64 {
	value, ok := fields["BatteryLevel"]
	if !ok {
		return nil
	}
	var level float64
	switch v := value.(type) {
	case float64:
		level = v
	case float32:
		level = float64(v)
	case int:
		level = float64(v)
	case int64:
		level = float64(v)
	default:
		return nil
	}
	if math.IsNaN(level) || math.IsInf(level, 0) || level < 0 || level > 1 {
		return nil
	}
	return &level
}

const manualProfileListPendingStaleness = 15 * time.Minute

// refreshProfileListForTeacher makes an explicit refresh useful even when an
// older local ProfileList row never reached a terminal state. Recent pending
// work is nudged through NanoMDM rather than duplicated. A command that has
// remained pending beyond the manual-refresh window is retired locally so a
// fresh, read-only ProfileList can be queued with a new UUID.
func refreshProfileListForTeacher(ctx context.Context, deviceID uuid.UUID, enrollmentID string) error {
	if _, err := enqueueCommand(ctx, deviceID, enrollmentID,
		ProfileListCommandPlist(), CommandPurposeProfileList, "",
	); err == nil {
		return nil
	} else if !errors.Is(err, errCommandDuplicatePending) {
		return err
	}

	var createdAt time.Time
	if err := dbForContext(ctx).QueryRow(ctx,
		`SELECT created_at FROM mdm_commands
		 WHERE device_id = $1 AND purpose = $2 AND state = ANY($3::text[])
		 ORDER BY created_at DESC LIMIT 1`,
		deviceID, CommandPurposeProfileList, cmdPendingStates(),
	).Scan(&createdAt); err != nil {
		return err
	}

	if time.Since(createdAt) < manualProfileListPendingStaleness {
		_, err := nudgeComplianceCommand(ctx, enrollmentID)
		return err
	}

	cutoff := time.Now().UTC().Add(-manualProfileListPendingStaleness)
	if _, err := dbForContext(ctx).Exec(ctx,
		`UPDATE mdm_commands
		 SET state = $1, error_message = $2, completed_at = now()
		 WHERE device_id = $3 AND purpose = $4 AND state = ANY($5::text[])
		   AND created_at <= $6`,
		CommandStateFailed, "stale ProfileList superseded by manual refresh",
		deviceID, CommandPurposeProfileList, cmdPendingStates(), cutoff,
	); err != nil {
		return err
	}

	_, err := enqueueCommand(ctx, deviceID, enrollmentID,
		ProfileListCommandPlist(), CommandPurposeProfileList, "",
	)
	if errors.Is(err, errCommandDuplicatePending) {
		_, err = nudgeComplianceCommand(ctx, enrollmentID)
	}
	return err
}

// HandleTeacherRefreshIOSStatus issues a fresh ProfileList (and a
// DeviceInformation when cached inventory is stale) for an owned iOS device.
func HandleTeacherRefreshIOSStatus(w http.ResponseWriter, r *http.Request) {
	t := teacherFromCtx(r.Context())
	deviceID, udid, _, ok := ownedIOSDevice(w, r, t)
	if !ok {
		return
	}
	if err := refreshProfileListForTeacher(r.Context(), deviceID, udid); err != nil {
		http.Error(w, "mdm command failed", http.StatusServiceUnavailable)
		return
	}
	stale, err := inventoryIsStale(r.Context(), deviceID)
	if err != nil {
		http.Error(w, "mdm inventory state unavailable", http.StatusServiceUnavailable)
		return
	}
	if stale {
		if _, err := enqueueCommand(r.Context(), deviceID, udid,
			DeviceInformationCommandPlist(), CommandPurposeDeviceInformation, "",
		); err != nil && !errors.Is(err, errCommandDuplicatePending) {
			http.Error(w, "mdm command failed", http.StatusServiceUnavailable)
			return
		}
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"delivery": "pending_reconciliation"})
}

// HandleTeacherRefreshIOSApps issues an on-demand InstalledApplicationList for
// an owned iOS device.
func HandleTeacherRefreshIOSApps(w http.ResponseWriter, r *http.Request) {
	t := teacherFromCtx(r.Context())
	deviceID, udid, _, ok := ownedIOSDevice(w, r, t)
	if !ok {
		return
	}
	if _, err := enqueueCommand(r.Context(), deviceID, udid,
		InstalledApplicationListCommandPlist(), CommandPurposeInstalledAppList, "",
	); err != nil && !errors.Is(err, errCommandDuplicatePending) {
		http.Error(w, "mdm command failed", http.StatusServiceUnavailable)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"delivery": "pending_reconciliation"})
}

// HandleTeacherReconcileIOSProfiles re-evaluates Vidi's desired profiles and
// enqueues installs for any missing or outdated ones.
func HandleTeacherReconcileIOSProfiles(w http.ResponseWriter, r *http.Request) {
	t := teacherFromCtx(r.Context())
	deviceID, _, _, ok := ownedIOSDevice(w, r, t)
	if !ok {
		return
	}
	if err := reconcileDesiredProfilesAfterReport(r.Context(), deviceID); err != nil {
		http.Error(w, "reconciliation failed", http.StatusServiceUnavailable)
		return
	}
	summaries, err := collectProfileSummaries(r.Context(), deviceID)
	if err != nil {
		http.Error(w, "could not read profile state", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, summaries)
}

// HandleTeacherListIOSApps returns the stored on-demand app inventory for an
// owned device. Never exposes one student's inventory to another teacher.
func HandleTeacherListIOSApps(w http.ResponseWriter, r *http.Request) {
	t := teacherFromCtx(r.Context())
	deviceID, _, _, ok := ownedIOSDevice(w, r, t)
	if !ok {
		return
	}
	rows, err := db.Pool.Query(r.Context(),
		`SELECT bundle_id, name, version, captured_at
		 FROM mdm_installed_apps WHERE device_id = $1
		 ORDER BY name ASC`, deviceID,
	)
	if err != nil {
		http.Error(w, "could not read app inventory", http.StatusInternalServerError)
		return
	}
	defer rows.Close()
	type appRow struct {
		BundleID   string    `json:"bundle_id"`
		Name       string    `json:"name"`
		Version    *string   `json:"version"`
		CapturedAt time.Time `json:"captured_at"`
	}
	apps := make([]appRow, 0, 16)
	for rows.Next() {
		var a appRow
		if err := rows.Scan(&a.BundleID, &a.Name, &a.Version, &a.CapturedAt); err != nil {
			http.Error(w, "could not read app inventory", http.StatusInternalServerError)
			return
		}
		apps = append(apps, a)
	}
	writeJSON(w, http.StatusOK, apps)
}

// ownedIOSDevice resolves and authorizes an iOS device by path id.
func ownedIOSDevice(w http.ResponseWriter, r *http.Request, t teacherCtx) (uuid.UUID, string, string, bool) {
	deviceID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.Error(w, "invalid device id", http.StatusBadRequest)
		return uuid.Nil, "", "", false
	}
	owned, err := deviceOwned(r.Context(), dbForContext(r.Context()), deviceID, t)
	if err != nil {
		http.Error(w, "device not found", http.StatusNotFound)
		return uuid.Nil, "", "", false
	}
	if !owned {
		http.Error(w, "forbidden", http.StatusForbidden)
		return uuid.Nil, "", "", false
	}
	var udid, platform string
	if err := dbForContext(r.Context()).QueryRow(r.Context(),
		"SELECT udid, platform FROM devices WHERE id = $1", deviceID,
	).Scan(&udid, &platform); err != nil {
		http.Error(w, "device not found", http.StatusNotFound)
		return uuid.Nil, "", "", false
	}
	if platform != "ios" {
		http.Error(w, "not an iOS device", http.StatusBadRequest)
		return uuid.Nil, "", "", false
	}
	return deviceID, udid, platform, true
}
