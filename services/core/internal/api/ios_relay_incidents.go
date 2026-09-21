package api

import (
	"context"
	"time"

	"core/internal/relayconfig"
)

// No absence incident is generated during the authentication gate or for sleeping
// devices without fresh independent evidence. Recovery uses source timestamps.
func relayObservations(s relayStatus, ready bool, now time.Time) []IncidentObservation {
	if !ready || s.Desired.Mode != relayconfig.Strict && s.Desired.Mode != relayconfig.Weaker {
		return nil
	}
	id := s.Desired.DeviceID
	out := []IncidentObservation{}
	fresh := func(at *time.Time) bool { return at != nil && !at.After(now) && now.Sub(*at) < 6*time.Hour }
	since := s.LastAuthenticated
	if since == nil {
		since = s.MonitoredSince
	}
	if since != nil && (fresh(s.DNS) || fresh(s.LastAuthenticated)) {
		out = append(out, IncidentObservation{Type: "relay_missing", Key: id.String(), DeviceID: &id, StudentID: s.StudentID, At: now, Since: since, EvidenceAt: s.DNS, Healthy: fresh(s.LastAuthenticated), Impacted: !fresh(s.LastAuthenticated)})
		if out[len(out)-1].Healthy {
			out[len(out)-1].EvidenceAt = s.LastAuthenticated
		}
	}
	if fresh(s.LastAuthenticated) {
		out = append(out, IncidentObservation{Type: "relay_policy_degraded", Key: id.String(), DeviceID: &id, StudentID: s.StudentID, At: now, EvidenceAt: s.LastAuthenticated, Healthy: s.PolicyState == "healthy", Impacted: s.PolicyState == "fail_open", Details: map[string]any{"status": s.PolicyState}})
	}
	if !s.Observation.ReportedAt.IsZero() && now.Sub(s.Observation.ReportedAt) <= 15*time.Minute && !s.Observation.ReportedAt.After(now) {
		out = append(out, IncidentObservation{Type: "relay_profile_outdated", Key: id.String(), DeviceID: &id, StudentID: s.StudentID, At: now, EvidenceAt: &s.Observation.ReportedAt, Healthy: s.ProfileState == "current", Unavailable: s.ProfileState == "pending", Details: map[string]any{"status": s.ProfileState}})
	}
	return out
}
func observeRelayStatus(ctx context.Context, s relayStatus) {
	for _, o := range relayObservations(s, relayInfrastructureReady(), time.Now()) {
		_, _ = ObserveIncident(ctx, o)
	}
}
