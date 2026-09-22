//go:build integration

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"core/internal/db"
	"core/internal/security"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

const mediaActivityPostgresSchema = `
CREATE TABLE users (id uuid PRIMARY KEY);
CREATE TABLE devices (
    id uuid PRIMARY KEY,
    student_id uuid,
    platform text,
    removed_at timestamptz,
    media_enrollment_generation uuid NOT NULL DEFAULT gen_random_uuid()
);
CREATE TABLE media_activities (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    client_activity_id uuid NOT NULL,
    device_id uuid NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    package_name text NOT NULL,
    app_name text NOT NULL,
    title text,
    creator text,
    subtitle text,
    media_duration_ms bigint,
    artwork_sha256 text,
    app_icon_sha256 text,
    first_started_at timestamptz NOT NULL,
    last_ended_at timestamptz NOT NULL,
    observed_playing_ms bigint NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (device_id, client_activity_id)
);
CREATE TABLE media_activity_assets (
    device_id uuid NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    sha256 text NOT NULL,
    mime_type text NOT NULL,
    width integer NOT NULL,
    height integer NOT NULL,
    byte_size integer NOT NULL,
    body bytea NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY(device_id, sha256)
);
CREATE TABLE media_activity_intervals (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    client_interval_id uuid NOT NULL,
    media_activity_id uuid NOT NULL REFERENCES media_activities(id) ON DELETE CASCADE,
    device_id uuid NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    started_at timestamptz NOT NULL,
    ended_at timestamptz NOT NULL,
    played_ms bigint NOT NULL,
    end_reason text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (media_activity_id, client_interval_id)
);
`

func sameInstant(left, right time.Time) bool {
	return left.Sub(right).Abs() < time.Millisecond
}

func TestMediaActivityPostgresLifecycle(t *testing.T) {
	dsn := os.Getenv("VIDI_TEST_POSTGRES_URL")
	if dsn == "" {
		t.Skip("VIDI_TEST_POSTGRES_URL is not set")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	schema := "media_activity_test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = admin.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE") }()
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	config.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := pool.Exec(ctx, mediaActivityPostgresSchema); err != nil {
		t.Fatal(err)
	}
	previousPool := db.Pool
	db.Pool = pool
	defer func() { db.Pool = previousPool }()

	teacher, student, device := uuid.New(), uuid.New(), uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO users (id) VALUES ($1)`, teacher); err != nil {
		t.Fatal(err)
	}
	generation := uuid.New()
	if _, err := pool.Exec(ctx,
		`INSERT INTO devices (id, student_id, platform, removed_at, media_enrollment_generation)
		 VALUES ($1,$2,'android',NULL,$3)`, device, student, generation,
	); err != nil {
		t.Fatal(err)
	}

	t.Setenv("SECRET_KEY", "media-activity-integration-secret")
	token := security.GenerateDeviceToken(device.String(), "media-activity-integration-secret")
	now := time.Now().UTC()

	started := now.Add(-10 * time.Minute)
	input := mediaActivityInput{
		ClientActivityID:  uuid.NewString(),
		PackageName:       "com.spotify.music",
		AppName:           "Spotify",
		Title:             ptr("Usseewa"),
		ObservedPlayingMS: 123_456_789, // Must be ignored in favor of intervals.
		Intervals: []mediaActivityIntervalInput{
			{
				ClientIntervalID: uuid.NewString(),
				StartedAt:        started,
				EndedAt:          started.Add(6 * time.Second),
				PlayedMS:         6_000,
				EndReason:        "paused",
			},
			{
				ClientIntervalID: uuid.NewString(),
				StartedAt:        started.Add(3 * time.Minute),
				EndedAt:          started.Add(3*time.Minute + 6*time.Second),
				PlayedMS:         6_000,
				EndReason:        "paused",
			},
		},
	}
	submit := func(activities ...mediaActivityInput) (*httptest.ResponseRecorder, mediaActivityIngestResult) {
		body, err := json.Marshal(mediaActivityCheckinRequest{Activities: activities})
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("POST", "/api/mdm/checkin/media-activity", bytes.NewReader(body))
		r.Header.Set("X-Device-ID", token)
		r.Header.Set("X-Vidi-Enrollment-Generation", generation.String())
		w := httptest.NewRecorder()
		HandleMediaActivityCheckin(w, r)
		var result mediaActivityIngestResult
		if w.Code == 200 {
			var envelope struct {
				Data mediaActivityIngestResult `json:"data"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &envelope); err != nil {
				t.Fatalf("decode ingest result: %v (body=%s)", err, w.Body.String())
			}
			result = envelope.Data
		}
		return w, result
	}

	// 1. Valid authenticated batch upload.
	w, result := submit(input)
	if w.Code != 200 {
		t.Fatalf("batch status = %d body=%s", w.Code, w.Body.String())
	}
	if len(result.CommittedActivityIDs) != 1 || len(result.CommittedIntervalIDs) != 2 {
		t.Fatalf("ingest result = %+v body=%s", result, w.Body.String())
	}
	var observed, intervalCount int64
	var first, last time.Time
	if err := pool.QueryRow(ctx, `SELECT observed_playing_ms, first_started_at, last_ended_at,
        (SELECT count(*) FROM media_activity_intervals i WHERE i.media_activity_id = a.id)
        FROM media_activities a WHERE client_activity_id = $1`, input.ClientActivityID,
	).Scan(&observed, &first, &last, &intervalCount); err != nil {
		t.Fatal(err)
	}
	if observed != 12_000 || intervalCount != 2 {
		t.Fatalf("aggregate = %d over %d intervals, want 12000/2", observed, intervalCount)
	}
	if !sameInstant(first, started) || !sameInstant(last, started.Add(3*time.Minute+6*time.Second)) {
		t.Fatalf("bounds = %s..%s", first, last)
	}

	// 2. Repeated batch is idempotent.
	if _, repeated := submit(input); len(repeated.CommittedActivityIDs) != 1 {
		t.Fatalf("repeated batch = %+v", repeated)
	}
	var activityCount int64
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM media_activities WHERE device_id = $1`, device).Scan(&activityCount); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM media_activity_intervals WHERE device_id = $1`, device).Scan(&intervalCount); err != nil {
		t.Fatal(err)
	}
	if activityCount != 1 || intervalCount != 2 {
		t.Fatalf("duplicate batch created %d activities/%d intervals", activityCount, intervalCount)
	}

	// 3. Later intervals append and missing metadata enriches.
	enriched := input
	enriched.AppName = "Spotify"
	enriched.Creator = ptr("Ado")
	enriched.Subtitle = ptr("Album edition")
	enriched.MediaDurationMS = ptr(int64(200_000))
	enriched.Intervals = []mediaActivityIntervalInput{
		{
			ClientIntervalID: uuid.NewString(),
			StartedAt:        started.Add(5 * time.Minute),
			EndedAt:          started.Add(5*time.Minute + 7*time.Second),
			PlayedMS:         7_000,
			EndReason:        "stopped",
		},
	}
	if _, appendResult := submit(enriched); len(appendResult.CommittedActivityIDs) != 1 {
		t.Fatalf("append result = %+v", appendResult)
	}
	var creator, subtitle string
	var duration *int64
	if err := pool.QueryRow(ctx, `SELECT observed_playing_ms,
        (SELECT count(*) FROM media_activity_intervals i WHERE i.media_activity_id = a.id),
        coalesce(creator,''), coalesce(subtitle,''), media_duration_ms
        FROM media_activities a WHERE client_activity_id = $1`, input.ClientActivityID,
	).Scan(&observed, &intervalCount, &creator, &subtitle, &duration); err != nil {
		t.Fatal(err)
	}
	if observed != 19_000 || intervalCount != 3 {
		t.Fatalf("after append = %dms over %d intervals", observed, intervalCount)
	}
	if creator != "Ado" || subtitle != "Album edition" || duration == nil || *duration != 200_000 {
		t.Fatalf("metadata enrichment failed: creator=%q subtitle=%q duration=%v", creator, subtitle, duration)
	}

	// 4. Title identity conflict is rejected without touching persisted rows.
	conflict := input
	conflict.Title = ptr("Odo")
	w, conflictResult := submit(conflict)
	if w.Code != 200 || len(conflictResult.RejectedActivityIDs) != 1 {
		t.Fatalf("title conflict was not rejected: %d %+v", w.Code, conflictResult)
	}
	var title string
	if err := pool.QueryRow(ctx, `SELECT coalesce(title,'') FROM media_activities WHERE client_activity_id = $1`, input.ClientActivityID).Scan(&title); err != nil {
		t.Fatal(err)
	}
	if title != "Usseewa" {
		t.Fatalf("persisted title changed to %q", title)
	}

	// 5. Interval-level retention recomputes parents and deletes empties.
	// Seed already-stored rows directly: live ingest now rejects expired
	// intervals instead of briefly persisting data outside retention.
	oldActivityClientID := uuid.NewString()
	oldActivityRowID := uuid.New()
	oldStart := now.Add(-41 * 24 * time.Hour)
	if _, err := pool.Exec(ctx,
		`INSERT INTO media_activities
		 (id, client_activity_id, device_id, package_name, app_name, title,
		  first_started_at, last_ended_at, observed_playing_ms)
		 VALUES ($1, $2, $3, 'com.spotify.music', 'Spotify', 'Old Song', $4, $5, 60000)`,
		oldActivityRowID, oldActivityClientID, device, oldStart, oldStart.Add(time.Minute),
	); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx,
		`INSERT INTO media_activity_intervals
		 (client_interval_id, media_activity_id, device_id, started_at, ended_at, played_ms, end_reason)
		 VALUES ($1, $2, $3, $4, $5, 60000, 'stopped')`,
		uuid.New(), oldActivityRowID, device, oldStart, oldStart.Add(time.Minute),
	); err != nil {
		t.Fatal(err)
	}
	oldIntervalStart := now.Add(-40 * 24 * time.Hour)
	if _, err := pool.Exec(ctx,
		`INSERT INTO media_activity_intervals
		 (client_interval_id, media_activity_id, device_id, started_at, ended_at, played_ms, end_reason)
		 SELECT $1, a.id, $2, $3, $4, 60000, 'stopped'
		 FROM media_activities a WHERE a.client_activity_id = $5`,
		uuid.New(), device, oldIntervalStart, oldIntervalStart.Add(time.Minute), input.ClientActivityID,
	); err != nil {
		t.Fatal(err)
	}

	if err := CleanupMediaActivities(ctx, now); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT observed_playing_ms,
        (SELECT count(*) FROM media_activity_intervals i WHERE i.media_activity_id = a.id),
        first_started_at, last_ended_at
        FROM media_activities a WHERE client_activity_id = $1`, input.ClientActivityID,
	).Scan(&observed, &intervalCount, &first, &last); err != nil {
		t.Fatal(err)
	}
	if observed != 19_000 || intervalCount != 3 {
		t.Fatalf("partial retention recompute = %dms over %d intervals", observed, intervalCount)
	}
	if !sameInstant(first, started) || !sameInstant(last, started.Add(5*time.Minute+7*time.Second)) {
		t.Fatalf("recomputed bounds = %s..%s", first, last)
	}
	var remaining int64
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM media_activities WHERE client_activity_id = $1`, oldActivityClientID).Scan(&remaining); err != nil {
		t.Fatal(err)
	}
	if remaining != 0 {
		t.Fatal("activity with only expired intervals was not deleted")
	}

	// 6. New intervals can still be appended after retention.
	afterRetention := input
	afterRetention.Intervals = []mediaActivityIntervalInput{
		{
			ClientIntervalID: uuid.NewString(),
			StartedAt:        now.Add(-30 * time.Second),
			EndedAt:          now.Add(-20 * time.Second),
			PlayedMS:         10_000,
			EndReason:        "paused",
		},
	}
	if _, appendAfter := submit(afterRetention); len(appendAfter.CommittedActivityIDs) != 1 {
		t.Fatalf("post-retention append = %+v", appendAfter)
	}
	if err := pool.QueryRow(ctx, `SELECT observed_playing_ms FROM media_activities WHERE client_activity_id = $1`, input.ClientActivityID).Scan(&observed); err != nil {
		t.Fatal(err)
	}
	if observed != 29_000 {
		t.Fatalf("post-retention aggregate = %d, want 29000", observed)
	}
}

func TestMediaActivityPostgresRemovedDeviceNotFound(t *testing.T) {
	dsn := os.Getenv("VIDI_TEST_POSTGRES_URL")
	if dsn == "" {
		t.Skip("VIDI_TEST_POSTGRES_URL is not set")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	schema := "media_activity_removed_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = admin.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE") }()
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	config.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := pool.Exec(ctx, mediaActivityPostgresSchema); err != nil {
		t.Fatal(err)
	}
	previousPool := db.Pool
	db.Pool = pool
	defer func() { db.Pool = previousPool }()

	device := uuid.New()
	generation := uuid.New()
	if _, err := pool.Exec(ctx,
		`INSERT INTO devices (id, student_id, platform, removed_at, media_enrollment_generation)
		 VALUES ($1,$2,'android',now(),$3)`, device, uuid.New(), generation,
	); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SECRET_KEY", "media-activity-integration-secret")
	token := security.GenerateDeviceToken(device.String(), "media-activity-integration-secret")
	r := httptest.NewRequest("POST", "/api/mdm/checkin/media-activity", strings.NewReader(`{"activities":[]}`))
	r.Header.Set("X-Device-ID", token)
	r.Header.Set("X-Vidi-Enrollment-Generation", generation.String())
	w := httptest.NewRecorder()
	HandleMediaActivityCheckin(w, r)
	if w.Code != 404 {
		t.Fatalf("removed device status = %d, want 404", w.Code)
	}
}

func TestMediaActivityPostgresNormalizesWallClockJump(t *testing.T) {
	dsn := os.Getenv("VIDI_TEST_POSTGRES_URL")
	if dsn == "" {
		t.Skip("VIDI_TEST_POSTGRES_URL is not set")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	schema := "media_activity_clock_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = admin.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE") }()
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	config.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := pool.Exec(ctx, mediaActivityPostgresSchema); err != nil {
		t.Fatal(err)
	}
	previousPool := db.Pool
	db.Pool = pool
	defer func() { db.Pool = previousPool }()

	student, device := uuid.New(), uuid.New()
	generation := uuid.New()
	if _, err := pool.Exec(ctx,
		`INSERT INTO devices (id, student_id, platform, removed_at, media_enrollment_generation)
		 VALUES ($1,$2,'android',NULL,$3)`, device, student, generation,
	); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SECRET_KEY", "media-activity-integration-secret")
	token := security.GenerateDeviceToken(device.String(), "media-activity-integration-secret")
	now := time.Now().UTC()
	started := now.Add(-30 * time.Minute)
	input := mediaActivityInput{
		ClientActivityID:  uuid.NewString(),
		PackageName:       "com.spotify.music",
		AppName:           "Spotify",
		Title:             ptr("Usseewa"),
		ObservedPlayingMS: 999_999, // Must never be trusted over intervals.
		Intervals: []mediaActivityIntervalInput{
			{
				ClientIntervalID: uuid.NewString(),
				// The client wall clock jumped forward during playback; the
				// monotonic played duration is authoritative.
				StartedAt: started,
				EndedAt:   started.Add(20 * time.Minute),
				PlayedMS:  60_000,
				EndReason: "paused",
			},
		},
	}
	body, err := json.Marshal(mediaActivityCheckinRequest{Activities: []mediaActivityInput{input}})
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("POST", "/api/mdm/checkin/media-activity", bytes.NewReader(body))
	r.Header.Set("X-Device-ID", token)
	r.Header.Set("X-Vidi-Enrollment-Generation", generation.String())
	w := httptest.NewRecorder()
	HandleMediaActivityCheckin(w, r)
	if w.Code != 200 {
		t.Fatalf("batch status = %d body=%s", w.Code, w.Body.String())
	}

	var playedMS, spanMS, observedMS int64
	if err := pool.QueryRow(ctx, `SELECT i.played_ms,
        (EXTRACT(EPOCH FROM (i.ended_at - i.started_at)) * 1000)::bigint,
        a.observed_playing_ms
        FROM media_activity_intervals i
        JOIN media_activities a ON a.id = i.media_activity_id
        WHERE a.client_activity_id = $1`, input.ClientActivityID,
	).Scan(&playedMS, &spanMS, &observedMS); err != nil {
		t.Fatal(err)
	}
	if playedMS != 60_000 || spanMS != 60_000 || observedMS != 60_000 {
		t.Fatalf("played=%d span=%d observed=%d, want 60000/60000/60000", playedMS, spanMS, observedMS)
	}
}

func mediaActivityTestEnv(t *testing.T) (*pgxpool.Pool, uuid.UUID, string, uuid.UUID) {
	t.Helper()
	dsn := os.Getenv("VIDI_TEST_POSTGRES_URL")
	if dsn == "" {
		t.Skip("VIDI_TEST_POSTGRES_URL is not set")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "media_activity_edge_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	config.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, mediaActivityPostgresSchema); err != nil {
		t.Fatal(err)
	}
	device := uuid.New()
	generation := uuid.New()
	if _, err := pool.Exec(ctx,
		`INSERT INTO devices (id, student_id, platform, removed_at, media_enrollment_generation)
		 VALUES ($1,$2,'android',NULL,$3)`, device, uuid.New(), generation,
	); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SECRET_KEY", "media-activity-integration-secret")
	token := security.GenerateDeviceToken(device.String(), "media-activity-integration-secret")
	previousPool := db.Pool
	db.Pool = pool
	t.Cleanup(func() {
		db.Pool = previousPool
		pool.Close()
		_, _ = admin.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
		admin.Close()
	})
	return pool, device, token, generation
}

func submitMediaBatch(t *testing.T, token string, generation uuid.UUID, activities ...mediaActivityInput) (*httptest.ResponseRecorder, mediaActivityIngestResult) {
	t.Helper()
	body, err := json.Marshal(mediaActivityCheckinRequest{Activities: activities})
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("POST", "/api/mdm/checkin/media-activity", bytes.NewReader(body))
	r.Header.Set("X-Device-ID", token)
	r.Header.Set("X-Vidi-Enrollment-Generation", generation.String())
	w := httptest.NewRecorder()
	HandleMediaActivityCheckin(w, r)
	var result mediaActivityIngestResult
	if w.Code == 200 {
		var envelope struct {
			Data mediaActivityIngestResult `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &envelope); err != nil {
			t.Fatalf("decode ingest result: %v (body=%s)", err, w.Body.String())
		}
		result = envelope.Data
	}
	return w, result
}

func TestMediaActivityPostgresPartialIntervalRejection(t *testing.T) {
	pool, _, token, generation := mediaActivityTestEnv(t)
	ctx := context.Background()
	now := time.Now().UTC()
	activityClientID := uuid.NewString()
	validIntervalID := uuid.NewString()
	invalidIntervalID := uuid.NewString()
	input := mediaActivityInput{
		ClientActivityID: activityClientID,
		PackageName:      "com.spotify.music",
		AppName:          "Spotify",
		Title:            ptr("Usseewa"),
		Intervals: []mediaActivityIntervalInput{
			{
				ClientIntervalID: validIntervalID,
				StartedAt:        now.Add(-8 * time.Minute),
				EndedAt:          now.Add(-7 * time.Minute),
				PlayedMS:         60_000,
				EndReason:        "paused",
			},
			{
				ClientIntervalID: invalidIntervalID,
				StartedAt:        now.Add(-6 * time.Minute),
				EndedAt:          now.Add(-5 * time.Minute),
				PlayedMS:         -1,
				EndReason:        "paused",
			},
		},
	}

	w, result := submitMediaBatch(t, token, generation, input)
	if w.Code != 200 {
		t.Fatalf("status = %d body=%s", w.Code, w.Body.String())
	}
	if len(result.CommittedActivityIDs) != 1 || len(result.CommittedIntervalIDs) != 1 ||
		result.CommittedIntervalIDs[0] != validIntervalID {
		t.Fatalf("partial ingest result = %+v", result)
	}
	if len(result.RejectedIntervalIDs) != 1 || result.RejectedIntervalIDs[0] != invalidIntervalID {
		t.Fatalf("invalid interval was not explicitly rejected: %+v", result)
	}
	var observed, intervals int64
	if err := pool.QueryRow(ctx, `SELECT a.observed_playing_ms,
        (SELECT count(*) FROM media_activity_intervals i WHERE i.media_activity_id = a.id)
        FROM media_activities a WHERE a.client_activity_id = $1`, activityClientID,
	).Scan(&observed, &intervals); err != nil {
		t.Fatal(err)
	}
	if observed != 60_000 || intervals != 1 {
		t.Fatalf("stored %dms over %d intervals", observed, intervals)
	}

	// Retrying the same batch is idempotent and reports the same items.
	if _, retry := submitMediaBatch(t, token, generation, input); len(retry.CommittedIntervalIDs) != 1 ||
		len(retry.RejectedIntervalIDs) != 1 {
		t.Fatalf("retry result = %+v", retry)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM media_activity_intervals WHERE media_activity_id = (SELECT id FROM media_activities WHERE client_activity_id = $1)`, activityClientID).Scan(&intervals); err != nil {
		t.Fatal(err)
	}
	if intervals != 1 {
		t.Fatalf("retry duplicated intervals: %d", intervals)
	}

	// A later valid interval appends while the invalid id stays rejected.
	laterIntervalID := uuid.NewString()
	later := input
	later.Intervals = []mediaActivityIntervalInput{
		{
			ClientIntervalID: laterIntervalID,
			StartedAt:        now.Add(-4 * time.Minute),
			EndedAt:          now.Add(-3 * time.Minute),
			PlayedMS:         30_000,
			EndReason:        "stopped",
		},
		input.Intervals[1],
	}
	if _, laterResult := submitMediaBatch(t, token, generation, later); len(laterResult.CommittedIntervalIDs) != 1 ||
		laterResult.CommittedIntervalIDs[0] != laterIntervalID ||
		len(laterResult.RejectedIntervalIDs) != 1 {
		t.Fatalf("later interval result = %+v", laterResult)
	}
	if err := pool.QueryRow(ctx, `SELECT observed_playing_ms,
        (SELECT count(*) FROM media_activity_intervals i WHERE i.media_activity_id = a.id)
        FROM media_activities a WHERE a.client_activity_id = $1`, activityClientID,
	).Scan(&observed, &intervals); err != nil {
		t.Fatal(err)
	}
	if observed != 90_000 || intervals != 2 {
		t.Fatalf("after later append = %dms over %d intervals", observed, intervals)
	}
}

func TestMediaActivityPostgresAcceptsLongContinuousSession(t *testing.T) {
	pool, _, token, generation := mediaActivityTestEnv(t)
	ctx := context.Background()
	now := time.Now().UTC()
	startedAt := now.Add(-25 * time.Hour)
	input := mediaActivityInput{
		ClientActivityID: uuid.NewString(),
		PackageName:      "com.spotify.music",
		AppName:          "Spotify",
		Title:            ptr("Long Mix"),
		Intervals: []mediaActivityIntervalInput{
			{
				ClientIntervalID: uuid.NewString(),
				StartedAt:        startedAt,
				EndedAt:          now,
				PlayedMS:         int64(25 * time.Hour / time.Millisecond),
				EndReason:        "stopped",
			},
		},
	}

	w, result := submitMediaBatch(t, token, generation, input)
	if w.Code != 200 || len(result.CommittedActivityIDs) != 1 {
		t.Fatalf("long session rejected: %d %+v body=%s", w.Code, result, w.Body.String())
	}
	var observed, span, intervals int64
	if err := pool.QueryRow(ctx, `SELECT a.observed_playing_ms,
        (EXTRACT(EPOCH FROM (i.ended_at - i.started_at)) * 1000)::bigint,
        (SELECT count(*) FROM media_activity_intervals j WHERE j.media_activity_id = a.id)
        FROM media_activity_intervals i
        JOIN media_activities a ON a.id = i.media_activity_id
        WHERE a.client_activity_id = $1`, input.ClientActivityID,
	).Scan(&observed, &span, &intervals); err != nil {
		t.Fatal(err)
	}
	expected := int64(25 * time.Hour / time.Millisecond)
	if observed != expected || span != expected || intervals != 1 {
		t.Fatalf("long session stored observed=%d span=%d intervals=%d, want %d", observed, span, intervals, expected)
	}
}

func TestMediaActivityPostgresRejectsExpiredIntervals(t *testing.T) {
	pool, _, token, generation := mediaActivityTestEnv(t)
	ctx := context.Background()
	now := time.Now().UTC()
	startedAt := now.Add(-31 * 24 * time.Hour)
	input := mediaActivityInput{
		ClientActivityID: uuid.NewString(),
		PackageName:      "com.spotify.music",
		AppName:          "Spotify",
		Title:            ptr("Expired"),
		Intervals: []mediaActivityIntervalInput{
			{
				ClientIntervalID: uuid.NewString(),
				StartedAt:        startedAt,
				EndedAt:          startedAt.Add(time.Minute),
				PlayedMS:         60_000,
				EndReason:        "paused",
			},
		},
	}

	w, result := submitMediaBatch(t, token, generation, input)
	if w.Code != 200 {
		t.Fatalf("status = %d body=%s", w.Code, w.Body.String())
	}
	if len(result.CommittedActivityIDs) != 0 || len(result.CommittedIntervalIDs) != 0 {
		t.Fatalf("expired interval was committed: %+v", result)
	}
	if len(result.RejectedActivityIDs) != 1 || len(result.RejectedIntervalIDs) != 1 {
		t.Fatalf("expired interval was not explicitly rejected: %+v", result)
	}
	var activities int64
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM media_activities`).Scan(&activities); err != nil {
		t.Fatal(err)
	}
	if activities != 0 {
		t.Fatalf("expired activity was persisted: %d", activities)
	}
}

func TestMediaActivityPostgresEnrollmentGenerationIsolation(t *testing.T) {
	pool, device, token, generationA := mediaActivityTestEnv(t)
	ctx := context.Background()
	now := time.Now().UTC()
	inputA := mediaActivityInput{
		ClientActivityID: uuid.NewString(),
		PackageName:      "com.spotify.music",
		AppName:          "Spotify",
		Title:            ptr("Old Song"),
		Intervals: []mediaActivityIntervalInput{
			{
				ClientIntervalID: uuid.NewString(),
				StartedAt:        now.Add(-5 * time.Minute),
				EndedAt:          now.Add(-4 * time.Minute),
				PlayedMS:         60_000,
				EndReason:        "paused",
			},
		},
	}

	// Authoritative removal, then the same device row is reactivated with a
	// fresh server generation while the signed token payload stays identical.
	generationB := uuid.New()
	if _, err := pool.Exec(ctx,
		`UPDATE devices SET removed_at = NULL, media_enrollment_generation = $2 WHERE id = $1`,
		device, generationB,
	); err != nil {
		t.Fatal(err)
	}

	// The prepared request from enrollment A arrives after reactivation.
	w, _ := submitMediaBatch(t, token, generationA, inputA)
	if w.Code != http.StatusConflict {
		t.Fatalf("stale generation status = %d body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "stale enrollment generation") {
		t.Fatalf("stale generation body = %q", w.Body.String())
	}
	var persisted int64
	if err := pool.QueryRow(ctx,
		`SELECT count(*) FROM media_activities WHERE device_id = $1`, device,
	).Scan(&persisted); err != nil {
		t.Fatal(err)
	}
	if persisted != 0 {
		t.Fatalf("stale enrollment persisted %d activities", persisted)
	}

	// The current enrollment uploads normally with the same token.
	inputB := inputA
	inputB.ClientActivityID = uuid.NewString()
	inputB.Title = ptr("New Song")
	inputB.Intervals[0].ClientIntervalID = uuid.NewString()
	w, result := submitMediaBatch(t, token, generationB, inputB)
	if w.Code != 200 || len(result.CommittedActivityIDs) != 1 {
		t.Fatalf("current generation ingest = %d %+v body=%s", w.Code, result, w.Body.String())
	}
	if err := pool.QueryRow(ctx,
		`SELECT count(*) FROM media_activities WHERE device_id = $1`, device,
	).Scan(&persisted); err != nil {
		t.Fatal(err)
	}
	if persisted != 1 {
		t.Fatalf("current enrollment persisted %d activities, want 1", persisted)
	}
}

// TestMediaActivityPostgresGenerationRaceRemovalCommitsFirst proves the
// authoritative device/generation check is serialized with enrollment
// lifecycle changes by the device row lock: a stale batch blocked behind a
// committed reactivation is rejected with zero rows.
func TestMediaActivityPostgresGenerationRaceRemovalCommitsFirst(t *testing.T) {
	pool, device, token, generationA := mediaActivityTestEnv(t)
	ctx := context.Background()
	now := time.Now().UTC()
	inputA := mediaActivityInput{
		ClientActivityID: uuid.NewString(),
		PackageName:      "com.spotify.music",
		AppName:          "Spotify",
		Title:            ptr("Old Song"),
		Intervals: []mediaActivityIntervalInput{
			{
				ClientIntervalID: uuid.NewString(),
				StartedAt:        now.Add(-5 * time.Minute),
				EndedAt:          now.Add(-4 * time.Minute),
				PlayedMS:         60_000,
				EndReason:        "paused",
			},
		},
	}
	inputB := inputA
	inputB.ClientActivityID = uuid.NewString()
	inputB.Title = ptr("New Song")
	inputB.Intervals[0].ClientIntervalID = uuid.NewString()

	// Hold the device row lock in an uncommitted reactivation transaction and
	// rotate the generation to B.
	conn, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	txB, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	generationB := uuid.New()
	if _, err := txB.Exec(ctx,
		`UPDATE devices SET removed_at = NULL, media_enrollment_generation = $2 WHERE id = $1`,
		device, generationB,
	); err != nil {
		t.Fatal(err)
	}

	// Start the stale A request. It must block on the device FOR UPDATE lock
	// inside its own persistence transaction.
	resultCh := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		w, _ := submitMediaBatch(t, token, generationA, inputA)
		resultCh <- w
	}()

	// Wait until the handler's backend is actively waiting on a lock for the
	// device row inside its persistence transaction.
	deadline := time.Now().Add(5 * time.Second)
	for {
		var waiting int
		if err := pool.QueryRow(ctx,
			`SELECT count(*) FROM pg_stat_activity
			 WHERE state = 'active'
			   AND wait_event_type = 'Lock'
			   AND query ILIKE '%media_enrollment_generation%'`,
		).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("stale media transaction never blocked on the device lock")
		}
		time.Sleep(10 * time.Millisecond)
	}

	if err := txB.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case w := <-resultCh:
		if w.Code != http.StatusConflict {
			t.Fatalf("stale generation status = %d body=%s", w.Code, w.Body.String())
		}
		if !strings.Contains(w.Body.String(), "stale enrollment generation") {
			t.Fatalf("stale generation body = %q", w.Body.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("stale media transaction did not finish")
	}

	var persisted int64
	if err := pool.QueryRow(ctx,
		`SELECT count(*) FROM media_activities WHERE device_id = $1`, device,
	).Scan(&persisted); err != nil {
		t.Fatal(err)
	}
	if persisted != 0 {
		t.Fatalf("stale enrollment persisted %d activities", persisted)
	}

	w, result := submitMediaBatch(t, token, generationB, inputB)
	if w.Code != 200 || len(result.CommittedActivityIDs) != 1 {
		t.Fatalf("current generation ingest = %d %+v body=%s", w.Code, result, w.Body.String())
	}
}

// TestMediaActivityPostgresGenerationRaceMediaCommitsFirst proves the inverse
// ordering: when the media transaction takes the device lock first, its rows
// are historically part of the current enrollment and later reactivation does
// not retroactively invalidate them; subsequent stale batches are rejected.
func TestMediaActivityPostgresGenerationRaceMediaCommitsFirst(t *testing.T) {
	pool, device, _, generationA := mediaActivityTestEnv(t)
	ctx := context.Background()
	now := time.Now().UTC()
	activityID := uuid.New()

	conn, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var studentID, lockedGeneration uuid.UUID
	if err := tx.QueryRow(ctx,
		`SELECT student_id, media_enrollment_generation FROM devices
		 WHERE id = $1 AND removed_at IS NULL FOR UPDATE`, device,
	).Scan(&studentID, &lockedGeneration); err != nil {
		t.Fatal(err)
	}
	if lockedGeneration != generationA {
		t.Fatalf("locked generation = %s, want %s", lockedGeneration, generationA)
	}
	if _, err := tx.Exec(ctx,
		`INSERT INTO media_activities
		 (id, client_activity_id, device_id, package_name, app_name, title,
		  first_started_at, last_ended_at, observed_playing_ms)
		 VALUES ($1, $2, $3, 'com.spotify.music', 'Spotify', 'Old Song', $4, $5, 60000)`,
		activityID, uuid.New(), device, now.Add(-5*time.Minute), now.Add(-4*time.Minute),
	); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}

	generationB := uuid.New()
	if _, err := pool.Exec(ctx,
		`UPDATE devices SET media_enrollment_generation = $2 WHERE id = $1`,
		device, generationB,
	); err != nil {
		t.Fatal(err)
	}

	var persisted int64
	if err := pool.QueryRow(ctx,
		`SELECT count(*) FROM media_activities WHERE device_id = $1`, device,
	).Scan(&persisted); err != nil {
		t.Fatal(err)
	}
	if persisted != 1 {
		t.Fatalf("media-first transaction lost its row: %d", persisted)
	}

	// A never-arrived stale batch is rejected without adding rows.
	staleActivity := mediaActivityInput{
		ClientActivityID: uuid.NewString(),
		PackageName:      "com.spotify.music",
		AppName:          "Spotify",
		Title:            ptr("Stale Song"),
		Intervals: []mediaActivityIntervalInput{
			{
				ClientIntervalID: uuid.NewString(),
				StartedAt:        now.Add(-3 * time.Minute),
				EndedAt:          now.Add(-2 * time.Minute),
				PlayedMS:         60_000,
				EndReason:        "paused",
			},
		},
	}
	token := security.GenerateDeviceToken(device.String(), "media-activity-integration-secret")
	w, _ := submitMediaBatch(t, token, generationA, staleActivity)
	if w.Code != http.StatusConflict {
		t.Fatalf("post-rotation stale status = %d body=%s", w.Code, w.Body.String())
	}
	if err := pool.QueryRow(ctx,
		`SELECT count(*) FROM media_activities WHERE device_id = $1`, device,
	).Scan(&persisted); err != nil {
		t.Fatal(err)
	}
	if persisted != 1 {
		t.Fatalf("stale batch changed persisted count to %d", persisted)
	}
}
