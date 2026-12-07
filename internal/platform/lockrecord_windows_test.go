//go:build windows

package platform

import (
	"os"
	"path/filepath"
	"testing"
)

// Release leaves a record that another holder protects. The holder's side is closed here — the
// protection of its own record has ended — and another record that reads alike lies at the path,
// kept open by its holder: the system refuses the removal, and that is not an error.
func TestReleaseLeavesARecordThatAnotherHolderProtects(t *testing.T) {
	dir := t.TempDir()
	path, moved := filepath.Join(dir, "lock"), filepath.Join(dir, "moved")
	record, err := PublishLockRecord(path, []byte("mine"))
	if err != nil {
		t.Fatal(err)
	}
	if err := record.file.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	other, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Close() }()

	if err := record.Release(); err != nil {
		t.Fatalf("a record another holder protects is not this holder's to remove, and no error: %v", err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "mine" {
		t.Fatalf("the record that took the place must stay, %q %v", data, err)
	}
}
