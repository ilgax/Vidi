package db

import (
	"strings"
	"testing"
)

func TestObservedPayloadVersionMigrationAllowsNullWithoutDefault(t *testing.T) {
	if len(schemaMigrations) < 7 {
		t.Fatalf("expected nullable observed_payload_version migration, got %d migrations", len(schemaMigrations))
	}

	migration := schemaMigrations[len(schemaMigrations)-1]
	for _, want := range []string{
		"ALTER COLUMN observed_payload_version DROP NOT NULL",
		"ALTER COLUMN observed_payload_version DROP DEFAULT",
	} {
		if !strings.Contains(migration, want) {
			t.Fatalf("final migration missing %q", want)
		}
	}
}
