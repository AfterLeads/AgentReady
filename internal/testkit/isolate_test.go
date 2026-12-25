package testkit_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/testkit"
)

// In an isolated test git starts no upkeep of its own after a commit: on Linux and macOS that is a background process,
// which could still write into the test's folder while the cleanup deletes it.
func TestIsolateKeepsGitFromTidyingUpInTheBackground(t *testing.T) {
	home := testkit.Isolate(t)
	dir := testkit.ExistingProject(t)
	trace := filepath.Join(home, "trace.txt")
	t.Setenv("GIT_TRACE", trace)
	started := func(args ...string) bool {
		t.Helper()
		_ = os.Remove(trace)
		testkit.Git(t, dir, append(args, "commit", "-q", "--allow-empty", "-m", "chore: again")...)
		b, err := os.ReadFile(trace)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Contains(string(b), "maintenance run")
	}
	if started() {
		t.Fatal("git started its own upkeep after a commit")
	}
	// Switched on for one commit, in the foreground, it is there: the trace does show it.
	if !started("-c", "maintenance.auto=true", "-c", "maintenance.autoDetach=false", "-c", "gc.autoDetach=false") {
		t.Fatal("the trace does not show git's upkeep, so this test proves nothing")
	}
}
