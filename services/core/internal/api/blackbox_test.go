package api

import (
	"context"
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

func TestTeacherInventoryCorrelationRevisionsSurviveProjection(t *testing.T) {
	const inventoryRevision = "inv_11111111111111111111111111111111"
	const operationRevision = "op_22222222222222222222222222222222"
	operation := map[string]any{
		"protocol_version": 1, "operation_id": operationRevision, "kind": "ios_inventory",
		"snapshot": map[string]any{
			"revision": inventoryRevision, "captured_at": "2026-09-24T12:00:00Z",
			"command_uuid": "private-command",
		},
		"policy_state": "private-policy",
	}
	apps := map[string]any{
		"data": []any{},
		"meta": map[string]any{
			"revision": inventoryRevision, "captured_at": "2026-09-24T12:00:00Z",
			"certificate_uuid": "private-certificate",
		},
	}
	for _, value := range []map[string]any{operation, apps} {
		payload, err := json.Marshal(scrubDeviceInternals(value))
		require.NoError(t, err)
		require.Contains(t, string(payload), inventoryRevision)
		require.NotContains(t, string(payload), "private-")
	}
	beforeFirstReceipt := map[string]any{"data": []any{}, "meta": map[string]any{"captured_at": nil, "revision": ""}}
	scrubDeviceInternals(beforeFirstReceipt)
	require.Equal(t, "", beforeFirstReceipt["meta"].(map[string]any)["revision"])
	// Other revisions, including technical state and unrecognized tokens, stay private.
	other := map[string]any{
		"revision": "private-revision",
		"snapshot": map[string]any{"revision": "private-revision"},
		"meta":     map[string]any{"revision": "private-revision", "captured_at": "2026-09-24T12:00:00Z"},
	}
	payload, err := json.Marshal(scrubDeviceInternals(other))
	require.NoError(t, err)
	require.NotContains(t, string(payload), "private-revision")
}

func TestTeacherInventoryHTTPProjectionKeepsOnlyPublicCorrelationRevision(t *testing.T) {
	const revision = "inv_11111111111111111111111111111111"
	for _, input := range []string{
		`{"data":{"active":[],"items":[{"protocol_version":1,"operation_id":"op_22222222222222222222222222222222","kind":"ios_inventory","evidence":"committed_snapshot","snapshot":{"captured_at":"2026-09-24T12:00:00Z","revision":"` + revision + `","command_uuid":"private"}}],"next_cursor":""}}`,
		`{"data":[],"meta":{"captured_at":"2026-09-24T12:00:00Z","revision":"` + revision + `","certificate_uuid":"private"}}`,
	} {
		projected, err := panelDeviceResponse(context.Background(), []byte(input))
		require.NoError(t, err)
		require.Contains(t, string(projected), `"revision":"`+revision+`"`)
		require.NotContains(t, string(projected), "private")
	}
}
