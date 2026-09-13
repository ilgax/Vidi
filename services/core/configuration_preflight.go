package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"core/internal/integrity"
)

// Validate through the same credential loader as normal startup, without
// starting databases, telemetry, incident workers or an HTTP listener.
func configurationPreflight() error {
	if zone := strings.TrimSpace(os.Getenv("SCHOOL_TIMEZONE")); zone != "" {
		if _, err := time.LoadLocation(zone); err != nil {
			return fmt.Errorf("invalid school timezone")
		}
	}
	if raw := strings.TrimSpace(os.Getenv("PLAY_INTEGRITY_REQUIRED")); raw != "" {
		required, err := strconv.ParseBool(raw)
		if err != nil {
			return fmt.Errorf("invalid Play Integrity requirement")
		}
		if required {
			if _, err := integrity.LoadDecoderConfig(); err != nil {
				return fmt.Errorf("required Play Integrity configuration unavailable")
			}
		}
	}
	return nil
}
