// Package statefile keeps Relay's last known good snapshots on local disk so
// a restart can keep serving devices while the database is unreachable, for
// example when Relay runs on its own host and the main server is down.
package statefile

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// MinInterval throttles rewrites; snapshots refresh every 15-60 seconds.
const MinInterval = time.Minute

type envelope[T any] struct {
	SavedAt time.Time `json:"saved_at"`
	Data    T         `json:"data"`
}

// Dir is safe for concurrent use. A nil Dir saves nothing and loads nothing.
type Dir struct {
	path string
	mu   sync.Mutex
	last map[string]time.Time
}

func Open(path string) *Dir {
	if path == "" {
		return nil
	}
	return &Dir{path: path, last: map[string]time.Time{}}
}

// Save atomically replaces name with data, at most once per MinInterval.
// at is when data was last confirmed by the backend, not the write time.
func Save[T any](d *Dir, name string, data T, at time.Time) error {
	if d == nil {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if previous, ok := d.last[name]; ok && at.Sub(previous) < MinInterval {
		return nil
	}
	encoded, err := json.Marshal(envelope[T]{SavedAt: at.UTC(), Data: data})
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(d.path, "."+name+"-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err = tmp.Write(encoded); err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), filepath.Join(d.path, name+".json"))
	}
	if err == nil {
		d.last[name] = at
	}
	return err
}

// Load returns the saved data and when the backend last confirmed it.
func Load[T any](d *Dir, name string) (T, time.Time, error) {
	var zero T
	if d == nil {
		return zero, time.Time{}, errors.New("relay state directory not configured")
	}
	encoded, err := os.ReadFile(filepath.Join(d.path, name+".json"))
	if err != nil {
		return zero, time.Time{}, err
	}
	var saved envelope[T]
	if err := json.Unmarshal(encoded, &saved); err != nil {
		return zero, time.Time{}, err
	}
	if saved.SavedAt.IsZero() || saved.SavedAt.After(time.Now().Add(time.Minute)) {
		return zero, time.Time{}, errors.New("relay state timestamp invalid")
	}
	return saved.Data, saved.SavedAt, nil
}
