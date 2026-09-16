package backend

import (
	"context"
	"os"
	"relay/internal/activity"
	"relay/internal/policycache"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

func sampleBatch(now time.Time) activity.Batch {
	return activity.Batch{ID: uuid.NewString(), Created: now, Buckets: []activity.Bucket{{Destination: activity.Destination{Device: uuid.NewString(), Hostname: "example.com", IP: "203.0.113.1", Transport: "tcp", Decision: "allow", Reason: "allow", PolicyState: "healthy"}, Start: now.Truncate(time.Minute), First: now, Last: now, EvidenceAt: now, Connections: 1, Uploaded: 123, Downloaded: 456}}}
}
func TestValidationRejectsPayloadsAndOldReplay(t *testing.T) {
	now := time.Now().UTC()
	b := sampleBatch(now)
	if err := Validate(b, now); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"https://example.com/private?q=secret", "example.com/path", "user@example.com", "example.com\nsecret"} {
		b.Buckets[0].Hostname = bad
		if Validate(b, now) == nil {
			t.Fatal("URL accepted")
		}
	}
	b = sampleBatch(now)
	b.Created = now.Add(-25 * time.Hour)
	if Validate(b, now) == nil {
		t.Fatal("old replay accepted")
	}
}
func TestPostgresReplayRemovalAndRetention(t *testing.T) {
	dsn := os.Getenv("VIDI_TEST_POSTGRES_URL")
	if dsn == "" {
		t.Skip("VIDI_TEST_POSTGRES_URL not set")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	schema := "relay_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if _, err = admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = admin.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE") }()
	cfg, _ := pgxpool.ParseConfig(dsn)
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	_, err = pool.Exec(ctx, `CREATE TABLE devices(id uuid PRIMARY KEY,student_id uuid,platform text,removed_at timestamptz);CREATE TABLE system_settings(key text PRIMARY KEY,value jsonb);CREATE TABLE device_blackbox_events(device_id uuid,student_id uuid,service text CONSTRAINT device_blackbox_events_service_check CHECK(service IN ('core')),category text,event_type text,metadata jsonb)`)
	if err != nil {
		t.Fatal(err)
	}
	ddl, err := os.ReadFile("../../../admin/alembic/versions/f8b9c0d1e2f3_ios_relay.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, string(ddl)); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	b := sampleBatch(now)
	if _, err = pool.Exec(ctx, `INSERT INTO devices VALUES($1,NULL,'ios',NULL)`, b.Buckets[0].Device); err != nil {
		t.Fatal(err)
	}
	var g sync.WaitGroup
	for i := 0; i < 8; i++ {
		g.Go(func() {
			if err := Ingest(ctx, pool, b, now); err != nil {
				t.Error(err)
			}
		})
	}
	g.Wait()
	var up int64
	if err = pool.QueryRow(ctx, `SELECT sum(uploaded) FROM relay_activity`).Scan(&up); err != nil || up != 123 {
		t.Fatalf("replay: %d %v", up, err)
	}
	b.Buckets[0].Uploaded++
	if Ingest(ctx, pool, b, now) == nil {
		t.Fatal("same batch ID different payload accepted")
	}
	b.ID = uuid.NewString()
	if err = Ingest(ctx, pool, b, now); err != nil {
		t.Fatal(err)
	}
	// Exercise the exact shared DNS ownership/precedence queries on real rows.
	_, err = pool.Exec(ctx, `CREATE TABLE users(id uuid PRIMARY KEY,role text,created_by uuid);
 CREATE TABLE block_rules(id uuid DEFAULT gen_random_uuid(),student_id uuid,created_by uuid,domain text,action text,active bool,created_at timestamptz);
 CREATE TABLE category_policies(id uuid DEFAULT gen_random_uuid(),student_id uuid,created_by uuid,category text,enabled bool,updated_at timestamptz);`)
	if err != nil {
		t.Fatal(err)
	}
	teacher, other, developer, student := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	_, err = pool.Exec(ctx, `INSERT INTO users VALUES($1,'teacher',NULL),($2,'teacher',NULL),($3,'dev',NULL),($4,'student',$1)`, teacher, other, developer, student)
	if err != nil {
		t.Fatal(err)
	}
	_, err = pool.Exec(ctx, `UPDATE devices SET student_id=$1`, student)
	if err != nil {
		t.Fatal(err)
	}
	_, err = pool.Exec(ctx, `INSERT INTO block_rules(student_id,created_by,domain,action,active,created_at) VALUES
 (NULL,$1,'example.com','block',true,now()),($4,$1,'example.com','block',true,now()),
 ($4,$3,'example.com','allow',true,now()-interval '1 day'),(NULL,$2,'other.example','block',true,now()),
 ($4,$3,'example.com','block',false,now())`, teacher, other, developer, student)
	if err != nil {
		t.Fatal(err)
	}
	_, err = pool.Exec(ctx, `INSERT INTO category_policies(student_id,created_by,category,enabled,updated_at) VALUES($3,$1,'ads',false,now()),($3,$2,'ads',true,now()-interval '1 day')`, teacher, developer, student)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := policycache.Load(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	device := snapshot[b.Buckets[0].Device]
	if device.Rules["example.com"].Action != "allow" || device.Rules["example.com"].Priority != 2 || !device.Categories["ads"] {
		t.Fatal("canonical developer priority diverged")
	}
	if _, ok := device.Rules["other.example"]; ok {
		t.Fatal("teacher ownership boundary crossed")
	}

	if _, err = pool.Exec(ctx, `UPDATE devices SET removed_at=now()`); err != nil {
		t.Fatal(err)
	}
	b.ID = uuid.NewString()
	if err = Ingest(ctx, pool, b, now); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(ctx, `SELECT sum(uploaded) FROM relay_activity`).Scan(&up); err != nil || up != 247 {
		t.Fatal("removed device recorded")
	}
	if _, err = pool.Exec(ctx, `UPDATE relay_activity SET bucket_start=now()-interval '31 days';UPDATE relay_activity_receipts SET created_at=now()-interval '8 days'`); err != nil {
		t.Fatal(err)
	}
	if err = Retain(ctx, pool); err != nil {
		t.Fatal(err)
	}
	var count int
	if err = pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM relay_activity)+(SELECT count(*) FROM relay_activity_receipts)`).Scan(&count); err != nil || count != 0 {
		t.Fatal("retention failed")
	}
}
