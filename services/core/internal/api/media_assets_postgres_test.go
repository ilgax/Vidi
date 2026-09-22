//go:build integration

package api

import (
	"bytes"
	"context"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"core/internal/security"
)

func TestMediaActivityPostgresAssets(t *testing.T) {
	pool, device, token, generation := mediaActivityTestEnv(t)
	ctx := context.Background()
	router := chi.NewRouter()
	router.Put("/assets/{sha256}", HandleMediaAssetCheckin)
	upload := func(body []byte, hash, mime, credential string, gen uuid.UUID, expected int) {
		t.Helper()
		req := httptest.NewRequest("PUT", "/assets/"+hash, bytes.NewReader(body))
		req.Header.Set("X-Device-ID", credential)
		req.Header.Set("X-Vidi-Enrollment-Generation", gen.String())
		req.Header.Set("Content-Type", mime)
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		if res.Code != expected {
			t.Fatalf("upload status=%d want=%d body=%s", res.Code, expected, res.Body)
		}
	}
	now := time.Now().UTC()
	jpeg, artwork := mediaImage(t, "image/jpeg", 160, 90)
	png, icon := mediaImage(t, "image/png", 48, 48)
	upload(jpeg, artwork, "image/jpeg", token, generation, 425)
	activity := mediaTestInput(now)
	activity.ArtworkSHA256, activity.AppIconSHA256 = &artwork, &icon
	res, _ := submitMediaBatch(t, token, generation, activity)
	if res.Code != 200 {
		t.Fatal(res.Body)
	}
	upload(jpeg, artwork, "image/jpeg", token, uuid.New(), 409)
	upload(jpeg, artwork, "image/jpeg", token, generation, 201)
	upload(jpeg, artwork, "image/jpeg", token, generation, 204)
	upload(png, icon, "image/png", token, generation, 201)

	// Null updates cannot erase known references; new non-null art replaces it.
	activity.ArtworkSHA256, activity.AppIconSHA256 = nil, nil
	submitMediaBatch(t, token, generation, activity)
	var storedArt, storedIcon string
	if err := pool.QueryRow(ctx, `SELECT artwork_sha256, app_icon_sha256 FROM media_activities WHERE device_id=$1`, device).Scan(&storedArt, &storedIcon); err != nil {
		t.Fatal(err)
	}
	if storedArt != artwork || storedIcon != icon {
		t.Fatal("null erased known hashes")
	}
	activity.ArtworkSHA256 = &icon
	submitMediaBatch(t, token, generation, activity)
	if err := pool.QueryRow(ctx, `SELECT artwork_sha256 FROM media_activities WHERE device_id=$1`, device).Scan(&storedArt); err != nil {
		t.Fatal(err)
	}
	if storedArt != icon {
		t.Fatal("artwork was not enriched")
	}

	// Identical bytes on another device need that device's own reference and row.
	other, otherGen := uuid.New(), uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO devices(id, student_id, platform, media_enrollment_generation) VALUES($1,$2,'android',$3)`, other, uuid.New(), otherGen); err != nil {
		t.Fatal(err)
	}
	otherToken := security.GenerateDeviceToken(other.String(), "media-activity-integration-secret")
	upload(png, icon, "image/png", otherToken, otherGen, 425)
	otherActivity := mediaTestInput(now)
	otherActivity.AppIconSHA256 = &icon
	submitMediaBatch(t, otherToken, otherGen, otherActivity)
	upload(png, icon, "image/png", otherToken, otherGen, 201)
	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM media_activity_assets WHERE sha256=$1`, icon).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 2 {
		t.Fatalf("device scoped count=%d", count)
	}

	// One expired activity and one retained activity share the same asset.
	retained := mediaTestInput(now)
	retained.AppIconSHA256 = &icon
	submitMediaBatch(t, token, generation, retained)
	if _, err := pool.Exec(ctx, `UPDATE media_activity_intervals SET started_at=$2, ended_at=$3 WHERE media_activity_id IN (SELECT id FROM media_activities WHERE client_activity_id=$1)`, activity.ClientActivityID, now.Add(-32*24*time.Hour), now.Add(-31*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := CleanupMediaActivities(ctx, now); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM media_activity_assets WHERE device_id=$1`, device).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("retention count=%d, want retained shared icon only", count)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM media_activities WHERE device_id=$1`, device); err != nil {
		t.Fatal(err)
	}
	if err := CleanupMediaActivities(ctx, now); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM media_activity_assets`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("orphan cleanup touched other device: %d", count)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM devices WHERE id=$1`, other); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM media_activity_assets`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatal("device cascade left assets")
	}
}

func TestMediaActivityPostgresAssetCleanupWaitsForReference(t *testing.T) {
	pool, device, token, generation := mediaActivityTestEnv(t)
	ctx := context.Background()
	now := time.Now().UTC()
	activity := mediaTestInput(now)
	submitMediaBatch(t, token, generation, activity)
	body, hash := mediaImage(t, "image/png", 48, 48)
	if _, err := pool.Exec(ctx, `INSERT INTO media_activity_assets
        (device_id, sha256, mime_type, width, height, byte_size, body)
        VALUES ($1,$2,'image/png',48,48,$3,$4)`, device, hash, len(body), body); err != nil {
		t.Fatal(err)
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := lockAndVerifyMediaDevice(ctx, tx, device, generation); err != nil {
		t.Fatal(err)
	}
	// This reference is still invisible to the cleanup's first snapshot.
	if _, err := tx.Exec(ctx, `UPDATE media_activities SET app_icon_sha256=$2 WHERE device_id=$1`, device, hash); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- CleanupMediaActivities(ctx, now) }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		var waiting int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity
            WHERE state='active' AND wait_event_type='Lock'
              AND query LIKE '%UNION SELECT device_id FROM media_activity_assets%'`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("cleanup did not lock the device before checking orphan references")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cleanup did not finish")
	}
	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM media_activity_assets WHERE device_id=$1`, device).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatal("cleanup deleted a concurrently referenced asset")
	}
}
