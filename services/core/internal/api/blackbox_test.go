package api

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestBlackboxDecisionPreservesEffectiveThresholdsAndSafeEvidence(t *testing.T) {
	id := uuid.New()
	at := time.Now().UTC()
	severity := "warning"
	o := IncidentObservation{Type: "dns_missing", DeviceID: &id, At: at, Details: map[string]any{"last_dns_at": nil, "password": "secret", "nested": map[string]any{"api_key": "secret", "message_id": "m1"}}}
	c := incidentCatalog[o.Type]
	c.AttentionAfter = 64800
	snapshot := incidentDecisionSnapshot(o, c, Incident{ID: uuid.New(), TeacherSeverity: &severity}, 18*time.Hour, 1, IncidentPreference{})
	payload, err := json.Marshal(snapshot)
	require.NoError(t, err)
	require.NotContains(t, string(payload), "secret")
	require.Contains(t, string(payload), "m1")
	require.Contains(t, string(payload), `"last_dns_at":null`)
	c.AttentionAfter = 30
	o.Details["last_dns_at"] = at
	var saved map[string]any
	require.NoError(t, json.Unmarshal(payload, &saved))
	require.Equal(t, float64(64800), saved["rule_configuration"].(map[string]any)["attention_after"])
	require.Nil(t, saved["observed_values"].(map[string]any)["last_dns_at"])
}

func TestTeacherDeviceInternalsAreRemovedRecursively(t *testing.T) {
	value := map[string]any{"udid": "private", "push_token": "secret", "device_id": "public-ref", "child": []any{map[string]any{"command_uuid": "private", "ok": true}}}
	payload, err := json.Marshal(scrubDeviceInternals(value))
	require.NoError(t, err)
	require.NotContains(t, string(payload), "private")
	require.NotContains(t, string(payload), "secret")
	require.Contains(t, string(payload), "public-ref")
}
