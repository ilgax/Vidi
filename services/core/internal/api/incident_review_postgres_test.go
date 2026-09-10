//go:build integration

package api

import (
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestIncidentsPostgresSavedAttentionEligibility(t *testing.T) {
	for _, tc := range []struct {
		kind     string
		seconds  int
		impact   bool
		settings string
		want     bool
	}{
		{"device_offline", 300, true, `{"visible":true,"warning_attention":true,"grace_seconds":300,"attention_seconds":900,"repeat_threshold":4}`, false},
		{"device_offline", 900, true, `{"visible":true,"warning_attention":true,"grace_seconds":300,"attention_seconds":900}`, true},
		{"device_offline", 900, true, `{"visible":true,"warning_attention":true,"attention_seconds":1200}`, false},
		{"notification_access_revoked", 900, false, `{"visible":true,"warning_attention":true}`, false},
		{"overlay_permission_revoked", 900, false, `{"visible":true,"warning_attention":true}`, false},
		{"overlay_permission_revoked", 900, true, `{"visible":true,"warning_attention":true}`, true},
		{"device_offline", 900, true, `{"visible":true,"warning_attention":false}`, false},
		{"device_offline", 86400, true, `{"visible":false,"warning_attention":false}`, false},
		{"device_offline", 300, true, `{"visible":true}`, false},
	} {
		t.Run(tc.kind+tc.settings+time.Duration(tc.seconds).String(), func(t *testing.T) {
			f := newIncidentFixture(t)
			resp := f.request("PUT", "/api/teacher/incidents/preferences/"+tc.kind, tc.settings, "teacher", f.teacher)
			require.Equal(t, 200, resp.Code, resp.Body.String())
			now := time.Now().UTC()
			since := now.Add(-time.Duration(tc.seconds) * time.Second)
			var id uuid.UUID
			if incidentCatalog[tc.kind].EvidenceClass == EvidenceFresh {
				for at := since; !at.After(now); at = at.Add(time.Minute) {
					id = f.observe(t, IncidentObservation{Type: tc.kind, DeviceID: &f.device, StudentID: &f.student, At: at, Impacted: tc.impact})
				}
			} else {
				id = f.observe(t, IncidentObservation{Type: tc.kind, DeviceID: &f.device, StudentID: &f.student, At: now, Since: &since, Impacted: tc.impact})
			}
			var attention bool
			require.NoError(t, f.pool.QueryRow(f.ctx, "SELECT requires_attention FROM incidents WHERE id=$1", id).Scan(&attention))
			require.Equal(t, tc.want, attention)
		})
	}
}

func switchFixture(t *testing.T) incidentFixture {
	f := newIncidentFixture(t)
	old := incidentsActive.Swap(true)
	t.Cleanup(func() { incidentsActive.Store(old) })
	_, err := f.pool.Exec(f.ctx, `ALTER TABLE devices ADD android_user_state text, ADD android_user_last_switch_at timestamptz, ADD android_user_last_return_at timestamptz, ADD android_user_last_reported_at timestamptz, ADD android_user_switch_dropped_count bigint;
 CREATE UNIQUE INDEX legacy_switch_unique ON alerts(device_id,type) WHERE resolved_at IS NULL AND type='android_user_switch';`)
	require.NoError(t, err)
	return f
}
func completedSwitch(now time.Time) CheckinRequest {
	state := "foreground"
	dropped := int64(3)
	back := now.Add(-time.Minute)
	returned := now.Add(-time.Second)
	duration := int64(59000)
	return CheckinRequest{AndroidUserState: &state, UserSwitchDroppedCount: &dropped, UserSwitchEvents: []UserSwitchEvent{{ClientEventID: uuid.NewString(), BackgroundAt: back, ReturnedAt: &returned, DurationMS: &duration, Source: "broadcast"}}}
}
func TestIncidentsPostgresV2DroppedAccounting(t *testing.T) {
	f := switchFixture(t)
	now := time.Now().UTC()
	req := completedSwitch(now)
	result, err := persistUserSwitchData(f.ctx, f.device, f.student, req, now)
	require.NoError(t, err)
	require.EqualValues(t, 3, result.Ack.AcceptedDroppedCount)
	require.EqualValues(t, 3, result.Summary.DroppedCount)
	require.Equal(t, 0, f.count(t, "SELECT count(*) FROM alerts"))
	result, err = persistUserSwitchData(f.ctx, f.device, f.student, req, now.Add(time.Second))
	require.NoError(t, err)
	require.EqualValues(t, 3, result.Summary.DroppedCount)
}
func TestIncidentsPostgresCompletedSwitchActivity(t *testing.T) {
	f := switchFixture(t)
	now := time.Now().UTC()
	req := completedSwitch(now)
	_, err := persistUserSwitchData(f.ctx, f.device, f.student, req, now)
	require.NoError(t, err)
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents WHERE type='android_user_switch' AND state='resolved'"))
}

func TestIncidentsPostgresV2ConcurrentSwitchAccounting(t *testing.T) {
	f := switchFixture(t)
	now := time.Now().UTC()
	req := completedSwitch(now)
	var wg sync.WaitGroup
	failures := make(chan error, 8)
	for n := 0; n < 8; n++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, err := persistUserSwitchData(f.ctx, f.device, f.student, req, now)
			if err == nil && (result.Ack.AcceptedDroppedCount != 3 || result.Summary.DroppedCount != 3) {
				err = fmt.Errorf("incorrect acknowledgement: %+v", result)
			}
			failures <- err
		}()
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		require.NoError(t, err)
	}
	require.Equal(t, 3, f.count(t, "SELECT android_user_switch_dropped_count FROM devices WHERE id=$1", f.device))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM android_user_switch_events"))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents"))
	require.Equal(t, 0, f.count(t, "SELECT count(*) FROM alerts"))
	response := f.request("GET", "/api/teacher/devices/"+f.device.String()+"/user-switches", "", "teacher", f.teacher)
	require.Equal(t, 200, response.Code, response.Body.String())
	require.Contains(t, response.Body.String(), `"dropped_count":3`)
}
func TestIncidentsPostgresV2SwitchTransactionFailure(t *testing.T) {
	f := switchFixture(t)
	now := time.Now().UTC()
	req := completedSwitch(now)
	_, err := f.pool.Exec(f.ctx, `CREATE FUNCTION reject_switch() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'injected telemetry commit failure'; END $$;
 CREATE TRIGGER reject_switch BEFORE UPDATE ON devices FOR EACH ROW EXECUTE FUNCTION reject_switch();`)
	require.NoError(t, err)
	result, err := persistUserSwitchData(f.ctx, f.device, f.student, req, now)
	require.Error(t, err)
	require.Empty(t, result.Ack.CommittedEventIDs)
	require.Zero(t, result.Ack.AcceptedDroppedCount)
	require.Equal(t, 0, f.count(t, "SELECT count(*) FROM android_user_switch_events"))
	require.Equal(t, 0, f.count(t, "SELECT count(*) FROM incident_switch_projection"))
	_, err = f.pool.Exec(f.ctx, `DROP TRIGGER reject_switch ON devices`)
	require.NoError(t, err)
	result, err = persistUserSwitchData(f.ctx, f.device, f.student, req, now)
	require.NoError(t, err)
	require.EqualValues(t, 3, result.Summary.DroppedCount)
}
func TestIncidentsPostgresSwitchHistoryReplayAndOwnership(t *testing.T) {
	f := switchFixture(t)
	now := time.Now().UTC().Truncate(time.Microsecond)
	req := completedSwitch(now)
	older := completedSwitch(now.Add(-time.Hour))
	req.UserSwitchEvents = append(older.UserSwitchEvents, req.UserSwitchEvents...)
	result, err := persistUserSwitchData(f.ctx, f.device, f.student, req, now)
	require.NoError(t, err)
	require.Len(t, result.Ack.CommittedEventIDs, 2)
	_, err = persistUserSwitchData(f.ctx, f.device, f.student, req, now.Add(time.Second))
	require.NoError(t, err)
	require.Equal(t, 2, f.count(t, "SELECT count(*) FROM incidents WHERE state='resolved'"))
	require.Equal(t, 2, f.count(t, "SELECT sum(occurrence_count) FROM incidents"))
	require.Equal(t, 0, f.count(t, "SELECT count(*) FROM incident_deliveries"))
	require.Equal(t, 0, f.count(t, "SELECT count(*) FROM alerts"))
	response := f.request("GET", "/api/teacher/incidents?view=history", "", "teacher", f.teacher)
	var body struct {
		Data struct {
			Items []Incident `json:"items"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
	require.Len(t, body.Data.Items, 2)
	var detail Incident
	for _, i := range body.Data.Items {
		if i.FirstSeenAt.Equal(req.UserSwitchEvents[1].BackgroundAt) {
			detail = i
		}
	}
	require.NotNil(t, detail.Interval)
	require.Equal(t, *req.UserSwitchEvents[1].DurationMS, *detail.Interval.DurationMS)
	require.True(t, detail.Interval.ObservedAt.Equal(now))
	require.True(t, detail.ResolvedAt.Equal(*req.UserSwitchEvents[1].ReturnedAt))
	require.Equal(t, &f.student, detail.StudentID)
	require.Equal(t, &f.device, detail.DeviceID)
	response = f.request("GET", "/api/teacher/incidents?view=attention", "", "teacher", f.teacher)
	require.NotContains(t, response.Body.String(), detail.ID.String())
	response = f.request("GET", "/api/teacher/incidents/"+detail.ID.String(), "", "teacher", f.other)
	require.Equal(t, 404, response.Code)
	response = f.request("GET", "/api/teacher/incidents?view=history", "", "teacher", f.other)
	require.NotContains(t, response.Body.String(), detail.ID.String())
}
func TestIncidentsPostgresSwitchOpenClosureAndOlderHistory(t *testing.T) {
	f := switchFixture(t)
	now := time.Now().UTC().Truncate(time.Microsecond)
	req := completedSwitch(now)
	closed := req.UserSwitchEvents[0]
	req.UserSwitchEvents[0].ReturnedAt = nil
	req.UserSwitchEvents[0].DurationMS = nil
	state := "background"
	req.AndroidUserState = &state
	_, err := persistUserSwitchData(f.ctx, f.device, f.student, req, now)
	require.NoError(t, err)
	var active uuid.UUID
	require.NoError(t, f.pool.QueryRow(f.ctx, "SELECT id FROM incidents WHERE resolved_at IS NULL").Scan(&active))
	// A delayed foreground report about an older completed interval cannot close the current switch.
	older := completedSwitch(now.Add(-time.Hour))
	_, err = persistUserSwitchData(f.ctx, f.device, f.student, older, now.Add(time.Second))
	require.NoError(t, err)
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents WHERE id=$1 AND healthy_since IS NULL AND state='active'", active))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM devices WHERE id=$1 AND android_user_state='background'", f.device))
	state = "foreground"
	req.UserSwitchEvents[0] = closed
	_, err = persistUserSwitchData(f.ctx, f.device, f.student, req, now.Add(2*time.Second))
	require.NoError(t, err)
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents WHERE id=$1 AND healthy_since IS NOT NULL", active))
	require.Equal(t, 2, f.count(t, "SELECT count(*) FROM incident_switch_projection WHERE incident_id IS NOT NULL"))
	_, err = persistUserSwitchData(f.ctx, f.device, f.student, req, now.Add(3*time.Second))
	require.NoError(t, err)
	require.Equal(t, 2, f.count(t, "SELECT count(*) FROM incidents WHERE state='resolved'"))
	// Current-state-only reports remain independent of the interval projection.
	state = "background"
	_, err = persistUserSwitchData(f.ctx, f.device, f.student, CheckinRequest{AndroidUserState: &state}, now.Add(4*time.Second))
	require.NoError(t, err)
	require.Equal(t, 2, f.count(t, "SELECT occurrence_count FROM incidents WHERE id=$1", active))
}
func TestIncidentsPostgresSwitchProjectionRestart(t *testing.T) {
	f := switchFixture(t)
	now := time.Now().UTC()
	req := completedSwitch(now)
	_, err := f.pool.Exec(f.ctx, `CREATE FUNCTION reject_projection() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'injected history projection failure'; END $$;
 CREATE TRIGGER reject_projection BEFORE INSERT ON incidents FOR EACH ROW EXECUTE FUNCTION reject_projection();`)
	require.NoError(t, err)
	result, err := persistUserSwitchData(f.ctx, f.device, f.student, req, now)
	require.NoError(t, err)
	require.EqualValues(t, 3, result.Ack.AcceptedDroppedCount)
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incident_switch_projection WHERE pending"))
	require.Equal(t, 0, f.count(t, "SELECT count(*) FROM incidents"))
	_, err = f.pool.Exec(f.ctx, `DROP TRIGGER reject_projection ON incidents`)
	require.NoError(t, err)
	require.NoError(t, projectCompletedUserSwitches(f.ctx, nil))
	require.NoError(t, projectCompletedUserSwitches(f.ctx, nil))
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents WHERE state='resolved'"))
	require.Equal(t, 0, f.count(t, "SELECT count(*) FROM incident_switch_projection WHERE pending"))
}
func TestIncidentsPostgresSavedFlappingAndUnrelatedPreferences(t *testing.T) {
	for _, kind := range []string{"vpn_offline", "dns_degraded"} {
		t.Run(kind, func(t *testing.T) {
			f := newIncidentFixture(t)
			resp := f.request("PUT", "/api/teacher/incidents/preferences/"+kind, `{"visible":true,"warning_attention":true,"repeat_threshold":3}`, "teacher", f.teacher)
			require.Equal(t, 200, resp.Code)
			now := time.Now().UTC()
			o := IncidentObservation{Type: kind, DeviceID: &f.device, StudentID: &f.student, At: now, Impacted: true}
			id := f.observe(t, o)
			for n := 1; n <= 2; n++ {
				o.At = now.Add(time.Duration(n*20) * time.Second)
				o.Healthy = true
				f.observe(t, o)
				o.At = o.At.Add(time.Second)
				o.Healthy = false
				f.observe(t, o)
				require.Equal(t, n+1, f.count(t, "SELECT occurrence_count FROM incidents WHERE id=$1", id))
			}
			require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents WHERE id=$1 AND requires_attention", id))
		})
	}
	f := newIncidentFixture(t)
	resp := f.request("PUT", "/api/teacher/incidents/preferences/device_offline", `{"visible":false}`, "teacher", f.teacher)
	require.Equal(t, 200, resp.Code)
	resp = f.request("GET", "/api/teacher/incidents/preferences/device_offline", "", "teacher", f.teacher)
	require.NotContains(t, resp.Body.String(), "warning_attention")
	require.NotContains(t, resp.Body.String(), "attention_seconds")
}

func TestIncidentsPostgresSwitchDurationUpdateAndCutover(t *testing.T) {
	f := switchFixture(t)
	now := time.Now().UTC().Truncate(time.Microsecond)
	req := completedSwitch(now)
	duration := req.UserSwitchEvents[0].DurationMS
	req.UserSwitchEvents[0].DurationMS = nil
	_, err := persistUserSwitchData(f.ctx, f.device, f.student, req, now)
	require.NoError(t, err)
	req.UserSwitchEvents[0].DurationMS = duration
	_, err = persistUserSwitchData(f.ctx, f.device, f.student, req, now.Add(time.Second))
	require.NoError(t, err)
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents"))
	require.Equal(t, 1, f.count(t, "SELECT occurrence_count FROM incidents"))
	require.Equal(t, 59000, f.count(t, "SELECT (details->'interval'->>'duration_ms')::integer FROM incidents"))
	// A completed pre-cutover source replay alone never backfills legacy history.
	legacy := completedSwitch(now.Add(-time.Hour))
	event := legacy.UserSwitchEvents[0]
	_, err = f.pool.Exec(f.ctx, `INSERT INTO android_user_switch_events VALUES($1,$2,$3,$4,$5,$6,$7,$7)`, f.device, event.ClientEventID, event.BackgroundAt, event.ReturnedAt, event.DurationMS, event.Source, now.Add(-time.Hour))
	require.NoError(t, err)
	_, err = persistUserSwitchData(f.ctx, f.device, f.student, legacy, now.Add(2*time.Second))
	require.NoError(t, err)
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents"))
	old := completedSwitch(now.Add(-31 * 24 * time.Hour))
	_, err = persistUserSwitchData(f.ctx, f.device, f.student, old, now.Add(3*time.Second))
	require.NoError(t, err)
	require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents"))
	require.Equal(t, 0, f.count(t, "SELECT count(*) FROM incident_switch_projection WHERE pending"))
}
