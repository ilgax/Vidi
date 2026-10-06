package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

var panelReferencePattern = regexp.MustCompile(`dvc_[0-9a-f]{32}`)
var publicSnapshotRevisionPattern = regexp.MustCompile(`^(inv|op)_[0-9a-f]{32}$`)

// Inventory and operation snapshots use opaque correlation revisions to avoid
// downloading the full app list on every status read. Retain only these public
// tokens; other revision fields remain internal.
func publicSnapshotRevision(value any) string {
	revision, _ := value.(string)
	if publicSnapshotRevisionPattern.MatchString(revision) {
		return revision
	}
	return ""
}

func scrubDeviceInternals(value any) any {
	switch v := value.(type) {
	case map[string]any:
		var snapshotRevision, inventoryRevision string
		var hasInventoryRevision bool
		if kind, _ := v["kind"].(string); (kind == "ios_inventory" || kind == "ios_status" || kind == "screen_time") && v["protocol_version"] != nil && v["operation_id"] != nil {
			if snapshot, ok := v["snapshot"].(map[string]any); ok {
				snapshotRevision = publicSnapshotRevision(snapshot["revision"])
			}
		}
		if _, hasData := v["data"].([]any); hasData {
			if meta, ok := v["meta"].(map[string]any); ok {
				if _, hasCapture := meta["captured_at"]; hasCapture {
					if raw, ok := meta["revision"].(string); ok && (raw == "" || publicSnapshotRevision(raw) != "") {
						inventoryRevision, hasInventoryRevision = raw, true
					}
				}
			}
		}
		for _, key := range []string{"udid", "pre_device_id", "push_token", "message_id", "command_uuid", "enrollment_id"} {
			delete(v, key)
		}
		// Technical reasons remain in persisted records, logs and real-dev
		// responses. Teacher and impersonated-teacher payloads are projected.
		for _, key := range []string{"dns_protection_degraded_reason", "dns_protection_degraded_duration_ms", "last_error_category", "last_error_message", "authentication", "revision", "policy_state", "last_authenticated_at", "command_id", "certificate_uuid", "desired_hash", "observed_hash", "repair_command_uuid", "observed_payload_uuid", "observed_payload_identifier", "desired_revision", "observed_payload_version", "last_profile_list_at", "last_dns_at", "dns_protection_probe", "ingestion_state", "integrity"} {
			delete(v, key)
		}
		if recovery, ok := v["vpn_recovery"].(map[string]any); ok {
			for _, key := range []string{"history", "interruptions", "last_result", "build_id", "app_version", "version_code", "retry_at_ms", "observed_at_ms", "last_established_at_ms"} {
				delete(recovery, key)
			}
		}
		// Teachers see only whether the app is behind; build numbers and the
		// minimum-version distinction stay on the dev dashboard.
		if update, ok := v["app_update"].(map[string]any); ok {
			if update["status"] == "required" {
				update["status"] = "outdated"
			}
			for _, key := range []string{"version", "version_code", "latest_release", "latest_version_code", "restricted_version_code"} {
				delete(update, key)
			}
		}
		if _, ok := v["mdm_state"]; ok {
			delete(v, "profiles")
			delete(v, "dns_last_activity")
		}
		// Screen-time refreshes compare this identity across HTTP and WebSocket.
		// Keep a stable public reference while withholding the correlation UUID.
		if raw, ok := v["request_id"].(string); ok && raw != "" {
			digest := sha256.Sum256([]byte("vidi-panel-request:" + raw))
			v["request_id"] = fmt.Sprintf("req_%x", digest[:16])
		}
		for key, item := range v {
			v[key] = scrubDeviceInternals(item)
		}
		if snapshotRevision != "" {
			v["snapshot"].(map[string]any)["revision"] = snapshotRevision
		}
		if hasInventoryRevision {
			v["meta"].(map[string]any)["revision"] = inventoryRevision
		}
	case []any:
		for n, item := range v {
			v[n] = scrubDeviceInternals(item)
		}
	}
	return value
}

func panelDeviceResponse(ctx context.Context, body []byte) ([]byte, error) {
	var value any
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		return body, nil
	}
	value = scrubDeviceInternals(value)
	ids := []uuid.UUID{}
	seen := map[uuid.UUID]bool{}
	var collect func(any)
	collect = func(item any) {
		switch v := item.(type) {
		case map[string]any:
			for key, child := range v {
				_, deviceShape := v["platform"]
				deviceShape = deviceShape || v["status"] == "removed"
				if raw, ok := child.(string); ok && (key == "device_id" || key == "id" && deviceShape) {
					if id, err := uuid.Parse(raw); err == nil && !seen[id] {
						ids = append(ids, id)
						seen[id] = true
					}
				}
				collect(child)
			}
		case []any:
			for _, child := range v {
				collect(child)
			}
		}
	}
	collect(value)
	if len(ids) == 0 {
		return json.Marshal(value)
	}
	rows, err := dbForContext(ctx).Query(ctx, `SELECT id,panel_ref FROM devices WHERE id=ANY($1::uuid[])`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	references := map[string]string{}
	for rows.Next() {
		var id, ref uuid.UUID
		if err = rows.Scan(&id, &ref); err != nil {
			return nil, err
		}
		references[id.String()] = "dvc_" + strings.ReplaceAll(ref.String(), "-", "")
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	var replace func(any)
	replace = func(item any) {
		switch v := item.(type) {
		case map[string]any:
			for key, child := range v {
				_, deviceShape := v["platform"]
				deviceShape = deviceShape || v["status"] == "removed"
				if raw, ok := child.(string); ok && (key == "device_id" || key == "id" && deviceShape) {
					if id, err := uuid.Parse(raw); err == nil {
						if ref, found := references[id.String()]; found {
							v[key] = ref
						} else if _, enrolled := v["enrolled_at"]; key == "device_id" || enrolled {
							v[key] = nil
						}
					}
				}
				replace(child)
			}
		case []any:
			for _, child := range v {
				replace(child)
			}
		}
	}
	replace(value)
	return json.Marshal(value)
}

func resolvePanelDeviceRequest(r *http.Request) error {
	raw := r.URL.Path + "?" + r.URL.RawQuery
	var body []byte
	if strings.Contains(r.Header.Get("Content-Type"), "application/json") && r.Body != nil {
		var err error
		body, err = io.ReadAll(io.LimitReader(r.Body, 2*1024*1024+1))
		if err != nil {
			return err
		}
		if len(body) > 2*1024*1024 {
			return fmt.Errorf("request too large")
		}
	}
	ids, err := resolvePanelReferences(r.Context(), panelReferencePattern.FindAllString(raw+string(body), -1))
	if err != nil {
		return err
	}
	for ref, id := range ids {
		raw = strings.ReplaceAll(raw, ref, id.String())
		body = bytes.ReplaceAll(body, []byte(ref), []byte(id.String()))
		if route := chi.RouteContext(r.Context()); route != nil {
			for n, value := range route.URLParams.Values {
				if value == ref {
					route.URLParams.Values[n] = id.String()
				}
			}
		}
	}
	parts := strings.SplitN(raw, "?", 2)
	r.URL.Path = parts[0]
	r.URL.RawPath = ""
	r.URL.RawQuery = parts[1]
	if body != nil {
		r.Body = io.NopCloser(bytes.NewReader(body))
		r.ContentLength = int64(len(body))
	}
	return nil
}

// resolvePanelReferences maps each distinct panel reference to its device ID
// in one query. A request body can repeat references many times, so a query
// per match would let one request issue an unbounded number of lookups.
func resolvePanelReferences(ctx context.Context, refs []string) (map[string]uuid.UUID, error) {
	resolved := map[string]uuid.UUID{}
	if len(refs) == 0 {
		return resolved, nil
	}
	panels := make([]uuid.UUID, 0, len(refs))
	for _, ref := range refs {
		if _, seen := resolved[ref]; seen {
			continue
		}
		panel, err := uuid.Parse(ref[4:])
		if err != nil {
			return nil, err
		}
		resolved[ref] = uuid.Nil
		panels = append(panels, panel)
	}
	rows, err := dbForContext(ctx).Query(ctx, `SELECT id,panel_ref FROM devices WHERE panel_ref=ANY($1::uuid[])`, panels)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, panel uuid.UUID
		if err = rows.Scan(&id, &panel); err != nil {
			return nil, err
		}
		resolved["dvc_"+strings.ReplaceAll(panel.String(), "-", "")] = id
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	for _, id := range resolved {
		if id == uuid.Nil {
			return nil, pgx.ErrNoRows
		}
	}
	return resolved, nil
}

type panelResponseWriter struct {
	header http.Header
	body   bytes.Buffer
	status int
}

func (w *panelResponseWriter) Header() http.Header { return w.header }
func (w *panelResponseWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
}
func (w *panelResponseWriter) Write(body []byte) (int, error) {
	if w.status == 0 {
		w.status = 200
	}
	return w.body.Write(body)
}

func servePanelDevicePrivacy(next http.Handler, w http.ResponseWriter, r *http.Request) {
	if err := resolvePanelDeviceRequest(r); err != nil {
		http.Error(w, "invalid device reference", 400)
		return
	}
	captured := &panelResponseWriter{header: make(http.Header)}
	next.ServeHTTP(captured, r)
	body := captured.body.Bytes()
	if strings.Contains(captured.header.Get("Content-Type"), "application/json") {
		var err error
		body, err = panelDeviceResponse(r.Context(), body)
		if err != nil {
			http.Error(w, "device projection unavailable", http.StatusServiceUnavailable)
			return
		}
	}
	for key, values := range captured.header {
		if key != "Content-Length" && !strings.EqualFold(key, "X-Request-ID") {
			w.Header()[key] = values
		}
	}
	if captured.status == 0 {
		captured.status = 200
	}
	w.WriteHeader(captured.status)
	_, _ = w.Write(body)
}
