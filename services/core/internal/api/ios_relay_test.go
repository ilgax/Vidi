package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"core/internal/relayconfig"
)

func TestRelayHealthConservativeIndependentEvidence(t *testing.T) {
	now := time.Now()
	fresh := now.Add(-time.Hour)
	sleep := now.Add(-4 * time.Hour)
	stale := now.Add(-19 * time.Hour)
	for _, tc := range []struct {
		relay, dns, mdm *time.Time
		policy, want    string
	}{{&fresh, &fresh, &fresh, "healthy", "healthy"}, {&sleep, &sleep, nil, "healthy", "healthy"}, {&stale, &fresh, &fresh, "healthy", "relay_absent_with_dns_evidence"}, {&fresh, &stale, nil, "healthy", "dns_inconsistency"}, {nil, nil, &fresh, "healthy", "network_investigation"}, {&stale, &stale, &stale, "healthy", "likely_offline"}, {&fresh, &fresh, nil, "fail_open", "fail_open"}, {&fresh, &fresh, nil, "last_known_good", "last_known_good"}} {
		if got := relayHealth(relayconfig.Strict, "dedicated_pkcs12", tc.relay, tc.dns, tc.mdm, tc.policy, now); got != tc.want {
			t.Fatalf("%s != %s", got, tc.want)
		}
	}
	// Infrastructure state is reported as-is for an enabled desired state; it
	// never rewrites the policy desired state into disabled.
	if got := relayHealth(relayconfig.Strict, "storage_key_unavailable", &stale, &fresh, &fresh, "healthy", now); got != "storage_key_unavailable" {
		t.Fatal(got)
	}
	if got := relayHealth(relayconfig.Strict, "issuing_identity_unavailable", &stale, &fresh, &fresh, "healthy", now); got != "issuing_identity_unavailable" {
		t.Fatal(got)
	}
	if got := relayHealth(relayconfig.FleetDisabled, "storage_key_unavailable", &stale, &fresh, &fresh, "healthy", now); got != string(relayconfig.FleetDisabled) {
		t.Fatal(got)
	}
}
func TestRelayTeachersCannotWeakenOrConfigure(t *testing.T) {
	ctx := context.WithValue(context.Background(), ctxTeacherKey{}, teacherCtx{ID: uuid.New(), Role: "teacher"})
	for _, handler := range []http.HandlerFunc{HandleSetRelay, HandleRelayConfig} {
		r := httptest.NewRequest(http.MethodPut, "/", strings.NewReader(`{"override":"disabled"}`)).WithContext(ctx)
		w := httptest.NewRecorder()
		handler(w, r)
		if w.Code != 403 {
			t.Fatal(w.Code)
		}
	}
}
func TestRelayIncidentGateAndAbsenceWindows(t *testing.T) {
	now := time.Now()
	old := now.Add(-19 * time.Hour)
	fresh := now.Add(-time.Minute)
	s := relayStatus{Desired: relayconfig.Desired{DeviceID: uuid.New(), Mode: relayconfig.Strict}, LastAuthenticated: &old, DNS: &fresh, PolicyState: "healthy"}
	if len(relayObservations(s, false, now)) != 0 {
		t.Fatal("pending auth alerted")
	}
	o := relayObservations(s, true, now)
	if len(o) != 1 || o[0].Healthy || o[0].Since != &old {
		t.Fatal(o)
	}
	catalog := incidentCatalog["relay_missing"]
	if catalog.WarningAfter != 21600 || catalog.AttentionAfter != 64800 || catalog.EvidenceClass != EvidenceAbsence {
		t.Fatal(catalog)
	}
	s.DNS = &old
	if len(relayObservations(s, true, now)) != 0 {
		t.Fatal("sleeping tablet alerted")
	}
	s.LastAuthenticated = &fresh
	s.DNS = &fresh
	s.PolicyState = "fail_open"
	o = relayObservations(s, true, now)
	if len(o) != 2 || !o[0].Healthy || !o[1].Impacted {
		t.Fatal(o)
	}
}

func TestRelayDiagnosticsRequireRealDeveloper(t *testing.T) {
	dev := uuid.New()
	for _, identity := range []teacherCtx{
		{ID: uuid.New(), Role: "teacher"},
		{ID: uuid.New(), Role: "teacher", ActorID: dev, ActorRole: "dev"},
		{ID: uuid.New(), Role: "dev", ActorID: dev, ActorRole: "dev"},
		{},
	} {
		for _, handler := range []http.HandlerFunc{HandleGetRelay, HandleRelayActivity} {
			r := httptest.NewRequest(http.MethodGet, "/", nil)
			r = r.WithContext(context.WithValue(r.Context(), ctxTeacherKey{}, identity))
			w := httptest.NewRecorder()
			handler(w, r)
			if w.Code != http.StatusForbidden {
				t.Fatalf("diagnostics must reject before database access: %d %s", w.Code, w.Body.String())
			}
		}
	}
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.Header.Set("X-Impersonate", uuid.NewString())
	r = r.WithContext(context.WithValue(r.Context(), ctxTeacherKey{}, teacherCtx{ID: dev, Role: "dev", ActorID: dev, ActorRole: "dev"}))
	w := httptest.NewRecorder()
	HandleGetRelay(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatal(w.Code)
	}
}

func TestRelayFailureReasonNeverLogsDatabaseMessages(t *testing.T) {
	if got := relayFailureReason(errors.New("relay storage contract unavailable")); got != "relay storage contract unavailable" {
		t.Fatalf("fixed reason changed: %q", got)
	}
	err := fmt.Errorf("reconcile: %w", &pgconn.PgError{Code: "42501", Message: `permission denied for view "secret value"`, TableName: "vidi_relay_queue"})
	if got := relayFailureReason(err); got != "sqlstate 42501 on vidi_relay_queue" {
		t.Fatalf("database reason: %q", got)
	}
	if got := relayFailureReason(&pgconn.PgError{Code: "23505", Message: "Key (x)=(value) already exists"}); got != "sqlstate 23505" {
		t.Fatalf("database reason without table: %q", got)
	}
}
