package statefile

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSaveLoadRoundTripKeepsConfirmationTime(t *testing.T) {
	d := Open(t.TempDir())
	at := time.Now().Add(-time.Hour).Truncate(time.Second)
	if err := Save(d, "policy", map[string]int{"a": 1}, at); err != nil {
		t.Fatal(err)
	}
	data, saved, err := Load[map[string]int](d, "policy")
	if err != nil || data["a"] != 1 || !saved.Equal(at) {
		t.Fatalf("round trip: %v %v %v", data, saved, err)
	}
	info, err := os.Stat(filepath.Join(d.path, "policy.json"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("state file must be private: %v %v", info, err)
	}
}

func TestSaveIsThrottled(t *testing.T) {
	d := Open(t.TempDir())
	at := time.Now()
	_ = Save(d, "auth", 1, at)
	_ = Save(d, "auth", 2, at.Add(time.Second))
	if data, _, _ := Load[int](d, "auth"); data != 1 {
		t.Fatalf("throttled save wrote %d", data)
	}
	_ = Save(d, "auth", 3, at.Add(MinInterval))
	if data, _, _ := Load[int](d, "auth"); data != 3 {
		t.Fatalf("save after interval wrote %d", data)
	}
}

func TestNilDirAndCorruptFiles(t *testing.T) {
	var d *Dir
	if Save(d, "x", 1, time.Now()) != nil {
		t.Fatal("nil dir save must be a no-op")
	}
	if _, _, err := Load[int](d, "x"); err == nil {
		t.Fatal("nil dir load must fail")
	}
	dir := Open(t.TempDir())
	if err := os.WriteFile(filepath.Join(dir.path, "x.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Load[int](dir, "x"); err == nil {
		t.Fatal("corrupt state must fail")
	}
	future := `{"saved_at":"` + time.Now().Add(time.Hour).UTC().Format(time.RFC3339) + `","data":1}`
	if err := os.WriteFile(filepath.Join(dir.path, "x.json"), []byte(future), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Load[int](dir, "x"); err == nil {
		t.Fatal("future timestamp must fail")
	}
}
