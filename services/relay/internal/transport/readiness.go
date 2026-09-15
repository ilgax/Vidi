// Package transport records the audited Relay transport capability boundary.
// It intentionally exposes no public forwarding handler until all four required
// transport combinations and sensitive profile delivery are implemented.
package transport

import "errors"

const Blocker = "http2_connect_udp_and_sensitive_mdm_storage_unavailable"

// CheckDelivery is a hard gate. An operator flag is not evidence that a missing
// protocol implementation or secure command storage has become available.
func CheckDelivery() error {
	return errors.New(Blocker)
}
