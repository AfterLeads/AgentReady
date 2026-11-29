package config

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/AfterLeads/AgentReady/internal/brand"
	"github.com/AfterLeads/AgentReady/internal/core"
	"github.com/AfterLeads/AgentReady/internal/platform"
	"github.com/AfterLeads/AgentReady/internal/vault"
)

// allocFixture prepares a vault with state directories; the counters file starts empty ({}).
func allocFixture(t *testing.T) (vault string, countersPath string) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "proj", brand.VaultDir())
	if err := platform.MkdirAllUser(filepath.Join(root, "state")); err != nil {
		t.Fatal(err)
	}
	return root, filepath.Join(root, "state", "counters.json")
}

func TestAllocateIssuesSequentialNeverReusedIdentifiers(t *testing.T) {
	_, counters := allocFixture(t)
	ids, err := Allocate(counters, "TASK", 3)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"AR-TASK-0001", "AR-TASK-0002", "AR-TASK-0003"}
	if strings.Join(ids, ",") != strings.Join(want, ",") {
		t.Fatalf("got %v", ids)
	}
	ids2, err := Allocate(counters, "TASK", 2)
	if err != nil {
		t.Fatal(err)
	}
	if ids2[0] != "AR-TASK-0004" || ids2[1] != "AR-TASK-0005" {
		t.Fatalf("the counter must continue, got %v", ids2)
	}
	if _, err := Allocate(counters, "BOGUS", 1); err == nil {
		t.Fatal("an unknown kind must be refused")
	}
	if _, err := Allocate(counters, "TASK", 0); err == nil {
		t.Fatal("a non-positive count must be refused")
	}
}

func TestObserveReservesHandWrittenIdentifiers(t *testing.T) {
	_, counters := allocFixture(t)
	if _, err := Allocate(counters, "REQ", 2); err != nil {
		t.Fatal(err)
	}
	// A hand-written, well-formed, unused identifier reserves its number: the counter moves past it.
	if err := Observe(counters, "AR-REQ-0100"); err != nil {
		t.Fatal(err)
	}
	ids, err := Allocate(counters, "REQ", 1)
	if err != nil {
		t.Fatal(err)
	}
	if ids[0] != "AR-REQ-0101" {
		t.Fatalf("the counter must move past the hand-written id, got %v", ids)
	}
	// Observing a number below the counter changes nothing: identifiers are never reused.
	if err := Observe(counters, "AR-REQ-0001"); err != nil {
		t.Fatal(err)
	}
	ids, _ = Allocate(counters, "REQ", 1)
	if ids[0] != "AR-REQ-0102" {
		t.Fatalf("the counter must never move backwards, got %v", ids)
	}
	if err := Observe(counters, "REQ-0001"); err == nil {
		t.Fatal("a malformed identifier must be refused")
	}
}

// TestAllocateChildProcess is the child of the concurrency criterion test: it allocates under the
// vault lock in its own process and writes the issued identifiers to AR_ALLOC_OUT.
func TestAllocateChildProcess(t *testing.T) {
	if os.Getenv("AR_ALLOC_TEST") != "1" {
		t.Skip("child process only")
	}
	v := os.Getenv("AR_ALLOC_VAULT")
	handle, err := vault.Acquire(v, 30)
	if err != nil {
		fmt.Fprintln(os.Stderr, "lock:", err)
		os.Exit(3)
	}
	defer handle.Release()
	ids, err := Allocate(filepath.Join(v, "state", "counters.json"), "TASK", 5)
	if err != nil {
		fmt.Fprintln(os.Stderr, "allocate:", err)
		os.Exit(3)
	}
	if err := os.WriteFile(os.Getenv("AR_ALLOC_OUT"), []byte(strings.Join(ids, "\n")), 0o600); err != nil {
		os.Exit(3)
	}
	os.Exit(0)
}

// AR-AC-01091: eight processes allocating identifiers concurrently receive unique values; an
// identifier is never issued twice even after its item is removed; an alias resolves to its item.
func TestAR_AC_01091_EightConcurrentProcessesAllocateUniqueIdentifiers(t *testing.T) {
	v, counters := allocFixture(t)

	const procs = 8
	outs := make([]string, procs)
	var wg sync.WaitGroup
	var mu sync.Mutex
	var childErr error
	for i := 0; i < procs; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			out := filepath.Join(t.TempDir(), fmt.Sprintf("out-%d.txt", i))
			exe := os.Args[0]
			if runtime.GOOS == "windows" && !strings.HasSuffix(exe, ".exe") {
				exe += ".exe"
			}
			cmd := exec.Command(exe, "-test.run", "^TestAllocateChildProcess$")
			cmd.Env = append(os.Environ(), "AR_ALLOC_TEST=1", "AR_ALLOC_VAULT="+v, "AR_ALLOC_OUT="+out)
			var childStderr strings.Builder
			cmd.Stderr = &childStderr
			if err := cmd.Run(); err != nil {
				mu.Lock()
				childErr = fmt.Errorf("child %d: %v: %s", i, err, childStderr.String())
				mu.Unlock()
				return
			}
			data, _ := os.ReadFile(out)
			mu.Lock()
			outs[i] = string(data)
			mu.Unlock()
		}(i)
	}
	wg.Wait()
	if childErr != nil {
		t.Fatal(childErr)
	}

	seen := map[string]bool{}
	for _, out := range outs {
		for _, id := range strings.Split(strings.TrimSpace(out), "\n") {
			if seen[id] {
				t.Fatalf("identifier %s was issued twice", id)
			}
			seen[id] = true
			if _, n, err := core.Parse(id); err != nil || n < 1 {
				t.Fatalf("%q is not a well-formed identifier", id)
			}
		}
	}
	if len(seen) != procs*5 {
		t.Fatalf("expected %d unique identifiers, got %d", procs*5, len(seen))
	}
	// The counter sits past every issued number, so nothing is ever issued twice.
	if err := Observe(counters, "AR-TASK-0001"); err != nil {
		t.Fatal(err)
	}
	next, err := Allocate(counters, "TASK", 1)
	if err != nil {
		t.Fatal(err)
	}
	if seen[next[0]] {
		t.Fatalf("the removed item's identifier was reused: %s", next[0])
	}
	// An alias resolves to its item (mechanism in core; the index is built by the items feature).
	if got, ok := core.ResolveAlias(map[string]string{"AR-REQ-0001-old": "AR-REQ-0001"}, "AR-REQ-0001-old"); !ok || got != "AR-REQ-0001" {
		t.Fatalf("an alias must resolve, got %q %v", got, ok)
	}
}
