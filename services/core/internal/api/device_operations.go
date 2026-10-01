package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

type deviceOperation struct {
	ProtocolVersion int                `json:"protocol_version"`
	OperationID     string             `json:"operation_id"`
	Kind            string             `json:"kind"`
	DeviceID        string             `json:"device_id"`
	StudentID       string             `json:"student_id"`
	Version         int64              `json:"version"`
	State           string             `json:"state"`
	Terminal        bool               `json:"terminal"`
	ResultCode      string             `json:"result_code,omitempty"`
	Evidence        string             `json:"evidence"`
	AcceptedAt      *time.Time         `json:"accepted_at"`
	UpdatedAt       time.Time          `json:"updated_at"`
	ReceivedAt      *time.Time         `json:"received_at,omitempty"`
	CompletedAt     *time.Time         `json:"completed_at,omitempty"`
	ExpiresAt       *time.Time         `json:"expires_at"`
	DesiredRevision *int64             `json:"desired_revision,omitempty"`
	Snapshot        *operationSnapshot `json:"snapshot,omitempty"`
	Children        []operationChild   `json:"children,omitempty"`
}
type operationSnapshot struct {
	Revision   string    `json:"revision"`
	CapturedAt time.Time `json:"captured_at"`
}
type operationChild struct {
	Kind     string `json:"kind"`
	State    string `json:"state"`
	Evidence string `json:"evidence"`
}
type operationSource struct {
	deviceOperation
	SourceStatus      string `json:"source_status"`
	SourceFailure     string `json:"source_failure"`
	Current           bool   `json:"current"`
	Platform          string `json:"platform"`
	CurrentRevision   int64  `json:"current_revision"`
	DesiredLocked     bool   `json:"desired_locked"`
	AppliedRevision   int64  `json:"applied_revision"`
	AppliedActive     bool   `json:"applied_active"`
	Removed           bool   `json:"removed"`
	ProfileSuperseded bool   `json:"profile_superseded"`
	ProfileCurrent    bool   `json:"profile_current"`
}

// The seven adapters select evidence from their original records. Transport
// acceptance and OS acknowledgements never manufacture physical verification.
func projectDeviceOperation(source operationSource, now time.Time) deviceOperation {
	o := source.deviceOperation
	o.ProtocolVersion = 1
	o.State = "queued"
	o.Terminal = false
	o.Evidence = "none"
	terminal := func(state, code, evidence string) {
		o.State = state
		o.Terminal = true
		o.ResultCode = code
		o.Evidence = evidence
	}
	if !source.Current {
		terminal("superseded", "enrollment_changed", "none")
		return o
	}
	if source.SourceStatus == "expired" && o.CompletedAt != nil && o.ExpiresAt != nil && o.CompletedAt.Before(*o.ExpiresAt) {
		terminal("cancelled", "authorization_ended", "none")
		return o
	}
	if o.Kind == "ios_profile_repair" && source.ProfileSuperseded {
		terminal("superseded", "newer_desired_revision", "none")
		return o
	}
	if o.Kind == "lock" {
		if o.DesiredRevision == nil || *o.DesiredRevision != source.CurrentRevision {
			terminal("superseded", "newer_desired_revision", "none")
			return o
		}
		if source.Removed {
			terminal("cancelled", "authoritative_unenrollment", "none")
			return o
		}
		if source.Platform == "android" {
			o.ExpiresAt = nil // Persistent Secure Lock has no generic command expiry.
			if source.AppliedRevision == source.CurrentRevision && source.AppliedActive == source.DesiredLocked {
				terminal("responded_without_verification", "desired_revision_applied", "device_report")
			} else {
				o.State = "waiting_for_device"
			}
			return o
		}
		if !source.DesiredLocked {
			// Clearing timed iOS intent cannot remotely unlock the OS screen.
			terminal("responded_without_verification", "desired_state_cleared", "server_state")
			return o
		}
	}
	if o.ExpiresAt != nil && !now.Before(*o.ExpiresAt) && o.CompletedAt == nil {
		terminal("expired", "expired", "none")
		return o
	}
	switch o.Kind {
	case "screen_time":
		switch source.SourceStatus {
		case "completed":
			terminal("verified", "snapshot_committed", "committed_snapshot")
		case "permission_denied":
			terminal("rejected", "permission_denied", "device_report")
		case "failed":
			terminal("failed", "collection_failed", "device_report")
		case "expired":
			terminal("expired", "expired", "none")
		default:
			o.State = "waiting_for_device"
		}
	case "vpn_recovery", "dns_retry":
		switch source.SourceStatus {
		case "requested":
			o.State = "waiting_for_device"
		case "received":
			o.State = "device_received"
			o.Evidence = "device_receipt"
		case "recovering", "checking":
			o.State = "verifying"
			o.Evidence = "device_receipt"
		case "succeeded", "already_running", "recovered":
			terminal("verified", source.SourceStatus, "device_report")
		case "still_degraded":
			terminal("responded_without_verification", "still_degraded", "device_report")
		case "consent_required", "background_start_restricted", "monitoring_not_expected", "check_failed":
			terminal("rejected", source.SourceStatus, "device_report")
		case "expired":
			terminal("expired", "expired", "none")
		case "failed":
			terminal("failed", "recovery_failed", "device_report")
		}
	default:
		switch source.SourceStatus {
		case "pending", "queued":
			o.State = "waiting_for_device"
		case "not_now":
			o.State = "waiting_for_device"
			o.ResultCode = "device_busy"
			o.Evidence = "device_receipt"
		case "failed":
			if source.SourceFailure == "inventory_superseded" {
				terminal("superseded", "newer_snapshot", "none")
			} else {
				terminal("failed", "device_command_failed", "none")
			}
		case "acknowledged":
			if o.Snapshot != nil {
				terminal("verified", "snapshot_committed", "committed_snapshot")
			} else if o.Kind == "ios_profile_repair" {
				if source.ProfileCurrent {
					terminal("verified", "profile_observed", "observed_profile")
				} else {
					o.State = "verifying"
					o.Evidence = "os_acknowledgement"
					o.CompletedAt = nil
				}
			} else {
				terminal("responded_without_verification", "command_acknowledged", "os_acknowledgement")
			}
		}
	}
	return o
}

// Explicit safe columns only; no plist, command identifier, private payload,
// enrollment identifier or inventory entries reach this projection. Family
// joins are set based, independent of the number of operations in the page.
const operationSourcesSQL = `SELECT jsonb_build_object(
 'operation_id',o.operation_id,'kind',o.kind,'device_id',o.device_id,'student_id',d.student_id,
 'version',o.version,'accepted_at',o.accepted_at,'updated_at',o.updated_at,
 'received_at',COALESCE(v.received_at,n.received_at,c.acknowledged_at),
 'completed_at',COALESCE(s.completed_at,v.completed_at,n.completed_at,c.completed_at),
 'expires_at',CASE WHEN o.kind='lock' AND d.platform='ios' THEN d.locked_until ELSE COALESCE(s.expires_at,v.expires_at,n.expires_at) END,
 'desired_revision',COALESCE(o.lock_revision,NULLIF(c.desired_revision,0)),
 'source_status',COALESCE(s.status,v.status,n.status,c.state,''),
 'source_failure',COALESCE(s.failure_code,c.error_message,''),
 'current',o.enrolled_at IS NOT DISTINCT FROM d.enrolled_at AND (d.platform<>'ios' OR o.enrollment_generation IS NOT DISTINCT FROM d.ios_enrollment_generation),
 'platform',d.platform,'current_revision',d.lock_revision,'desired_locked',COALESCE(o.desired_locked,false),
 'applied_revision',COALESCE((d.protection_health->'secure_lock'->>'applied_revision')::bigint,-1),
 'applied_active',COALESCE((d.protection_health->'secure_lock'->>'active')::bool,false),'removed',d.removed_at IS NOT NULL,
 'profile_current',COALESCE(receipt.resource='profile_evidence',false),
 'profile_superseded',COALESCE(c.relay_desired_hash<>'' AND c.relay_desired_hash<>relay.desired_hash,false),
 'snapshot',CASE WHEN receipt.command_uuid IS NOT NULL AND receipt.resource<>'profile_evidence' THEN jsonb_build_object('revision',receipt.revision,'captured_at',receipt.captured_at)
  WHEN s.status='completed' AND s.captured_at IS NOT NULL THEN jsonb_build_object('revision',o.operation_id,'captured_at',s.captured_at) ELSE NULL END
 ) FROM device_operations o JOIN devices d ON d.id=o.device_id JOIN users u ON u.id=d.student_id
 LEFT JOIN screen_time_requests s ON s.id=o.screen_time_id
 LEFT JOIN vpn_recovery_requests v ON v.id=o.vpn_recovery_id
 LEFT JOIN dns_retry_requests n ON n.id=o.dns_retry_id
 LEFT JOIN mdm_commands c ON c.command_uuid=o.mdm_command_id
 LEFT JOIN mdm_inventory_receipts receipt ON receipt.command_uuid=c.command_uuid AND receipt.generation=d.ios_enrollment_generation
 LEFT JOIN ios_relay_devices relay ON relay.device_id=d.id
 WHERE (u.created_by=$1 OR $2)`

var publicOperationID = regexp.MustCompile(`^op_[0-9a-f]{32}$`)

func readDeviceOperations(r *http.Request, suffix string, args ...any) ([]deviceOperation, error) {
	t := teacherFromCtx(r.Context())
	parameters := append([]any{t.ID, t.Role == "dev"}, args...)
	rows, err := dbForContext(r.Context()).Query(r.Context(), operationSourcesSQL+suffix, parameters...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]deviceOperation, 0)
	now := time.Now().UTC()
	for rows.Next() {
		var raw []byte
		var source operationSource
		if err = rows.Scan(&raw); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(raw, &source); err != nil {
			return nil, err
		}
		result = append(result, projectDeviceOperation(source, now))
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	return operationChildren(r, result)

}

func HandleTeacherGetOperation(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "operation_id")
	if !publicOperationID.MatchString(id) {
		http.NotFound(w, r)
		return
	}
	values, err := readDeviceOperations(r, " AND o.operation_id=$3", id)
	if err != nil {
		http.Error(w, "operation unavailable", http.StatusServiceUnavailable)
		return
	}
	if len(values) != 1 {
		http.NotFound(w, r)
		return
	}
	writeJSONMeta(w, 200, values[0], map[string]any{"server_time": time.Now().UTC()})
}

func HandleTeacherDeviceOperations(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	owned, err := deviceOwned(r.Context(), dbForContext(r.Context()), id, teacherFromCtx(r.Context()))
	if err != nil {
		http.Error(w, "operations unavailable", http.StatusServiceUnavailable)
		return
	}
	if !owned {
		http.NotFound(w, r)
		return
	}
	limit := 20
	if raw := r.URL.Query().Get("limit"); raw != "" {
		limit, err = strconv.Atoi(raw)
		if err != nil || limit < 1 || limit > 50 {
			http.Error(w, "invalid limit", 400)
			return
		}
	}
	cursor := r.URL.Query().Get("before")
	if cursor != "" && !publicOperationID.MatchString(cursor) {
		http.Error(w, "invalid cursor", 400)
		return
	}
	// Read active sources independently of recent history so a busy device cannot
	// hide older pending work. Natural family/purpose deduplication bounds these.
	active, err := readDeviceOperations(r, ` AND o.device_id=$3 AND o.enrolled_at IS NOT DISTINCT FROM d.enrolled_at AND (d.platform<>'ios' OR o.enrollment_generation IS NOT DISTINCT FROM d.ios_enrollment_generation) AND NOT COALESCE(c.relay_desired_hash<>'' AND c.relay_desired_hash<>relay.desired_hash,false) AND NOT EXISTS(SELECT 1 FROM device_operation_commands linked WHERE linked.command_uuid=o.mdm_command_id) AND (
 s.status='pending' AND s.expires_at>now() OR v.completed_at IS NULL AND v.id IS NOT NULL AND v.expires_at>now()
 OR n.completed_at IS NULL AND n.id IS NOT NULL AND n.expires_at>now() OR c.state IN ('queued','pending','not_now')
 OR o.kind='ios_profile_repair' AND c.state='acknowledged' AND receipt.command_uuid IS NULL
 OR o.kind='lock' AND o.lock_revision=d.lock_revision OR EXISTS(SELECT 1 FROM device_operation_commands child JOIN mdm_commands child_command ON child_command.command_uuid=child.command_uuid WHERE child.operation_id=o.operation_id AND child_command.state IN ('queued','pending','not_now'))) ORDER BY o.accepted_at DESC NULLS LAST,o.operation_id LIMIT 129`, id)
	if err != nil || len(active) > 128 {
		http.Error(w, "operations unavailable", http.StatusServiceUnavailable)
		return
	}
	history, err := readDeviceOperations(r, ` AND o.device_id=$3 AND NOT EXISTS(SELECT 1 FROM device_operation_commands linked WHERE linked.command_uuid=o.mdm_command_id) AND ($4='' OR (COALESCE(o.accepted_at,'-infinity'::timestamptz),o.operation_id)<(SELECT COALESCE(x.accepted_at,'-infinity'::timestamptz),x.operation_id FROM device_operations x WHERE x.operation_id=$4 AND x.device_id=$3)) ORDER BY o.accepted_at DESC NULLS LAST,o.operation_id DESC LIMIT $5`, id, cursor, limit+1)
	if err != nil {
		http.Error(w, "operations unavailable", http.StatusServiceUnavailable)
		return
	}
	next := ""
	if len(history) > limit {
		history = history[:limit]
		next = history[len(history)-1].OperationID
	}
	pending := make([]deviceOperation, 0, len(active))
	for _, o := range active {
		if !o.Terminal {
			pending = append(pending, o)
		}
	}
	writeJSONMeta(w, 200, map[string]any{"active": pending, "items": history, "next_cursor": next}, map[string]any{"server_time": time.Now().UTC()})
}

func HandleTeacherOperationLookup(w http.ResponseWriter, r *http.Request) {
	key, err := uuid.Parse(r.URL.Query().Get("client_request_id"))
	if err != nil {
		http.Error(w, "invalid client request id", 400)
		return
	}
	t := teacherFromCtx(r.Context())
	actor, role := auditActor(t)
	var operation *string
	var kind string
	var requested, pending, failed int
	err = dbForContext(r.Context()).QueryRow(r.Context(), `SELECT x.operation_id,x.kind,x.requested_count,x.pending_count,x.failed_count FROM device_operation_receipts x LEFT JOIN devices d ON d.id=x.device_id LEFT JOIN users u ON u.id=d.student_id WHERE x.actor_id=$1 AND x.actor_role=$2 AND x.effective_id=$3 AND x.effective_role=$4 AND x.client_request_id=$5 AND x.expires_at>now() AND (u.created_by=$3 OR $4='dev' OR x.kind='overview_collection' AND x.device_id IS NULL)`, actor, role, t.ID, t.Role, key).Scan(&operation, &kind, &requested, &pending, &failed)
	if isNoRows(err) {
		writeJSONMeta(w, 200, map[string]any{"confirmed": false}, map[string]any{"server_time": time.Now().UTC()})
		return
	}
	if err != nil {
		http.Error(w, "acceptance lookup unavailable", http.StatusServiceUnavailable)
		return
	}
	if operation == nil {
		code := "no_change"
		if kind == "overview_collection" {
			code = "accepted"
		}
		writeJSONMeta(w, 200, map[string]any{"confirmed": true, "operation": nil, "kind": kind, "result_code": code, "acceptance": map[string]int{"requested": requested, "pending": pending, "failed": failed}}, map[string]any{"server_time": time.Now().UTC()})
		return
	}
	values, err := readDeviceOperations(r, " AND o.operation_id=$3", *operation)
	if err != nil || len(values) != 1 {
		http.Error(w, "acceptance lookup unavailable", http.StatusServiceUnavailable)
		return
	}
	writeJSONMeta(w, 200, map[string]any{"confirmed": true, "operation": values[0]}, map[string]any{"server_time": time.Now().UTC()})
}

var errOperationIntentConflict = errors.New("idempotency key intent conflict")

var errOperationKeyInvalid = errors.New("invalid idempotency key")

// One set-based child read per page; never one query per operation.
func operationChildren(r *http.Request, operations []deviceOperation) ([]deviceOperation, error) {
	if len(operations) == 0 {
		return operations, nil
	}
	ids := make([]string, 0, len(operations))
	positions := map[string]int{}
	for i, o := range operations {
		ids = append(ids, o.OperationID)
		positions[o.OperationID] = i
	}
	rows, err := dbForContext(r.Context()).Query(r.Context(), `SELECT x.operation_id,c.request_type,c.state,c.completed_at,
  receipt.command_uuid IS NOT NULL
  FROM device_operation_commands x JOIN mdm_commands c ON c.command_uuid=x.command_uuid JOIN devices d ON d.id=c.device_id
  LEFT JOIN mdm_inventory_receipts receipt ON receipt.command_uuid=c.command_uuid AND receipt.generation=d.ios_enrollment_generation
  WHERE x.operation_id=ANY($1::text[])
  AND (c.purpose<>'ios:DeviceLock' OR c.command_uuid=(
   SELECT latest.command_uuid FROM mdm_commands latest JOIN device_operation_commands linked ON linked.command_uuid=latest.command_uuid
   WHERE linked.operation_id=x.operation_id AND latest.purpose='ios:DeviceLock'
   ORDER BY (latest.state='acknowledged') DESC,CASE WHEN latest.state='acknowledged' THEN latest.created_at END ASC,latest.created_at DESC,latest.command_uuid DESC LIMIT 1))
  ORDER BY x.operation_id,c.created_at`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, kind, state string
		var completed *time.Time
		var verified bool
		if err = rows.Scan(&id, &kind, &state, &completed, &verified); err != nil {
			return nil, err
		}
		index, ok := positions[id]
		if !ok {
			continue
		}
		o := &operations[index]
		if len(o.Children) >= 2 {
			return nil, errors.New("operation child bound exceeded")
		}
		child := operationChild{Kind: kind, State: "waiting_for_device", Evidence: "none"}
		switch state {
		case "acknowledged":
			child.State = "responded_without_verification"
			child.Evidence = "os_acknowledgement"
			if verified {
				child.State = "verified"
				child.Evidence = "committed_snapshot"
			}
		case "failed":
			child.State = "failed"
		case "not_now":
			child.Evidence = "device_receipt"
		}
		o.Children = append(o.Children, child)
		if o.State == "superseded" || o.State == "cancelled" || o.State == "expired" {
			continue
		}
		if child.State == "waiting_for_device" {
			o.State = "verifying"
			o.Terminal = false
			o.CompletedAt = nil
		} else if o.Kind == "lock" {
			o.State = child.State
			o.Terminal = true
			o.Evidence = child.Evidence
			o.CompletedAt = completed
		} else if o.Terminal {
			if completed != nil && (o.CompletedAt == nil || completed.After(*o.CompletedAt)) {
				o.CompletedAt = completed
			}
			if (child.State == "failed") != (o.State == "failed") {
				o.State = "partial"
				o.ResultCode = "partial_status_refresh"
			} else if child.State == "responded_without_verification" && o.State == "verified" {
				o.State = "responded_without_verification"
				o.Evidence = "os_acknowledgement"
				o.ResultCode = "partial_verification"
			}
		}
	}
	return operations, rows.Err()
}
