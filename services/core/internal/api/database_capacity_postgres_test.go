//go:build integration

package api

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestDatabaseCapacityPostgres(t *testing.T) {
	f := newIncidentFixture(t)
	capacity, err := readDatabaseCapacity(f.ctx)
	require.NoError(t, err)
	require.Positive(t, capacity.used)
	require.Positive(t, capacity.usable)

	now := time.Now().UTC()
	pressure := (databaseCapacity{80, 100, 0}).observation()
	pressure.At = now
	id := f.observe(t, pressure)
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM incidents WHERE id=$1 AND audience='dev' AND requires_attention AND NOT impacted`, id))
	pressure.At = now.Add(time.Minute)
	require.Equal(t, id, f.observe(t, pressure))
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM incidents WHERE type='database_degraded'`))

	healthy := (databaseCapacity{37, 97, 0}).observation()
	healthy.At = now.Add(2 * time.Minute)
	f.observe(t, healthy)
	require.Equal(t, 0, f.count(t, `SELECT count(*) FROM incidents WHERE id=$1 AND resolved_at IS NOT NULL`, id))
	unknown := healthy
	unknown.At = now.Add(6 * time.Minute)
	unknown.Healthy, unknown.Unavailable = false, true
	f.observe(t, unknown)
	healthy.At = now.Add(7 * time.Minute)
	f.observe(t, healthy)
	require.Equal(t, 0, f.count(t, `SELECT count(*) FROM incidents WHERE id=$1 AND resolved_at IS NOT NULL`, id))
	healthy.At = now.Add(12 * time.Minute)
	f.observe(t, healthy)
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM incidents WHERE id=$1 AND resolved_at IS NOT NULL`, id))
}
