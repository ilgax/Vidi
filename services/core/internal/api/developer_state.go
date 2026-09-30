package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"regexp"
	"sort"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// This is deliberately a closed schema, never a preference name/value API.
type devSettings struct {
	DevMode        bool     `json:"dev_mode"`
	BypassBlocking bool     `json:"bypass_blocking"`
	StealthMode    bool     `json:"stealth_mode"`
	HiddenPackages []string `json:"hidden_packages"`
}

var androidPackagePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*(\.[A-Za-z][A-Za-z0-9_]*)+$`)

func (s *devSettings) UnmarshalJSON(data []byte) error {
	type plain devSettings
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	if len(fields) != 4 {
		return errors.New("all four settings required")
	}
	for _, key := range []string{"dev_mode", "bypass_blocking", "stealth_mode", "hidden_packages"} {
		raw, ok := fields[key]
		if !ok || string(raw) == "null" {
			return errors.New("invalid setting")
		}
	}
	var next plain
	if err := json.Unmarshal(data, &next); err != nil {
		return err
	}
	*s = devSettings(next)
	return s.normalize()
}
func (s *devSettings) normalize() error {
	if len(s.HiddenPackages) > 500 {
		return devFail("invalid_hidden_packages", 400)
	}
	seen := map[string]bool{}
	packages := []string{}
	for _, pkg := range s.HiddenPackages {
		if len(pkg) > 255 || !androidPackagePattern.MatchString(pkg) {
			return devFail("invalid_hidden_packages", 400)
		}
		if !seen[pkg] {
			packages = append(packages, pkg)
			seen[pkg] = true
		}
	}
	sort.Strings(packages)
	s.HiddenPackages = packages
	return nil
}

type devState struct {
	DeviceID        uuid.UUID    `json:"device_id"`
	Revision        int64        `json:"revision"`
	Desired         devSettings  `json:"desired"`
	UpdatedAt       time.Time    `json:"updated_at"`
	UpdatedBy       *uuid.UUID   `json:"updated_by"`
	AppliedRevision int64        `json:"applied_revision"`
	Actual          *devSettings `json:"actual"`
	ReportedAt      *time.Time   `json:"reported_at"`
	ApplyError      string       `json:"apply_error"`
	Status          string       `json:"status"`
}

func (s devState) syncStatus() string {
	if s.ApplyError != "" {
		return "error"
	}
	if s.Actual != nil && s.AppliedRevision == s.Revision && reflect.DeepEqual(s.Desired, *s.Actual) {
		return "synced"
	}
	return "pending"
}
func loadDevState(ctx context.Context, tx pgx.Tx, device uuid.UUID) (devState, error) {
	state := devState{DeviceID: device}
	_, err := tx.Exec(ctx, `INSERT INTO dev_device_state(device_id) VALUES($1) ON CONFLICT DO NOTHING`, device)
	if err != nil {
		return state, err
	}
	err = tx.QueryRow(ctx, `SELECT revision,desired,updated_at,updated_by,applied_revision,actual,reported_at,apply_error FROM dev_device_state WHERE device_id=$1 FOR UPDATE`, device).Scan(&state.Revision, &state.Desired, &state.UpdatedAt, &state.UpdatedBy, &state.AppliedRevision, &state.Actual, &state.ReportedAt, &state.ApplyError)
	state.Status = state.syncStatus()
	return state, err
}
func devElevation(ctx context.Context, tx pgx.Tx, r *http.Request, actor uuid.UUID) error {
	token := r.Header.Get("X-Dev-Control-Elevation")
	if token == "" {
		return devFail("remote_elevation_required", 403)
	}
	var valid bool
	err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM dev_control_elevations e JOIN users u ON u.id=e.user_id
 WHERE e.token_hash=$1 AND e.user_id=$2 AND e.purpose='remote_dev_controls' AND e.expires_at>now()
 AND e.login_hash=$3 AND e.auth_version=u.auth_version AND u.is_active AND u.role='dev')`, devHash(token), actor, devHash(r.Header.Get("Authorization"))).Scan(&valid)
	if err != nil {
		return err
	}
	if !valid {
		return devFail("remote_elevation_expired", 403)
	}
	return nil
}
func devPortalSession(ctx context.Context, tx pgx.Tx, r *http.Request, device uuid.UUID) (*uuid.UUID, error) {
	token := r.Header.Get("X-Dev-Portal-Session")
	if token == "" {
		return nil, devFail("portal_session_required", 403)
	}
	var actor *uuid.UUID
	err := tx.QueryRow(ctx, `SELECT t.actor_id FROM dev_portal_sessions s JOIN dev_auth_transactions t ON t.id=s.transaction_id
 LEFT JOIN users u ON u.id=t.actor_id WHERE s.token_hash=$1 AND s.device_id=$2 AND s.purpose='android_dev_portal'
 AND s.expires_at>now() AND t.status='completed'
 AND (NOT(t.policy_snapshot ? 'passkey') OR (u.is_active AND u.role='dev'))`, devHash(token), device).Scan(&actor)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, devFail("portal_session_expired", 403)
	}
	return actor, err
}
func HandleRemoteDevState(w http.ResponseWriter, r *http.Request) {
	if err := handleDevState(w, r, true); err != nil {
		devErrorResponse(w, err)
	}
}
func HandleDeviceDevState(w http.ResponseWriter, r *http.Request) {
	if err := handleDevState(w, r, false); err != nil {
		devErrorResponse(w, err)
	}
}
func handleDevState(w http.ResponseWriter, r *http.Request, remote bool) error {
	var device uuid.UUID
	var actor *uuid.UUID
	var err error
	if remote {
		id, actorErr := devActor(r)
		if actorErr != nil {
			return actorErr
		}
		actor = &id
		device, err = uuid.Parse(chi.URLParam(r, "id"))
		if err != nil {
			return devFail("invalid_device", 400)
		}
	} else {
		device, err = devDeviceIdentity(r)
		if err != nil {
			return err
		}
	}
	ctx := r.Context()
	tx, err := devBegin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	mutation := r.Method == http.MethodPatch
	// Reconciliation remains available while access is blocked, to acknowledge
	// previously desired state. Only humans' new mutations are gated here.
	if err = devDevice(ctx, tx, device, mutation); err != nil {
		return err
	}
	if mutation {
		if remote {
			if err = devLockActor(ctx, tx, *actor); err != nil {
				return err
			}
			err = devElevation(ctx, tx, r, *actor)
		} else {
			actor, err = devPortalSession(ctx, tx, r, device)
			if err == nil && actor != nil {
				err = devLockActor(ctx, tx, *actor)
			}
		}
		if err != nil {
			return err
		}
	}
	state, err := loadDevState(ctx, tx, device)
	if err != nil {
		return err
	}
	if mutation {
		var body struct {
			ExpectedRevision int64        `json:"expected_revision"`
			Settings         *devSettings `json:"settings"`
		}
		if err = devDecode(w, r, &body); err != nil {
			return err
		}
		if body.Settings == nil {
			return devFail("invalid_settings", 400)
		}
		if err = body.Settings.normalize(); err != nil {
			return err
		}
		if body.ExpectedRevision != state.Revision {
			return devFail("stale_revision", 409)
		}
		source := "android_dev_portal"
		if remote {
			source = "dashboard"
		}
		before, _ := json.Marshal(state.Desired)
		after, _ := json.Marshal(body.Settings)
		var oldValues, newValues map[string]any
		_ = json.Unmarshal(before, &oldValues)
		_ = json.Unmarshal(after, &newValues)
		for _, setting := range []string{"dev_mode", "bypass_blocking", "stealth_mode", "hidden_packages"} {
			if !reflect.DeepEqual(oldValues[setting], newValues[setting]) {
				if err = devAudit(ctx, tx, actor, device, source, setting, oldValues[setting], newValues[setting]); err != nil {
					return err
				}
			}
		}
		_, err = tx.Exec(ctx, `UPDATE dev_device_state SET revision=revision+1,desired=$2,updated_by=$3,updated_at=now(),apply_error='' WHERE device_id=$1`, device, body.Settings, actor)
		if err != nil {
			return err
		}
		state, err = loadDevState(ctx, tx, device)
		if err != nil {
			return err
		}
	} else if r.Method == http.MethodPost && !remote {
		var body struct {
			AppliedRevision int64        `json:"applied_revision"`
			Actual          *devSettings `json:"actual"`
			ApplyError      string       `json:"apply_error"`
		}
		if err = devDecode(w, r, &body); err != nil {
			return err
		}
		if body.Actual == nil {
			return devFail("invalid_actual_state", 400)
		}
		if body.AppliedRevision != state.Revision || body.AppliedRevision < state.AppliedRevision {
			return devFail("stale_revision", 409)
		}
		if body.ApplyError != "" && body.ApplyError != "device_apply_failed" {
			return devFail("invalid_apply_status", 400)
		}
		if body.ApplyError == "" && !reflect.DeepEqual(*body.Actual, state.Desired) {
			return devFail("actual_state_mismatch", 409)
		}
		// An error reports observed values, never confirms application of this revision.
		applied := body.AppliedRevision
		if body.ApplyError != "" {
			applied = state.AppliedRevision
		}
		_, err = tx.Exec(ctx, `UPDATE dev_device_state SET applied_revision=$2,actual=$3,reported_at=now(),apply_error=$4 WHERE device_id=$1`, device, applied, body.Actual, body.ApplyError)
		if err != nil {
			return err
		}
		state, err = loadDevState(ctx, tx, device)
		if err != nil {
			return err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return err
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, state)
	return nil
}

// Persistent desired state is authoritative for server scoring too. This avoids
// losing Dev Mode on Core restart or disagreeing across Core replicas.
func IsDevMode(ctx context.Context, device uuid.UUID) bool {
	pool := dbForContext(ctx)
	if pool == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var enabled bool
	err := pool.QueryRow(ctx, `SELECT COALESCE((desired->>'dev_mode')::boolean,false) FROM dev_device_state WHERE device_id=$1`, device).Scan(&enabled)
	return err == nil && enabled
}

// stealthVisible is a SQL predicate that drops a package a developer has
// hidden on the reporting device with stealth mode, so teacher-facing app
// lists and screen time never show it, including reports sent before it was
// hidden. device and pkg are SQL expressions for the device id and package.
func stealthVisible(device, pkg string) string {
	return fmt.Sprintf(`NOT EXISTS (SELECT 1 FROM dev_device_state stealth
		WHERE stealth.device_id = %s
		  AND COALESCE((stealth.desired->>'stealth_mode')::boolean, false)
		  AND stealth.desired->'hidden_packages' @> to_jsonb(%s::text))`, device, pkg)
}
