package mdm

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"time"

	"github.com/micromdm/nanomdm/mdm"
)

var vidiSecureLockHTTP = &http.Client{Timeout: 10 * time.Second}

// This guard runs after the entire service/webhook chain, immediately around
// the actual HTTP response write. Keeping Core's streaming response open holds
// its intent/ownership row locks, serializing handoff with teacher transitions.
// A delayed APNs wakeup or queue lookup must obtain fresh authorization.
func vidiWriteSecureLockResponse(w http.ResponseWriter, r *http.Request, enrollment string, raw []byte) bool {
	cmd, err := mdm.DecodeCommand(raw)
	if err != nil || cmd.Command.RequestType != "DeviceLock" {
		return false
	}
	endpoint := os.Getenv("VIDI_SECURE_LOCK_AUTH_URL")
	if endpoint == "" {
		endpoint = "http://core:8002/api/mdm/secure-lock/delivery"
	}
	key := os.Getenv("NANOMDM_WEBHOOK_KEY")
	if key == "" {
		http.Error(w, "lock authorization unavailable", http.StatusServiceUnavailable)
		return true
	}
	body, _ := json.Marshal(map[string]string{"command_uuid": cmd.CommandUUID, "enrollment_id": enrollment})
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		http.Error(w, "lock authorization unavailable", http.StatusServiceUnavailable)
		return true
	}
	req.SetBasicAuth("nanomdm", key)
	req.Header.Set("Content-Type", "application/json")
	// The permit is relative to Core's database clock. Anchor it to this host's
	// monotonic clock before asking, so wall-clock skew cannot extend it.
	requested := time.Now()
	response, err := vidiSecureLockHTTP.Do(req)
	if err != nil {
		http.Error(w, "lock authorization unavailable", http.StatusServiceUnavailable)
		return true
	}
	defer response.Body.Close() // Release Core's transaction only after Flush.
	if response.StatusCode == http.StatusGone {
		// Stale work yields an empty native MDM response, never the command.
		w.WriteHeader(http.StatusOK)
		return true
	}
	var permit struct {
		ValidForMS *int64 `json:"valid_for_ms"`
	}
	if response.StatusCode != http.StatusOK || json.NewDecoder(response.Body).Decode(&permit) != nil || permit.ValidForMS == nil {
		http.Error(w, "lock authorization unavailable", http.StatusServiceUnavailable)
		return true
	}
	deadline := time.Now().Add(time.Second)
	if limit := requested.Add(time.Duration(*permit.ValidForMS)*time.Millisecond - time.Second); limit.Before(deadline) {
		deadline = limit
	}
	controller := http.NewResponseController(w)
	if !time.Now().Before(deadline) || controller.SetWriteDeadline(deadline) != nil {
		http.Error(w, "lock authorization expired", http.StatusServiceUnavailable)
		return true
	}
	defer controller.SetWriteDeadline(time.Time{})
	// All bytes must leave the server before the permit expires. Commands
	// already handed to the transport cannot be recalled from the network/iPad.
	if _, err = w.Write(raw); err == nil {
		_ = controller.Flush()
	}
	return true
}
