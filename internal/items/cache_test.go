package items

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

// TestTheCacheReturnsWhatLoadReturns: a Set read back from the cache equals a fresh Load, also as JSON (an empty
// list stays a list), and any change to an item file is seen.
func TestTheCacheReturnsWhatLoadReturns(t *testing.T) {
	dir := fixture(t, nil)
	cache := filepath.Join(t.TempDir(), "items.gob")
	later := time.Now().Add(time.Hour)
	fresh, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := LoadCached(dir, cache, later); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(cache); err != nil {
		t.Fatalf("the cache is written: %v", err)
	}
	got, err := LoadCached(dir, cache, later)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := json.Marshal(fresh)
	b, _ := json.Marshal(got)
	if string(a) != string(b) {
		t.Fatalf("the cached set differs as JSON:\n%s\n%s", a, b)
	}
	if !reflect.DeepEqual(fresh.Tasks, got.Tasks) || !reflect.DeepEqual(fresh.Diags, got.Diags) || !reflect.DeepEqual(fresh.Defined, got.Defined) {
		t.Fatal("the cached set differs")
	}
	// A change to one file, even of the same size, is seen.
	var task string
	for f, id := range fresh.Files {
		if fresh.Tasks[id] != nil {
			task = f
			break
		}
	}
	p := filepath.Join(dir, filepath.FromSlash(task))
	text, _ := os.ReadFile(p)
	changed := []byte(string(text))
	for i := range changed {
		if changed[i] == '"' && i+1 < len(changed) && changed[i+1] >= 'A' && changed[i+1] <= 'Z' {
			changed[i+1] = 'Q'
			break
		}
	}
	if err := os.WriteFile(p, changed, 0o644); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(time.Minute)
	_ = os.Chtimes(p, future, future)
	got, _ = LoadCached(dir, cache, later.Add(time.Hour))
	again, _ := Load(dir)
	a, _ = json.Marshal(again)
	b, _ = json.Marshal(got)
	if string(a) != string(b) {
		t.Fatal("a changed file is read again")
	}
	// A recent change is not cached, so a second change in the same clock tick cannot hide.
	before, _ := os.Stat(cache)
	if err := os.WriteFile(p, text, 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(p, future, future.Add(time.Second))
	if _, err := LoadCached(dir, cache, future); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.Stat(cache); !after.ModTime().Equal(before.ModTime()) {
		t.Fatal("the cache is not written while a file is newer than the racy window")
	}
}
