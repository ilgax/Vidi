package api

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"core/internal/relayconfig"
)

// Presentation only: source telemetry and detailed reason codes remain intact.
type teacherProtectionCheck struct {
	Name  string `json:"name"`
	State string `json:"state"`
}
type teacherProtection struct {
	Classification   string                   `json:"classification"`
	State            string                   `json:"state"`
	Checks           []teacherProtectionCheck `json:"checks"`
	CanRetry         bool                     `json:"can_retry"`
	CanRelaunch      bool                     `json:"can_relaunch"`
	CanRetryDNS      bool                     `json:"can_retry_dns"`
	CanRepairProfile bool                     `json:"can_repair_profile"`
}

func projectTeacherProtection(d *deviceResponse, relay *relayStatus, backendUnavailable bool, repairAllowed bool) teacherProtection {
	p := teacherProtection{Classification: "healthy", State: "active", Checks: []teacherProtectionCheck{}, CanRetry: true}
	deviceIssue, unavailable, checking := false, backendUnavailable, false
	add := func(name, state string) {
		p.Checks = append(p.Checks, teacherProtectionCheck{Name: name, State: state})
		deviceIssue = deviceIssue || state == "needs_attention"
		unavailable = unavailable || state == "unavailable"
		checking = checking || state == "checking"
	}
	state := func(ok bool) string {
		if ok {
			return "active"
		}
		return "needs_attention"
	}
	switch d.Platform {
	case "android":
		h := d.ProtectionHealth
		if h == nil {
			add("management", "checking")
			add("restrictions", "checking")
			add("dns", "checking")
			add("network", "checking")
		} else {
			add("management", state(h.DeviceAdmin == "active" && d.EnrollmentStatus != "removed"))
			restrictions := h.Accessibility != "disabled" && h.Accessibility != "not_setup" && h.Notifications != "denied" && h.NotificationAccess != "denied" && h.FullScreenIntent != "denied" && h.UsageAccess != "denied" && h.OverlayPermission != "denied" && (h.AndroidProfileCount == nil || *h.AndroidProfileCount <= 1)
			add("restrictions", state(restrictions))
			dns := "active"
			if h.PrivateDNS == "hostname" || h.PrivateDNS == "opportunistic" {
				dns = "needs_attention"
			} else if h.DNSProtection == dnsProtectionDegraded {
				// Endpoint/probe failures do not establish a device fault. The
				// live client already applies its connectivity guard before
				// reporting degradation; absent device evidence, verification
				// is unavailable, never blamed on the student.
				dns = "unavailable"
			} else if h.DNSProtection == "" && d.DNSStatus != dnsStatusActive {
				dns = "checking"
			}
			add("dns", dns)
			network := h.VPN == "active"
			if h.VPNRecovery != nil {
				network = network && h.VPNRecovery.AlwaysOnState != "disabled" && !h.VPNRecovery.RepeatedInterruptions
			}
			add("network", state(network))
			p.CanRelaunch = !network && h.VPNRecovery != nil && h.VPNRecovery.CapabilityVersion >= 2 && h.VPNRecovery.MonitoringExpected
			p.CanRetryDNS = h.DNSProtection == dnsProtectionDegraded
		}
	case "ios":
		add("management", state(d.EnrollmentStatus != "removed" && (d.IOS == nil || !d.IOS.ManagementRemoved)))
		restrictions := "checking"
		if d.IOS != nil {
			for _, profile := range d.IOS.Profiles {
				if profile.Ownership == "bootstrap" {
					switch profile.State {
					case "healthy", "current":
						restrictions = "active"
					case "missing", "outdated", "drifted", "repair_failed":
						restrictions = "needs_attention"
					}
				}
			}
		}
		add("restrictions", restrictions)
		dns := "checking"
		if d.DNSStatus == dnsStatusActive {
			dns = "active"
		}
		if d.IOS != nil && oneOf(d.IOS.DNSState, "healthy", "active") {
			dns = "active"
		}
		add("dns", dns)
		if relay != nil && relay.Desired.Mode != relayconfig.Unsupported {
			network := "checking"
			switch relay.Desired.Mode {
			case relayconfig.DisabledMode, relayconfig.FleetDisabled:
				// Intentionally disabled configuration is not a device failure.
				p.Checks = append(p.Checks, teacherProtectionCheck{Name: "network", State: "unavailable"})
			default:
				switch relay.Health {
				case "healthy":
					network = "active"
				case "issuing_identity_unavailable", "storage_key_unavailable", "issuer_unavailable", "fail_open", "last_known_good", "dns_inconsistency":
					network = "unavailable"
				}
				if oneOf(relay.ProfileState, "missing", "outdated") && relay.Authentication == "dedicated_pkcs12" {
					network = "needs_attention"
					p.CanRepairProfile = repairAllowed
				}
				if relay.Authentication != "dedicated_pkcs12" {
					network = "unavailable"
					p.CanRepairProfile = false
				}
			}
			if relay.Desired.Mode != relayconfig.DisabledMode && relay.Desired.Mode != relayconfig.FleetDisabled {
				add("network", network)
			}
		} else if backendUnavailable {
			add("network", "unavailable")
		}
	}
	switch {
	case d.ManagementStatus == managementStatusOffline || (relay != nil && relay.Health == "likely_offline"):
		p.Classification, p.State = "offline", "unavailable"
		for i := range p.Checks {
			p.Checks[i].State = "unavailable"
		}
	case deviceIssue:
		p.Classification, p.State = "device", "needs_attention"
	case unavailable:
		p.Classification, p.State = "vidi", "unavailable"
	case checking:
		// Insufficient current evidence is explicitly uncertain, not healthy.
		p.Classification, p.State = "offline", "checking"
	}
	if p.Classification != "device" {
		p.CanRelaunch = false
		p.CanRepairProfile = false
	}
	if p.Classification == "offline" || d.EnrollmentStatus == "removed" {
		p.CanRetryDNS = false
		p.CanRelaunch = false
		p.CanRepairProfile = false
	}
	return p
}

func HandleTeacherProtection(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.Error(w, "invalid device reference", http.StatusBadRequest)
		return
	}
	ctx := r.Context()
	pool := dbForContext(ctx)
	owned, err := deviceOwned(ctx, pool, id, teacherFromCtx(ctx))
	if err != nil {
		http.Error(w, "protection unavailable", http.StatusServiceUnavailable)
		return
	}
	if !owned {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	d, err := scanDevice(pool.QueryRow(ctx, `SELECT `+deviceCols+` FROM devices d WHERE d.id=$1`, id))
	if err != nil {
		http.Error(w, "protection unavailable", http.StatusServiceUnavailable)
		return
	}
	var relay *relayStatus
	unavailable, repair := false, false
	if d.Platform == "ios" {
		attachIOSStatus(ctx, d)
		// Desired profiles are always present on a successful read, even when
		// inventory is unknown. An empty projection means verification failed.
		unavailable = d.IOS == nil || len(d.IOS.Profiles) == 0
		s, e := loadRelayStatus(ctx, pool, id)
		if e != nil {
			unavailable = true
			slog.Warn("teacher protection relay read failed", "device", id, "err", e)
		} else {
			relay = &s
		}
		repair, e = profileRepairAllowed(ctx, pool, id)
		if e != nil {
			unavailable = true
			slog.Warn("teacher protection repair capability read failed", "device", id, "err", e)
		}
	}
	// Stored Android health is not proof of live health after its reporting
	// window. This changes presentation only, never enforcement or incidents.
	if d.Platform == "android" && d.ProtectionHealthReportedAt != nil && time.Since(*d.ProtectionHealthReportedAt) > 15*time.Minute {
		d.ManagementStatus = managementStatusOffline
	}
	writeJSON(w, http.StatusOK, projectTeacherProtection(d, relay, unavailable, repair))
}

// Count current known apps without shipping the catalog or a usage history to
// Overview. Android's existing source is observed apps, not complete inventory.
func HandleTeacherAppsSummary(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.Error(w, "invalid device reference", http.StatusBadRequest)
		return
	}
	ctx, pool := r.Context(), dbForContext(r.Context())
	owned, err := deviceOwned(ctx, pool, id, teacherFromCtx(ctx))
	if err != nil {
		http.Error(w, "app summary unavailable", http.StatusServiceUnavailable)
		return
	}
	if !owned {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	var platform string
	if err = pool.QueryRow(ctx, `SELECT platform FROM devices WHERE id=$1`, id).Scan(&platform); err != nil {
		http.Error(w, "device not found", http.StatusNotFound)
		return
	}
	var count int
	var at *time.Time
	query := `SELECT count(DISTINCT e.package_name),max(q.completed_at) FROM screen_time_requests q LEFT JOIN screen_time_entries e ON e.request_id=q.id AND ` + stealthVisible("q.device_id", "e.package_name") + ` WHERE q.device_id=$1 AND q.status='completed' AND q.captured_at > now()-interval '30 days'`
	if platform == "ios" {
		query = `SELECT (SELECT count(*) FROM mdm_installed_apps WHERE device_id=$1),(SELECT captured_at FROM mdm_installed_app_inventory WHERE device_id=$1)`
	}
	if err = pool.QueryRow(ctx, query, id).Scan(&count, &at); err != nil {
		http.Error(w, "app summary unavailable", http.StatusServiceUnavailable)
		return
	}
	var knownCount *int
	if at != nil {
		knownCount = &count
	}
	writeJSON(w, http.StatusOK, map[string]any{"count": knownCount, "refreshed_at": at})
}
