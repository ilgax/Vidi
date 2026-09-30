package api

import (
	"context"
	"errors"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"core/internal/db"
	"core/internal/security"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func mediaTestInput(now time.Time) mediaActivityInput {
	startedAt := now.Add(-2 * time.Minute)
	return mediaActivityInput{
		ClientActivityID:  uuid.NewString(),
		PackageName:       "com.spotify.music",
		AppName:           "Spotify",
		Title:             ptr("  Usseewa  "),
		Creator:           ptr("Ado"),
		ObservedPlayingMS: 999_999,
		Intervals: []mediaActivityIntervalInput{
			{
				ClientIntervalID: uuid.NewString(),
				StartedAt:        startedAt,
				EndedAt:          startedAt.Add(60 * time.Second),
				PlayedMS:         60_000,
				EndReason:        "paused",
			},
			{
				ClientIntervalID: uuid.NewString(),
				StartedAt:        startedAt.Add(90 * time.Second),
				EndedAt:          startedAt.Add(120 * time.Second),
				PlayedMS:         30_000,
				EndReason:        "metadata_changed",
			},
		},
	}
}

func TestClassifyMediaActivitiesValidatesFields(t *testing.T) {
	now := time.Date(2026, time.September, 20, 12, 0, 0, 0, time.UTC)

	valid, rejectedActivities, rejectedIntervals := classifyMediaActivities(
		[]mediaActivityInput{mediaTestInput(now)}, now,
	)
	if len(valid) != 1 || len(rejectedActivities) != 0 || len(rejectedIntervals) != 0 {
		t.Fatalf(
			"valid batch = %d valid/%d rejected activities/%d rejected intervals",
			len(valid), len(rejectedActivities), len(rejectedIntervals),
		)
	}
	normalized := valid[0]
	if normalized.Title == nil || *normalized.Title != "Usseewa" {
		t.Fatalf("title was not trimmed: %v", normalized.Title)
	}
	if normalized.PackageName != "com.spotify.music" || normalized.AppName != "Spotify" {
		t.Fatalf("identity = %q/%q", normalized.PackageName, normalized.AppName)
	}
	if len(normalized.Intervals) != 2 {
		t.Fatalf("intervals = %d, want 2", len(normalized.Intervals))
	}

	cases := map[string]func(*mediaActivityInput){
		"malformed activity id": func(in *mediaActivityInput) { in.ClientActivityID = "not-a-uuid" },
		"nil activity id":       func(in *mediaActivityInput) { in.ClientActivityID = uuid.Nil.String() },
		"blank package":         func(in *mediaActivityInput) { in.PackageName = "  " },
		"package with newline":  func(in *mediaActivityInput) { in.PackageName = "com.spotify\nmusic" },
		"oversized title": func(in *mediaActivityInput) {
			in.Title = ptr(strings.Repeat("a", mediaActivityMaxRunes+1))
		},
		"negative duration": func(in *mediaActivityInput) { in.MediaDurationMS = ptr(int64(-1)) },
		"absurd duration":   func(in *mediaActivityInput) { in.MediaDurationMS = ptr(mediaActivityMaxDurationMS + 1) },
		"negative observed": func(in *mediaActivityInput) { in.ObservedPlayingMS = -1 },
		"too many intervals": func(in *mediaActivityInput) {
			in.Intervals = make([]mediaActivityIntervalInput, mediaActivityMaxIntervals+1)
		},
		"no valid intervals": func(in *mediaActivityInput) { in.Intervals = nil },
	}
	for name, mutate := range cases {
		input := mediaTestInput(now)
		mutate(&input)
		valid, rejectedActivities, _ := classifyMediaActivities([]mediaActivityInput{input}, now)
		if len(valid) != 0 || len(rejectedActivities) != 1 {
			t.Fatalf(
				"%s: valid=%d rejected=%d, want rejected",
				name, len(valid), len(rejectedActivities),
			)
		}
		if _, err := uuid.Parse(rejectedActivities[0]); name != "malformed activity id" && err != nil {
			t.Fatalf("%s: rejected id %q is not a uuid", name, rejectedActivities[0])
		}
	}
}

func TestClassifyMediaActivitiesReportsEveryRejectedInterval(t *testing.T) {
	now := time.Date(2026, time.September, 20, 12, 0, 0, 0, time.UTC)

	// One valid plus one invalid interval must commit the valid sibling and
	// explicitly reject the invalid one.
	input := mediaTestInput(now)
	badIntervalID := input.Intervals[0].ClientIntervalID
	input.Intervals[0].PlayedMS = -1

	valid, rejectedActivities, rejectedIntervals := classifyMediaActivities([]mediaActivityInput{input}, now)
	if len(valid) != 1 || len(rejectedActivities) != 0 {
		t.Fatalf("valid=%d rejected activities=%d", len(valid), len(rejectedActivities))
	}
	if len(valid[0].Intervals) != 1 {
		t.Fatalf("valid intervals = %d, want the valid sibling", len(valid[0].Intervals))
	}
	if len(rejectedIntervals) != 1 || rejectedIntervals[0] != badIntervalID {
		t.Fatalf("rejected intervals = %v, want [%s]", rejectedIntervals, badIntervalID)
	}

	// Multiple valid and multiple invalid intervals stay separated.
	multi := mediaTestInput(now)
	multi.Intervals = []mediaActivityIntervalInput{
		{ClientIntervalID: uuid.NewString(), StartedAt: now.Add(-6 * time.Minute), EndedAt: now.Add(-5 * time.Minute), PlayedMS: 60_000, EndReason: "paused"},
		{ClientIntervalID: uuid.NewString(), StartedAt: now.Add(-4 * time.Minute), EndedAt: now.Add(-3 * time.Minute), PlayedMS: -1, EndReason: "paused"},
		{ClientIntervalID: uuid.NewString(), StartedAt: now.Add(-2 * time.Minute), EndedAt: now.Add(-time.Minute), PlayedMS: 60_000, EndReason: "stopped"},
		{ClientIntervalID: "not-a-uuid", StartedAt: now.Add(-time.Minute), EndedAt: now, PlayedMS: 60_000, EndReason: "paused"},
	}
	valid, rejectedActivities, rejectedIntervals = classifyMediaActivities([]mediaActivityInput{multi}, now)
	if len(valid) != 1 || len(rejectedActivities) != 0 {
		t.Fatalf("multi valid=%d rejected activities=%d", len(valid), len(rejectedActivities))
	}
	if len(valid[0].Intervals) != 2 {
		t.Fatalf("multi valid intervals = %d, want 2", len(valid[0].Intervals))
	}
	if len(rejectedIntervals) != 2 {
		t.Fatalf("multi rejected intervals = %v, want 2", rejectedIntervals)
	}
	if !slices.Contains(rejectedIntervals, "not-a-uuid") {
		t.Fatalf("unparseable interval id was not reported: %v", rejectedIntervals)
	}

	// All intervals invalid rejects the activity and reports every interval.
	allBad := mediaTestInput(now)
	for index := range allBad.Intervals {
		allBad.Intervals[index].PlayedMS = -1
	}
	valid, rejectedActivities, rejectedIntervals = classifyMediaActivities([]mediaActivityInput{allBad}, now)
	if len(valid) != 0 || len(rejectedActivities) != 1 {
		t.Fatalf("all-invalid valid=%d rejected=%d", len(valid), len(rejectedActivities))
	}
	if len(rejectedIntervals) != 2 {
		t.Fatalf("all-invalid rejected intervals = %v, want 2", rejectedIntervals)
	}
}

func TestClassifyMediaActivitiesHandlesDuplicateIntervalIDsDeterministically(t *testing.T) {
	now := time.Date(2026, time.September, 20, 12, 0, 0, 0, time.UTC)
	input := mediaTestInput(now)
	duplicate := uuid.NewString()
	input.Intervals[0].ClientIntervalID = duplicate
	input.Intervals[1].ClientIntervalID = duplicate

	valid, rejectedActivities, rejectedIntervals := classifyMediaActivities([]mediaActivityInput{input}, now)
	if len(valid) != 1 || len(rejectedActivities) != 0 || len(rejectedIntervals) != 0 {
		t.Fatalf(
			"duplicate ids: valid=%d rejected activities=%d rejected intervals=%v",
			len(valid), len(rejectedActivities), rejectedIntervals,
		)
	}
	// Both occurrences remain valid siblings; the database unique constraint
	// makes the retry idempotent.
	if len(valid[0].Intervals) != 2 {
		t.Fatalf("duplicate intervals = %d, want 2", len(valid[0].Intervals))
	}
}

func TestClassifyMediaActivitiesRejectsExpiredIntervals(t *testing.T) {
	now := time.Date(2026, time.September, 20, 12, 0, 0, 0, time.UTC)
	input := mediaTestInput(now)
	expiredID := input.Intervals[0].ClientIntervalID
	input.Intervals[0].StartedAt = now.Add(-mediaActivityRetention - time.Hour)
	input.Intervals[0].EndedAt = now.Add(-mediaActivityRetention - 30*time.Minute)

	valid, rejectedActivities, rejectedIntervals := classifyMediaActivities([]mediaActivityInput{input}, now)
	if len(valid) != 1 || len(rejectedActivities) != 0 {
		t.Fatalf("valid=%d rejected activities=%d", len(valid), len(rejectedActivities))
	}
	if len(rejectedIntervals) != 1 || rejectedIntervals[0] != expiredID {
		t.Fatalf("expired interval was not rejected: %v", rejectedIntervals)
	}
}

func TestClassifyMediaActivitiesDropsInvalidIntervals(t *testing.T) {
	now := time.Date(2026, time.September, 20, 12, 0, 0, 0, time.UTC)
	cases := map[string]func(*mediaActivityIntervalInput){
		"malformed interval id": func(in *mediaActivityIntervalInput) { in.ClientIntervalID = "x" },
		"reversed interval":     func(in *mediaActivityIntervalInput) { in.EndedAt = in.StartedAt },
		"future interval": func(in *mediaActivityIntervalInput) {
			in.StartedAt = now.Add(time.Hour)
			in.EndedAt = now.Add(2 * time.Hour)
		},
		"negative played":    func(in *mediaActivityIntervalInput) { in.PlayedMS = -1 },
		"played beyond span": func(in *mediaActivityIntervalInput) { in.PlayedMS = 120_000 },
		"played beyond max interval": func(in *mediaActivityIntervalInput) {
			in.StartedAt = now.Add(-31 * 24 * time.Hour)
			in.EndedAt = now
			in.PlayedMS = mediaActivityMaxIntervalMS + 1
		},
		"invalid end reason": func(in *mediaActivityIntervalInput) { in.EndReason = "Paused!" },
		"empty end reason":   func(in *mediaActivityIntervalInput) { in.EndReason = "" },
	}
	for name, mutate := range cases {
		input := mediaTestInput(now)
		originalIntervalID := input.Intervals[0].ClientIntervalID
		mutate(&input.Intervals[0])
		expectedRejectedID := strings.TrimSpace(input.Intervals[0].ClientIntervalID)
		valid, rejectedActivities, rejectedIntervals := classifyMediaActivities([]mediaActivityInput{input}, now)
		if len(valid) != 1 || len(rejectedActivities) != 0 {
			t.Fatalf("%s: valid=%d rejected activities=%d", name, len(valid), len(rejectedActivities))
		}
		if len(valid[0].Intervals) != 1 {
			t.Fatalf("%s: intervals = %d, want the one valid sibling", name, len(valid[0].Intervals))
		}
		if valid[0].Intervals[0].ID.String() == originalIntervalID {
			t.Fatalf("%s: invalid interval was accepted", name)
		}
		if !slices.Contains(rejectedIntervals, expectedRejectedID) {
			t.Fatalf("%s: invalid interval was not explicitly rejected: %v", name, rejectedIntervals)
		}
	}

	// A later valid interval survives an invalid sibling.
	input := mediaTestInput(now)
	input.Intervals[0].PlayedMS = -1
	valid, _, _ := classifyMediaActivities([]mediaActivityInput{input}, now)
	if len(valid) != 1 || len(valid[0].Intervals) != 1 {
		t.Fatalf("partial interval validation = %+v", valid)
	}
}

func TestMediaActivityIntervalLimitMatchesClientContract(t *testing.T) {
	// Must match Android's MEDIA_ACTIVITY_MAX_INTERVALS_PER_REQUEST; the client
	// chunks longer logical activities instead of truncating them.
	if mediaActivityMaxIntervals != 400 {
		t.Fatalf("mediaActivityMaxIntervals = %d, want 400", mediaActivityMaxIntervals)
	}
}

func TestNormalizeMediaIntervalUsesMonotonicPlayedDuration(t *testing.T) {
	now := time.Date(2026, time.September, 20, 12, 0, 0, 0, time.UTC)
	startedAt := now.Add(-30 * time.Minute)

	// A wall-clock jump forward during playback must not stretch the stored
	// span: the interval's effective end is start + monotonic played_ms.
	forward := mediaActivityIntervalInput{
		ClientIntervalID: uuid.NewString(),
		StartedAt:        startedAt,
		EndedAt:          startedAt.Add(30 * time.Minute),
		PlayedMS:         60_000,
		EndReason:        "paused",
	}
	interval, ok := normalizeMediaInterval(forward, now)
	if !ok {
		t.Fatal("forward clock jump interval was rejected")
	}
	if !interval.EndedAt.Equal(startedAt.Add(time.Minute)) {
		t.Fatalf("effective end = %s, want %s", interval.EndedAt, startedAt.Add(time.Minute))
	}
	if interval.EndedAt.Sub(interval.StartedAt).Milliseconds() != interval.PlayedMS {
		t.Fatalf(
			"span %d does not match played %d",
			interval.EndedAt.Sub(interval.StartedAt).Milliseconds(),
			interval.PlayedMS,
		)
	}

	// A small wall-clock drift inside the validation slack still normalizes to
	// the monotonic duration.
	drift := forward
	drift.EndedAt = startedAt.Add(61 * time.Second)
	interval, ok = normalizeMediaInterval(drift, now)
	if !ok {
		t.Fatal("drift interval was rejected")
	}
	if interval.EndedAt.Sub(interval.StartedAt).Milliseconds() != interval.PlayedMS {
		t.Fatalf(
			"drift span %d does not match played %d",
			interval.EndedAt.Sub(interval.StartedAt).Milliseconds(),
			interval.PlayedMS,
		)
	}

	// A zero-duration PLAYING observation still stores an ordered interval.
	zero := forward
	zero.EndedAt = startedAt.Add(time.Second)
	zero.PlayedMS = 0
	interval, ok = normalizeMediaInterval(zero, now)
	if !ok || !interval.EndedAt.After(interval.StartedAt) {
		t.Fatal("zero played interval must keep an ordered span")
	}
}

func TestClassifyMediaActivitiesFallsBackToPackageName(t *testing.T) {
	now := time.Date(2026, time.September, 20, 12, 0, 0, 0, time.UTC)
	input := mediaTestInput(now)
	input.AppName = "   "
	valid, rejectedActivities, _ := classifyMediaActivities([]mediaActivityInput{input}, now)
	if len(valid) != 1 || len(rejectedActivities) != 0 {
		t.Fatalf("valid=%d rejected=%d", len(valid), len(rejectedActivities))
	}
	if valid[0].AppName != input.PackageName {
		t.Fatalf("app name = %q, want package fallback", valid[0].AppName)
	}
}

func TestClassifyMediaActivitiesRejectsDuplicateIdentity(t *testing.T) {
	now := time.Date(2026, time.September, 20, 12, 0, 0, 0, time.UTC)
	batch := []mediaActivityInput{mediaTestInput(now), mediaTestInput(now)}
	batch[1].ClientActivityID = batch[0].ClientActivityID

	valid, rejectedActivities, _ := classifyMediaActivities(batch, now)
	if len(valid) != 1 || len(rejectedActivities) != 1 {
		t.Fatalf("valid=%d rejected=%d, want one of each", len(valid), len(rejectedActivities))
	}
}

func TestClassifyMediaActivitiesRejectsOversizedBatchAtHandler(t *testing.T) {
	t.Setenv("SECRET_KEY", "test-secret-key")
	deviceID := uuid.New()
	token := security.GenerateDeviceToken(deviceID.String(), "test-secret-key")
	activities := make([]string, mediaActivityMaxActivities+1)
	for index := range activities {
		activities[index] = "{}"
	}
	r := httptest.NewRequest(
		"POST",
		"/api/mdm/checkin/media-activity",
		bodyFromString(`{"activities":[`+strings.Join(activities, ",")+`]}`),
	)
	r.Header.Set("X-Device-ID", token)
	r.Header.Set("X-Vidi-Enrollment-Generation", uuid.NewString())
	w := httptest.NewRecorder()
	HandleMediaActivityCheckin(w, r)
	if w.Code != 400 {
		t.Fatalf("oversized batch status = %d, want 400", w.Code)
	}
}

func TestHandleMediaActivityCheckinRequiresEnrollmentGeneration(t *testing.T) {
	t.Setenv("SECRET_KEY", "test-secret-key")
	deviceID := uuid.New()
	token := security.GenerateDeviceToken(deviceID.String(), "test-secret-key")

	for name, generation := range map[string]string{
		"missing generation":   "",
		"malformed generation": "not-a-uuid",
		"nil generation":       uuid.Nil.String(),
	} {
		r := httptest.NewRequest("POST", "/api/mdm/checkin/media-activity", bodyFromString(`{"activities":[]}`))
		r.Header.Set("X-Device-ID", token)
		if generation != "" {
			r.Header.Set("X-Vidi-Enrollment-Generation", generation)
		}
		w := httptest.NewRecorder()
		HandleMediaActivityCheckin(w, r)
		if w.Code != 400 {
			t.Fatalf("%s status = %d, want 400", name, w.Code)
		}
		if !strings.Contains(w.Body.String(), "enrollment generation") {
			t.Fatalf("%s body = %q", name, w.Body.String())
		}
	}
}

func TestHandleMediaActivityCheckinRejectsUnsignedDevice(t *testing.T) {
	r := httptest.NewRequest("POST", "/api/mdm/checkin/media-activity", bodyFromString(`{}`))
	r.Header.Set("X-Device-ID", uuid.NewString())
	w := httptest.NewRecorder()
	HandleMediaActivityCheckin(w, r)
	if w.Code != 401 {
		t.Fatalf("unsigned identity accepted: %d", w.Code)
	}
}

func TestPersistMediaActivitiesRecomputesAggregateFromIntervals(t *testing.T) {
	now := time.Date(2026, time.September, 20, 12, 0, 0, 0, time.UTC)
	input := mediaTestInput(now)
	valid, rejectedActivities, _ := classifyMediaActivities([]mediaActivityInput{input}, now)
	if len(valid) != 1 || len(rejectedActivities) != 0 {
		t.Fatalf("classification failed")
	}

	oldPool := db.Pool
	defer func() { db.Pool = oldPool }()
	var statements []string
	var arguments [][]any
	activityRowID := uuid.New()
	generation := uuid.New()
	db.Pool = &MockDB{
		queryRowScanFns: []func(dest ...any) error{
			func(dest ...any) error {
				*(dest[0].(*uuid.UUID)) = uuid.New()
				*(dest[1].(*uuid.UUID)) = generation
				return nil
			},
			func(dest ...any) error {
				*(dest[0].(*uuid.UUID)) = activityRowID
				*(dest[1].(*string)) = "com.spotify.music"
				*(dest[2].(**string)) = ptr("Usseewa")
				return nil
			},
		},
		ExecFunc: func(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
			statements = append(statements, sql)
			arguments = append(arguments, args)
			return pgconn.NewCommandTag("INSERT 0 1"), nil
		},
	}

	result, err := persistMediaActivities(context.Background(), uuid.New(), generation, valid)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.CommittedActivityIDs) != 1 || len(result.CommittedIntervalIDs) != 2 {
		t.Fatalf("result = %+v", result)
	}
	if len(result.RejectedActivityIDs) != 0 {
		t.Fatalf("unexpected rejections: %v", result.RejectedActivityIDs)
	}

	var sawRecompute bool
	for _, statement := range statements {
		if strings.Contains(statement, "UPDATE media_activities") {
			sawRecompute = true
			if !strings.Contains(statement, "observed_playing_ms = s.observed_playing_ms") {
				t.Fatalf("aggregate not recomputed from intervals: %q", statement)
			}
			if !strings.Contains(statement, "COALESCE(a.creator, $3)") {
				t.Fatalf("missing metadata enrichment: %q", statement)
			}
		}
		if strings.Contains(statement, "INSERT INTO media_activity_intervals") &&
			!strings.Contains(statement, "ON CONFLICT (media_activity_id, client_interval_id) DO NOTHING") {
			t.Fatalf("interval insert is not idempotent: %q", statement)
		}
	}
	for _, args := range arguments {
		for _, arg := range args {
			if value, ok := arg.(int64); ok && value == 999_999 {
				t.Fatalf("client aggregate was persisted: %v", args)
			}
		}
	}
	if !sawRecompute {
		t.Fatalf("no recompute statement issued: %v", statements)
	}
}

func TestPersistMediaActivitiesRejectsIdentityConflict(t *testing.T) {
	now := time.Date(2026, time.September, 20, 12, 0, 0, 0, time.UTC)
	input := mediaTestInput(now)
	valid, _, _ := classifyMediaActivities([]mediaActivityInput{input}, now)

	oldPool := db.Pool
	defer func() { db.Pool = oldPool }()
	executed := 0
	generation := uuid.New()
	db.Pool = &MockDB{
		queryRowScanFns: []func(dest ...any) error{
			func(dest ...any) error {
				*(dest[0].(*uuid.UUID)) = uuid.New()
				*(dest[1].(*uuid.UUID)) = generation
				return nil
			},
			func(dest ...any) error {
				*(dest[0].(*uuid.UUID)) = uuid.New()
				*(dest[1].(*string)) = "com.other.app"
				*(dest[2].(**string)) = ptr("Usseewa")
				return nil
			},
		},
		ExecFunc: func(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
			executed++
			return pgconn.NewCommandTag("INSERT 0 1"), nil
		},
	}

	result, err := persistMediaActivities(context.Background(), uuid.New(), generation, valid)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.RejectedActivityIDs) != 1 || len(result.CommittedActivityIDs) != 0 {
		t.Fatalf("identity conflict not rejected: %+v", result)
	}
	if len(result.RejectedIntervalIDs) != 2 {
		t.Fatalf("identity conflict did not reject its intervals: %+v", result)
	}
	if executed != 0 {
		t.Fatalf("identity conflict still wrote %d statements", executed)
	}
}

func TestPersistMediaActivitiesRejectsStaleGenerationInTransaction(t *testing.T) {
	now := time.Date(2026, time.September, 20, 12, 0, 0, 0, time.UTC)
	input := mediaTestInput(now)
	valid, _, _ := classifyMediaActivities([]mediaActivityInput{input}, now)

	oldPool := db.Pool
	defer func() { db.Pool = oldPool }()
	executed := 0
	db.Pool = &MockDB{
		queryRowScanFns: []func(dest ...any) error{
			func(dest ...any) error {
				*(dest[0].(*uuid.UUID)) = uuid.New()
				// The device row has already rotated to a newer generation.
				*(dest[1].(*uuid.UUID)) = uuid.New()
				return nil
			},
		},
		ExecFunc: func(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
			executed++
			return pgconn.NewCommandTag("INSERT 0 1"), nil
		},
	}

	result, err := persistMediaActivities(context.Background(), uuid.New(), uuid.New(), valid)
	if !errors.Is(err, errMediaActivityStaleGeneration) {
		t.Fatalf("stale generation err = %v, want stale-generation sentinel", err)
	}
	if len(result.CommittedActivityIDs) != 0 || len(result.CommittedIntervalIDs) != 0 {
		t.Fatalf("stale generation committed rows: %+v", result)
	}
	if executed != 0 {
		t.Fatalf("stale generation still wrote %d statements", executed)
	}
}

func TestPersistMediaActivitiesReportsRemovedDevice(t *testing.T) {
	now := time.Date(2026, time.September, 20, 12, 0, 0, 0, time.UTC)
	valid, _, _ := classifyMediaActivities([]mediaActivityInput{mediaTestInput(now)}, now)

	oldPool := db.Pool
	defer func() { db.Pool = oldPool }()
	executed := 0
	db.Pool = &MockDB{
		queryRowScanFns: []func(dest ...any) error{
			func(dest ...any) error { return pgx.ErrNoRows },
		},
		ExecFunc: func(_ context.Context, _ string, _ ...any) (pgconn.CommandTag, error) {
			executed++
			return pgconn.NewCommandTag("INSERT 0 1"), nil
		},
	}

	result, err := persistMediaActivities(context.Background(), uuid.New(), uuid.New(), valid)
	if !errors.Is(err, errMediaActivityDeviceNotFound) {
		t.Fatalf("removed device err = %v, want not-found sentinel", err)
	}
	if len(result.CommittedActivityIDs) != 0 {
		t.Fatalf("removed device committed rows: %+v", result)
	}
	if executed != 0 {
		t.Fatalf("removed device still wrote %d statements", executed)
	}
}

func TestPersistMediaActivitiesInsertsNewActivity(t *testing.T) {
	now := time.Date(2026, time.September, 20, 12, 0, 0, 0, time.UTC)
	input := mediaTestInput(now)
	valid, _, _ := classifyMediaActivities([]mediaActivityInput{input}, now)

	oldPool := db.Pool
	defer func() { db.Pool = oldPool }()
	var insertArgs []any
	generation := uuid.New()
	db.Pool = &MockDB{
		queryRowScanFns: []func(dest ...any) error{
			func(dest ...any) error {
				*(dest[0].(*uuid.UUID)) = uuid.New()
				*(dest[1].(*uuid.UUID)) = generation
				return nil
			},
			func(dest ...any) error { return pgx.ErrNoRows },
		},
		ExecFunc: func(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
			if strings.Contains(sql, "INSERT INTO media_activities") {
				insertArgs = args
			}
			return pgconn.NewCommandTag("INSERT 0 1"), nil
		},
	}

	result, err := persistMediaActivities(context.Background(), uuid.New(), generation, valid)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.CommittedActivityIDs) != 1 {
		t.Fatalf("result = %+v", result)
	}
	if insertArgs == nil {
		t.Fatal("new activity was not inserted")
	}
	// The new row uses interval-derived bounds (60s + 30s played, 2 minutes
	// first-to-last), never the bogus client aggregate.
	if got := insertArgs[11].(int64); got != 90_000 {
		t.Fatalf("stored observed_playing_ms = %d, want 90000", got)
	}
}

func TestCleanupMediaActivitiesUsesThirtyDayIntervalCutoff(t *testing.T) {
	old := db.Pool
	defer func() { db.Pool = old }()

	var statement, assetStatement string
	var cutoff time.Time
	db.Pool = &MockDB{
		ExecFunc: func(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
			if strings.Contains(sql, "SELECT id FROM devices") {
				if !strings.Contains(sql, "ORDER BY id FOR UPDATE") {
					t.Fatal("cleanup must serialize reference changes")
				}
				return pgconn.NewCommandTag("SELECT 1"), nil
			}
			if strings.Contains(sql, "DELETE FROM media_activity_assets") {
				assetStatement = sql
				if len(args) != 0 {
					t.Fatal("asset cleanup must use retained references")
				}
				return pgconn.NewCommandTag("DELETE 2"), nil
			}
			statement = sql
			if len(args) != 1 {
				t.Fatalf("cleanup args = %d, want 1", len(args))
			}
			var ok bool
			cutoff, ok = args[0].(time.Time)
			if !ok {
				t.Fatalf("cleanup cutoff type = %T, want time.Time", args[0])
			}
			return pgconn.NewCommandTag("DELETE 3"), nil
		},
	}

	now := time.Date(2026, time.September, 20, 12, 0, 0, 0, time.FixedZone("UTC+3", 3*60*60))
	if err := CleanupMediaActivities(context.Background(), now); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(statement, "DELETE FROM media_activity_intervals") ||
		!strings.Contains(statement, "ended_at < $1") {
		t.Fatalf("unexpected media interval cleanup SQL: %q", statement)
	}
	if !strings.Contains(statement, "MIN(i.started_at)") ||
		!strings.Contains(statement, "SUM(i.played_ms)") ||
		!strings.Contains(statement, "ended_at >= $1") {
		t.Fatalf("parent recompute missing from cleanup SQL: %q", statement)
	}
	if !strings.Contains(statement, "DELETE FROM media_activities") {
		t.Fatalf("empty parent deletion missing from cleanup SQL: %q", statement)
	}
	if !strings.Contains(assetStatement, "a.device_id = asset.device_id") ||
		!strings.Contains(assetStatement, "a.artwork_sha256 = asset.sha256 OR a.app_icon_sha256 = asset.sha256") {
		t.Fatalf("asset cleanup must be device-scoped and preserve both references: %q", assetStatement)
	}
	expected := now.UTC().Add(-30 * 24 * time.Hour)
	if !cutoff.Equal(expected) {
		t.Fatalf("cleanup cutoff = %s, want %s", cutoff, expected)
	}
}

func TestClassifyMediaActivitiesRejectsNULMetadata(t *testing.T) {
	now := time.Date(2026, time.September, 20, 12, 0, 0, 0, time.UTC)
	input := mediaTestInput(now)
	title := "Song\x00"
	input.Title = &title
	valid, rejectedActivities, _ := classifyMediaActivities([]mediaActivityInput{input}, now)
	if len(valid) != 0 || len(rejectedActivities) != 1 {
		t.Fatalf("valid=%d rejected=%d", len(valid), len(rejectedActivities))
	}
}
