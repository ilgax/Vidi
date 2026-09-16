package dump

import (
	"bytes"
	"errors"
	"testing"

	"github.com/micromdm/nanomdm/mdm"
	"github.com/micromdm/nanomdm/service"
)

type relayDumpService struct {
	service.NopService
	fail bool
}

func (s relayDumpService) CommandAndReportResults(_ *mdm.Request, r *mdm.CommandResults) (*mdm.Command, error) {
	cmd := &mdm.Command{Raw: []byte("private-relay-key"), Sensitive: true}
	if s.fail {
		return cmd, errors.New("storage unavailable")
	}
	r.Raw = []byte("safe-ack-metadata")
	return cmd, nil
}
func TestVidiRelayDumpRedaction(t *testing.T) {
	for _, fail := range []bool{false, true} {
		var output bytes.Buffer
		dumper := New(&relayDumpService{fail: fail}, &output)
		_, _ = dumper.CommandAndReportResults(&mdm.Request{}, &mdm.CommandResults{Raw: []byte("private-relay-key")})
		if bytes.Contains(output.Bytes(), []byte("private-relay-key")) {
			t.Fatal("private material dumped")
		}
		if !fail && output.String() != "safe-ack-metadata" {
			t.Fatal("safe metadata lost")
		}
	}
}
