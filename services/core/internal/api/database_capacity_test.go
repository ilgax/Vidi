package api

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDatabaseCapacityWarning(t *testing.T) {
	for _, tc := range []struct {
		name     string
		capacity databaseCapacity
		healthy  bool
	}{
		{"normal", databaseCapacity{37, 97, 0}, true},
		{"below warning", databaseCapacity{77, 97, 0}, true},
		{"pressure", databaseCapacity{78, 97, 0}, false},
		{"boundary", databaseCapacity{80, 100, 0}, false},
		{"idle transaction", databaseCapacity{10, 97, 1}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			observation := tc.capacity.observation()
			require.Equal(t, tc.healthy, observation.Healthy)
			require.False(t, observation.Impacted)
			policy := incidentCatalog[observation.Type]
			require.Equal(t, "dev", policy.Audience)
			require.True(t, policy.Wired)
			require.False(t, policy.Push)
		})
	}
}
