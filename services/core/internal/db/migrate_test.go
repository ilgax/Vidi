package db

import (
	"strings"
	"testing"
)

func TestObservedPayloadVersionMigrationAllowsNullWithoutDefault(t *testing.T) {
	if len(schemaMigrations) < 7 {
		t.Fatalf("expected nullable observed_payload_version migration, got %d migrations", len(schemaMigrations))
	}

	migration := strings.Join(schemaMigrations, "\n")
	for _, want := range []string{
		"ALTER COLUMN observed_payload_version DROP NOT NULL",
		"ALTER COLUMN observed_payload_version DROP DEFAULT",
	} {
		if !strings.Contains(migration, want) {
			t.Fatalf("migration set missing %q", want)
		}
	}
	profileListMigration := false
	for _, step := range schemaMigrations {
		if strings.Contains(step, "last_profile_list_at") {
			profileListMigration = true
			break
		}
	}
	if !profileListMigration {
		t.Fatal("migration set missing ProfileList freshness column")
	}
}
