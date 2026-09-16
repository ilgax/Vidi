package pgsql

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"time"

	"github.com/micromdm/nanomdm/mdm"
)

const vidiAppRemediationMarker = "<!--vidi-app-remediation-v1-->"

var errVidiAppRemediation = errors.New("app remediation authorization unavailable")
var vidiAppRemediationHTTP = &http.Client{Timeout: 5 * time.Second}

// Unrelated MDM commands retain their existing delivery behavior. Core must
// positively authorize each marked command immediately before device delivery.
func vidiAppRemediationAuthorize(ctx context.Context, cmd *mdm.Command, enrollment string) (bool, error) {
	if !bytes.Contains(cmd.Raw, []byte(vidiAppRemediationMarker)) {
		return true, nil
	}
	endpoint := os.Getenv("VIDI_APP_REMEDIATION_AUTH_URL")
	if endpoint == "" {
		endpoint = "http://core:8002/api/mdm/app-remediation/delivery"
	}
	key := os.Getenv("NANOMDM_WEBHOOK_KEY")
	if key == "" {
		return false, errVidiAppRemediation
	}
	body, _ := json.Marshal(map[string]string{"command_uuid": cmd.CommandUUID, "enrollment_id": enrollment})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return false, errVidiAppRemediation
	}
	req.SetBasicAuth("nanomdm", key)
	req.Header.Set("Content-Type", "application/json")
	response, err := vidiAppRemediationHTTP.Do(req)
	if err != nil {
		return false, errVidiAppRemediation
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusGone {
		return false, nil
	}
	if response.StatusCode != http.StatusNoContent {
		return false, errVidiAppRemediation
	}
	return true, nil
}

func (s *PgSQLStorage) vidiAppRemediationDelivery(r *mdm.Request, cmd *mdm.Command) (*mdm.Command, error) {
	allowed, err := vidiAppRemediationAuthorize(r.Context(), cmd, r.ID)
	if err != nil {
		return nil, err
	}
	if !allowed {
		_, err = s.db.ExecContext(r.Context(), `UPDATE enrollment_queue SET active=false WHERE id=$1 AND command_uuid=$2`, r.ID, cmd.CommandUUID)
		return nil, err
	}
	return cmd, nil
}
