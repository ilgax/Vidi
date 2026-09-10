package pgsql

import (
	"database/sql"
	"fmt"
	"os"
	"strconv"
	"time"
)

// Vidi's pinned upstream has no pool configuration. Keep this small overlay
// beside its checked patch so upstream upgrades cannot silently remove the cap.
func configureVidiPool(db *sql.DB) error {
	maximum := 8
	if raw, set := os.LookupEnv("NANOMDM_DB_MAX_CONNS"); set {
		parsed, err := strconv.ParseInt(raw, 10, 32)
		if err != nil || parsed < 1 {
			return fmt.Errorf("NANOMDM_DB_MAX_CONNS must be a positive 32-bit integer")
		}
		maximum = int(parsed)
	}
	db.SetMaxOpenConns(maximum)
	db.SetMaxIdleConns(2)
	db.SetConnMaxIdleTime(time.Minute)
	db.SetConnMaxLifetime(30 * time.Minute)
	return nil
}
