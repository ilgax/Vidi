package api

import (
	"testing"
	"time"
)

func TestNormalizeDesiredLockPreservesActiveContentAndRevision(t *testing.T) {
	now := time.Date(2026, time.July, 31, 12, 0, 0, 0, time.FixedZone("local", 3*60*60))
	until := now.Add(10 * time.Minute)
	message := "Focus time"
	imageURL := "https://example.invalid/lock.png"

	got := normalizeDesiredLock(now, &until, &message, &imageURL, 8)

	if got.Revision != 8 {
		t.Fatalf("revision = %d, want 8", got.Revision)
	}
	if got.LockedUntil == nil || !got.LockedUntil.Equal(until) {
		t.Fatalf("locked_until = %v, want %v", got.LockedUntil, until)
	}
	if got.LockedUntil.Location() != time.UTC {
		t.Fatalf("locked_until location = %v, want UTC", got.LockedUntil.Location())
	}
	if got.Message == nil || *got.Message != message {
		t.Fatalf("message = %v, want %q", got.Message, message)
	}
	if got.ImageURL == nil || *got.ImageURL != imageURL {
		t.Fatalf("image_url = %v, want %q", got.ImageURL, imageURL)
	}
}

func TestNormalizeDesiredLockExpiresContentWithoutReducingRevision(t *testing.T) {
	now := time.Date(2026, time.July, 31, 9, 0, 0, 0, time.UTC)
	expired := now.Add(-time.Second)
	message := "Expired"
	imageURL := "https://example.invalid/expired.png"

	got := normalizeDesiredLock(now, &expired, &message, &imageURL, 13)

	if got.Revision != 13 {
		t.Fatalf("revision = %d, want 13", got.Revision)
	}
	if got.LockedUntil != nil || got.Message != nil || got.ImageURL != nil {
		t.Fatalf("expired lock content was not normalized away: %#v", got)
	}
}
