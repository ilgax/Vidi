//go:build integration

package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/require"

	"core/internal/db"
)

func TestRemovalEntryPointsUseIncidentLifecyclePostgres(t *testing.T) {
	for _, checkout := range []bool{false, true} {
		name := "teacher"
		if checkout {
			name = "mdm_checkout"
		}
		t.Run(name, func(t *testing.T) {
			f, _ := newComplianceFixture(t)
			_, err := f.pool.Exec(f.ctx, `ALTER TABLE devices ADD status text DEFAULT 'active'`)
			require.NoError(t, err)
			previous := db.Pool
			db.Pool = f.pool
			t.Cleanup(func() { db.Pool = previous })
			active := incidentsActive.Load()
			t.Cleanup(func() { incidentsActive.Store(active) })
			require.NoError(t, ActivateIncidents(f.ctx))
			f.observe(t, IncidentObservation{Type: "vpn_offline", DeviceID: &f.device, StudentID: &f.student, Impacted: true})
			SetDevMode(f.device, true)
			remove := func() {
				if checkout {
					require.NoError(t, handleCheckOut(f.ctx, f.device.String()))
					return
				}
				router := chi.NewRouter()
				router.Delete("/devices/{id}", HandleTeacherDeleteDevice)
				ctx := context.WithValue(f.ctx, ctxTeacherKey{}, teacherCtx{ID: f.teacher, Role: "teacher"})
				rec := httptest.NewRecorder()
				router.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/devices/"+f.device.String(), nil).WithContext(ctx))
				require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			}
			remove()
			remove() // Duplicate requests preserve one terminal incident.
			require.False(t, IsDevMode(f.device))
			require.Equal(t, 1, f.count(t, "SELECT count(*) FROM devices WHERE id=$1 AND removed_at IS NOT NULL AND status='removed'", f.device))
			require.Equal(t, 0, f.count(t, "SELECT count(*) FROM incidents WHERE device_id=$1 AND type='vpn_offline' AND resolved_at IS NULL", f.device))
			kind := "device_removed"
			if checkout {
				kind = "mdm_removed"
			}
			require.Equal(t, 1, f.count(t, "SELECT count(*) FROM incidents WHERE device_id=$1 AND type=$2 AND confirmed=$3", f.device, kind, checkout))
			require.Equal(t, 0, f.count(t, "SELECT count(*) FROM alerts"))
			if !checkout {
				require.Eventually(t, func() bool { return f.count(t, "SELECT count(*) FROM audit_events WHERE action='device_remove'") == 2 }, 2*time.Second, 20*time.Millisecond)
			}
		})
	}
}
