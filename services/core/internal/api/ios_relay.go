package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"core/internal/relayconfig"
	"core/internal/relayidentity"
)

const relayPurpose = "ios:RelayProfile"

type relayStatus struct {
	StudentID         *uuid.UUID              `json:"-"`
	MonitoredSince    *time.Time              `json:"-"`
	Desired           relayconfig.Desired     `json:"desired"`
	Revision          string                  `json:"revision"`
	ProfileState      string                  `json:"profile_state"`
	Authentication    string                  `json:"authentication"`
	Health            string                  `json:"health"`
	LastAuthenticated *time.Time              `json:"last_authenticated_at"`
	PolicyState       string                  `json:"policy_state"`
	Observation       relayconfig.Observation `json:"-"`
	Enrollment        string                  `json:"-"`
	DNS, Management   *time.Time              `json:"-"`
}

func relayRuntime(ctx context.Context, exec sqlExecutor) (relayconfig.Config, error) {
	disabled := false
	c := relayconfig.Config{FleetEnabled: &disabled, RelayEndpoint: relayconfig.Endpoint}
	var data []byte
	err := exec.QueryRow(ctx, `SELECT value FROM system_settings WHERE key='ios_relay'`).Scan(&data)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	if err = json.Unmarshal(data, &c); err != nil {
		return c, errors.New("invalid relay runtime configuration")
	}
	if c.FleetEnabled == nil {
		c.FleetEnabled = &disabled
	}
	return c, nil
}
func loadRelayStatus(ctx context.Context, exec sqlExecutor, id uuid.UUID) (relayStatus, error) {
	s := relayStatus{Authentication: "issuing_identity_unavailable", PolicyState: "unknown"}
	device := relayconfig.Device{ID: id}
	var removed bool
	var reported *time.Time
	err := exec.QueryRow(ctx, `SELECT COALESCE(d.udid,''),COALESCE(i.payload->>'OSVersion',''),i.device_id IS NOT NULL,
 COALESCE(r.runtime_override,'inherit'),d.removed_at IS NOT NULL,CASE WHEN p.captured_at >= COALESCE((SELECT max(c.acknowledged_at) FROM mdm_commands c WHERE c.device_id=d.id AND c.profile_identifier=$2),'-infinity'::timestamptz) THEN p.captured_at END,COALESCE(m.installed,false),
 COALESCE(m.observed_payload_identifier,''),COALESCE(m.observed_payload_uuid,''),r.last_authenticated_at,COALESCE(r.policy_state,'unknown'),d.last_dns_at,d.last_management_checkin,
 EXISTS(SELECT 1 FROM mdm_commands c WHERE c.device_id=d.id AND c.profile_identifier=$2 AND c.state IN ('queued','pending','not_now')),d.student_id,m.installed_at
 FROM devices d LEFT JOIN mdm_inventory i ON i.device_id=d.id LEFT JOIN ios_relay_devices r ON r.device_id=d.id
 LEFT JOIN mdm_profile_list_inventory p ON p.device_id=d.id AND p.generation=d.ios_enrollment_generation LEFT JOIN mdm_profiles m ON m.device_id=d.id AND m.identifier=$2
 WHERE d.id=$1 AND d.platform='ios'`, id, relayconfig.Identifier).Scan(&s.Enrollment, &device.OSVersion, &device.HasDeviceInformation, &device.Override, &removed, &reported, &s.Observation.Installed, &s.Observation.PayloadIdentifier, &s.Observation.PayloadUUID, &s.LastAuthenticated, &s.PolicyState, &s.DNS, &s.Management, &s.Observation.Pending, &s.StudentID, &s.MonitoredSince)
	if err != nil {
		return s, err
	}
	if removed {
		device.Override = relayconfig.Disabled
	}
	if reported != nil {
		s.Observation.ReportedAt = *reported
	}
	config, err := relayRuntime(ctx, exec)
	if err != nil {
		return s, err
	}
	suspended, err := relayGuardSuspended(ctx, exec)
	if err != nil {
		return s, err
	}
	if suspended {
		// Relay itself is unusable: remove the profile so the iPad keeps
		// DNS-filtered internet; it is reinstalled when Relay recovers.
		device.Override = relayconfig.Disabled
	}
	device.IdentityRevision, err = relayDesiredIdentity(ctx, exec, id)
	if err != nil {
		return s, err
	}
	// Authentication state reflects the real keyring/issuer infrastructure. It
	// is independent of the policy desired state and is never a rollout gate.
	s.Authentication, _ = relayAuthenticationState()
	if s.Authentication == "dedicated_pkcs12" {
		var version string
		e := exec.QueryRow(ctx, `SELECT material_key_version FROM ios_relay_identities WHERE device_id=$1`, id).Scan(&version)
		if e != nil && !errors.Is(e, pgx.ErrNoRows) {
			return s, e
		}
		if e == nil {
			keys, keyErr := relayKeys()
			if keyErr != nil || !keys.HasVersion(version) {
				s.Authentication = "storage_key_unavailable"
			}
		}
	}
	s.Desired, err = relayconfig.Resolve(device, config)
	if err != nil {
		return s, err
	}
	s.Revision = s.Desired.Revision()
	s.ProfileState = "unknown"
	if profileListIsFresh(reported) {
		s.ProfileState = "missing"
		if s.Observation.Installed {
			s.ProfileState = "outdated"
			if s.Observation.PayloadIdentifier == relayconfig.Identifier && s.Observation.PayloadUUID == s.Desired.PayloadUUID() {
				s.ProfileState = "current"
			}
		}
	}
	if s.Observation.Pending {
		s.ProfileState = "pending"
	}
	s.Health = relayHealth(s.Desired.Mode, s.Authentication, s.LastAuthenticated, s.DNS, s.Management, s.PolicyState, time.Now())
	return s, nil
}

// Absence uses 6h/18h evidence windows. Profile presence never proves transport health.
// Authentication reports the actual infrastructure/authentication state and never
// downgrades the policy desired state.
func relayHealth(mode relayconfig.Mode, authentication string, relay, dns, mdm *time.Time, policy string, now time.Time) string {
	switch mode {
	case relayconfig.Unknown, relayconfig.Unsupported, relayconfig.DisabledMode, relayconfig.FleetDisabled:
		return string(mode)
	}
	if authentication != "dedicated_pkcs12" {
		return authentication
	}
	fresh := func(at *time.Time, window time.Duration) bool {
		return at != nil && !at.After(now) && now.Sub(*at) < window
	}
	if fresh(relay, 6*time.Hour) {
		if policy == "fail_open" || policy == "last_known_good" {
			return policy
		}
		if !fresh(dns, 18*time.Hour) {
			return "dns_inconsistency"
		}
		return "healthy"
	}
	if fresh(dns, 6*time.Hour) {
		if relay == nil {
			return "awaiting_first_activity"
		}
		return "relay_absent_with_dns_evidence"
	}
	if fresh(mdm, 6*time.Hour) {
		return "network_investigation"
	}
	return "likely_offline"
}
func reconcileRelayDevice(ctx context.Context, id uuid.UUID) error {
	if ctx.Value(operationAcceptanceKey{}) != true {
		if err := dispatchRelayDevice(ctx, id); err != nil {
			return err
		}
	}
	var status relayStatus
	var queued *mdmCommandResult
	var command []byte
	var enrollment string
	var refresh bool
	err := withDBTransaction(ctx, func(exec sqlExecutor) error {
		// Serialize runtime decisions with override writes, and protect the fleet snapshot.
		if _, err := exec.Exec(ctx, `SELECT pg_advisory_xact_lock_shared(hashtextextended('relay-runtime',0)),pg_advisory_xact_lock(hashtextextended($1,0))`, "relay:"+id.String()); err != nil {
			return err
		}
		if actor, ok := ctx.Value(profileRepairTeacherKey{}).(teacherCtx); ok {
			if _, err := exec.Exec(ctx, `SELECT pg_advisory_xact_lock_shared(hashtextextended('ios-profile-repair-runtime',0))`); err != nil {
				return err
			}
			if _, err := exec.Exec(ctx, `SELECT id FROM devices WHERE id=$1 FOR UPDATE`, id); err != nil {
				return err
			}
			owned, err := deviceOwned(ctx, incidentTxDB{exec}, id, actor)
			if err != nil {
				return err
			}
			if !owned {
				return errors.New("profile repair ownership changed")
			}
		}
		s, err := loadRelayStatus(ctx, exec, id)
		if err != nil {
			return err
		}
		var material relayidentity.Material
		infrastructureReady := relayInfrastructureReady()
		if infrastructureReady && !s.Observation.Pending && (s.Desired.Mode == relayconfig.Strict || s.Desired.Mode == relayconfig.Weaker) {
			material, err = ensureRelayIdentity(ctx, exec, id)
			if err != nil {
				return err
			}
			s, err = loadRelayStatus(ctx, exec, id)
			if err != nil {
				return err
			}
		}
		status = s
		enrollment = s.Enrollment
		if _, err = exec.Exec(ctx, `INSERT INTO ios_relay_devices(device_id,desired_hash,desired_uuid,mode,profile_state,resolved_at) VALUES($1,$2,$3,$4,$5,now()) ON CONFLICT(device_id) DO UPDATE SET desired_hash=EXCLUDED.desired_hash,desired_uuid=EXCLUDED.desired_uuid,mode=EXCLUDED.mode,profile_state=EXCLUDED.profile_state,resolved_at=now()`, id, s.Revision, s.Desired.PayloadUUID(), s.Desired.Mode, s.ProfileState); err != nil {
			return err
		}
		refresh = !s.Observation.Pending && s.ProfileState == "unknown" && (s.Observation.Installed || (infrastructureReady && (s.Desired.Mode == relayconfig.Strict || s.Desired.Mode == relayconfig.Weaker)))
		action := relayconfig.DeliveryAction(s.Desired, s.Observation, time.Now(), infrastructureReady)
		if ctx.Value(profileRepairTeacherKey{}) != nil && action != relayconfig.Install {
			return nil
		}
		if action == relayconfig.Install {
			// Relay owns its lifecycle. Profile Repair rollout never gates Relay
			// desired-state convergence; infrastructure readiness is validated and
			// reported separately, and an unsafe plaintext install is never emitted.
			if !relayInfrastructureReady() {
				return errors.New("relay infrastructure unavailable")
			}
			if enrollment == "" {
				return errors.New("relay installation requires enrollment")
			}
			result, body, e := sealRelayInstall(ctx, exec, id, enrollment, s.Desired, material)
			if e == nil {
				queued = &result
				command = body
			}
			return e
		}
		if action != relayconfig.Remove {
			return nil
		}
		if enrollment == "" {
			return errors.New("relay removal requires enrollment")
		}
		if _, err = exec.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, id.String()+":"+relayPurpose+":"+relayconfig.Identifier); err != nil {
			return err
		}
		var pending bool
		if err = exec.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM mdm_commands WHERE device_id=$1 AND profile_identifier=$2 AND state IN ('queued','pending','not_now'))`, id, relayconfig.Identifier).Scan(&pending); err != nil {
			return err
		}
		if pending {
			return nil
		}
		commandID := uuid.New()
		command = replaceCommandUUID(RemoveProfileCommandPlist(relayconfig.Identifier), commandID.String())
		result, err := insertQueuedCommandWithExecutor(ctx, exec, id, enrollment, commandID, command, relayPurpose, relayconfig.Identifier)
		if err == nil {
			queued = &result
			_, err = exec.Exec(ctx, `UPDATE mdm_commands SET relay_desired_hash=$2 WHERE command_uuid=$1`, commandID, s.Revision)
		}
		return err
	})
	if err != nil {
		return err
	}
	if ctx.Value(operationAcceptanceKey{}) == true {
		return nil
	}
	observeRelayStatus(ctx, status)
	if refresh && enrollment != "" {
		_, err := enqueueCommand(context.WithValue(ctx, profilePeriodicKey{}, true), id, enrollment, ProfileListCommandPlist(), CommandPurposeProfileList, "")
		if err != nil && !errors.Is(err, errCommandDuplicatePending) {
			return err
		}
	}
	if queued != nil {
		return dispatchRelayDevice(ctx, id)
	}
	return nil
}

// StartRelayReconciler bounds each scan and refreshes effective state after runtime/OS changes.
func StartRelayReconciler(ctx context.Context) {
	go func() {
		timer := time.NewTicker(time.Minute)
		defer timer.Stop()
		cursor := uuid.Nil
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
				attempt, cancel := context.WithTimeout(ctx, 50*time.Second)
				rows, err := dbForContext(attempt).Query(attempt, `SELECT id FROM devices WHERE platform='ios' AND id>$1 ORDER BY id LIMIT 100`, cursor)
				if err != nil {
					cancel()
					continue
				}
				ids := []uuid.UUID{}
				for rows.Next() {
					var id uuid.UUID
					if rows.Scan(&id) == nil {
						ids = append(ids, id)
					}
				}
				rows.Close()
				if len(ids) < 100 {
					cursor = uuid.Nil
				} else {
					cursor = ids[len(ids)-1]
				}
				for _, id := range ids {
					if err := reconcileRelayDevice(attempt, id); err != nil {
						slog.Warn("Relay reconciliation unavailable", "device_id", id, "event_type", "relay.reconcile_failed", "reason", relayFailureReason(err))
					}
				}
				cancel()
			}
		}
	}()
}
func relayDeviceAccess(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	if !complianceDeveloper(r) {
		http.Error(w, "dev role required", http.StatusForbidden)
		return uuid.Nil, false
	}
	id, ok := deviceIDParam(w, r)
	if !ok {
		return uuid.Nil, false
	}
	owned, err := deviceOwned(r.Context(), dbForContext(r.Context()), id, teacherFromCtx(r.Context()))
	if err != nil || !owned {
		http.Error(w, "forbidden", http.StatusForbidden)
		return uuid.Nil, false
	}
	return id, true
}
func HandleGetRelay(w http.ResponseWriter, r *http.Request) {
	// Internal contract only; teachers use the separate protection projection.
	id, ok := relayDeviceAccess(w, r)
	if !ok {
		return
	}
	s, err := loadRelayStatus(r.Context(), dbForContext(r.Context()), id)
	if err != nil {
		http.Error(w, "relay status unavailable", http.StatusServiceUnavailable)
		return
	}
	writeJSON(w, http.StatusOK, s)
}
func HandleSetRelay(w http.ResponseWriter, r *http.Request) {
	id, ok := relayDeviceAccess(w, r)
	if !ok {
		return
	}
	var request struct {
		Override relayconfig.Override `json:"override"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if decodeStrictJSON(r, &request) != nil || request.Override != relayconfig.Inherit && request.Override != relayconfig.Enabled && request.Override != relayconfig.Disabled {
		http.Error(w, "invalid relay override", http.StatusBadRequest)
		return
	}
	err := withDBTransaction(r.Context(), func(exec sqlExecutor) error {
		if _, err := exec.Exec(r.Context(), `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, "relay:"+id.String()); err != nil {
			return err
		}
		result, err := exec.Exec(r.Context(), `INSERT INTO ios_relay_devices(device_id,runtime_override) SELECT id,$2 FROM devices WHERE id=$1 AND platform='ios' AND removed_at IS NULL ON CONFLICT(device_id) DO UPDATE SET runtime_override=EXCLUDED.runtime_override`, id, request.Override)
		if err == nil && result.RowsAffected() != 1 {
			return pgx.ErrNoRows
		}
		return err
	})
	if err != nil {
		http.Error(w, "relay override unavailable", http.StatusServiceUnavailable)
		return
	}
	actor, role := auditActor(teacherFromCtx(r.Context()))
	auditEventWithDB(r.Context(), dbForContext(r.Context()), actor.String(), role, "relay_override_set", "device", id.String())
	RecordBlackbox(r.Context(), id, "management", "relay.desired", "info", map[string]any{"status": string(request.Override)})
	// On stale inventory, request ProfileList; installs remain gated at every enqueue boundary.
	if err := reconcileRelayDevice(r.Context(), id); err != nil {
		slog.Warn("Relay reconcile pending", "device_id", id, "event_type", "relay.reconcile_failed", "reason", relayFailureReason(err))
	}
	if enrollment, err := enrollmentIDForDevice(r.Context(), id); err == nil {
		_, _ = enqueueCommand(r.Context(), id, enrollment, ProfileListCommandPlist(), CommandPurposeProfileList, "")
	}
	HandleGetRelay(w, r)
}
func HandleRelayConfig(w http.ResponseWriter, r *http.Request) {
	if teacherFromCtx(r.Context()).Role != "dev" {
		http.Error(w, "dev role required", http.StatusForbidden)
		return
	}
	if r.Method == http.MethodGet {
		c, err := relayRuntime(r.Context(), dbForContext(r.Context()))
		if err != nil {
			http.Error(w, "relay configuration unavailable", http.StatusServiceUnavailable)
			return
		}
		writeJSON(w, http.StatusOK, c)
		return
	}
	var c relayconfig.Config
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	if decodeStrictJSON(r, &c) != nil || c.FleetEnabled == nil {
		http.Error(w, "invalid relay configuration", http.StatusBadRequest)
		return
	}
	d, err := relayconfig.Resolve(relayconfig.Device{ID: uuid.New()}, c)
	if err != nil {
		http.Error(w, "invalid relay configuration", http.StatusBadRequest)
		return
	}
	c.RelayEndpoint = d.Endpoint
	c.AdditionalExcludedDomains = []string{}
	for _, domain := range d.Exclusions {
		if !relayconfig.IsMandatoryExclusion(domain) {
			c.AdditionalExcludedDomains = append(c.AdditionalExcludedDomains, domain)
		}
	}
	data, _ := json.Marshal(c)
	err = withDBTransaction(r.Context(), func(exec sqlExecutor) error {
		if _, err := exec.Exec(r.Context(), `SELECT pg_advisory_xact_lock(hashtextextended('relay-runtime',0))`); err != nil {
			return err
		}
		_, err := exec.Exec(r.Context(), `INSERT INTO system_settings(key,value) VALUES('ios_relay',$1::json) ON CONFLICT(key) DO UPDATE SET value=EXCLUDED.value,updated_at=now()`, string(data))
		return err
	})
	if err != nil {
		http.Error(w, "relay configuration unavailable", http.StatusServiceUnavailable)
		return
	}
	actor, role := auditActor(teacherFromCtx(r.Context()))
	auditEventWithDB(r.Context(), dbForContext(r.Context()), actor.String(), role, "relay_runtime_set", "system", "ios_relay")
	writeJSON(w, http.StatusOK, c)
}
func HandleRelayActivity(w http.ResponseWriter, r *http.Request) {
	id, ok := relayDeviceAccess(w, r)
	if !ok {
		return
	}
	// Never union DNS queries into connection activity. Ownership gate is held by RequireTeacher.
	rows, err := dbForContext(r.Context()).Query(r.Context(), `SELECT bucket_start,hostname,destination_ip,transport,decision,sum(connections)::bigint,sum(blocked)::bigint,sum(uploaded)::bigint,sum(downloaded)::bigint,sum(flow_milliseconds)::bigint FROM relay_activity WHERE device_id=$1 AND bucket_start>=now()-interval '24 hours' GROUP BY bucket_start,hostname,destination_ip,transport,decision ORDER BY bucket_start DESC LIMIT 2000`, id)
	if err != nil {
		http.Error(w, "network activity unavailable", http.StatusServiceUnavailable)
		return
	}
	defer rows.Close()
	type bucket struct {
		Start            time.Time `json:"start"`
		Hostname         string    `json:"hostname"`
		IP               string    `json:"ip"`
		Transport        string    `json:"transport"`
		Decision         string    `json:"decision"`
		Connections      int64     `json:"connections"`
		Blocked          int64     `json:"blocked"`
		Uploaded         int64     `json:"uploaded"`
		Downloaded       int64     `json:"downloaded"`
		FlowMilliseconds int64     `json:"flow_milliseconds"`
	}
	buckets := []bucket{}
	for rows.Next() {
		var b bucket
		if rows.Scan(&b.Start, &b.Hostname, &b.IP, &b.Transport, &b.Decision, &b.Connections, &b.Blocked, &b.Uploaded, &b.Downloaded, &b.FlowMilliseconds) != nil {
			http.Error(w, "network activity unavailable", http.StatusServiceUnavailable)
			return
		}
		buckets = append(buckets, b)
	}
	if rows.Err() != nil {
		http.Error(w, "network activity unavailable", http.StatusServiceUnavailable)
		return
	}
	source := "unavailable"
	if len(buckets) > 0 {
		source = "relay"
	}
	writeJSON(w, http.StatusOK, map[string]any{"source": source, "buckets": buckets, "window_hours": 24, "truncated": len(buckets) == 2000})
}

// relayFailureReason makes reconcile failures diagnosable without logging
// data: Relay's own errors are fixed strings, and database errors are reduced
// to their SQLSTATE and table, never the message, which can quote values.
func relayFailureReason(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		if pgErr.TableName != "" {
			return "sqlstate " + pgErr.Code + " on " + pgErr.TableName
		}
		return "sqlstate " + pgErr.Code
	}
	reason := err.Error()
	if len(reason) > 160 {
		reason = reason[:160]
	}
	return reason
}
