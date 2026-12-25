// Package perf measures the performance budgets on a release build: start-up, the hook that git runs on every change of
// a ref, and status and next on a generated large vault. Timings are medians, so one slow run does not decide. The tests run only through
// "go run ./tools/dev bench" (AGENTREADY_PERF=1), on their own, because timings taken while the rest of the suite
// runs in parallel say nothing.
package perf

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/afterleads/agentready/internal/testkit"
)

// slack scales the budgets on machines known to be slower than the reference (AGENTREADY_PERF_SLACK, a factor, for
// shared CI runners); it is 1 unless set.
func slack(t *testing.T) float64 {
	if v := os.Getenv("AGENTREADY_PERF_SLACK"); v != "" {
		f, err := strconv.ParseFloat(v, 64)
		if err != nil || f < 1 {
			t.Fatalf("AGENTREADY_PERF_SLACK must be a factor of 1 or more: %q", v)
		}
		return f
	}
	return 1
}

func releaseBinary(t *testing.T) string {
	t.Helper()
	if os.Getenv("AGENTREADY_PERF") != "1" {
		t.Skip("performance budgets run with go run ./tools/dev bench")
	}
	gobin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("the go command is not available")
	}
	bin := filepath.Join(t.TempDir(), "agentready")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	cmd := exec.Command(gobin, "build", "-trimpath", "-ldflags", "-s -w", "-o", bin, "./cmd/agentready")
	cmd.Dir = filepath.Join("..", "..")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	return bin
}

// median runs the command n times after one warm-up run, each time with stdin, and returns the median wall time.
func median(t *testing.T, n int, dir string, env []string, stdin, bin string, args ...string) time.Duration {
	t.Helper()
	runOnce := func() time.Duration {
		cmd := exec.Command(bin, args...)
		cmd.Dir, cmd.Env, cmd.Stdin = dir, env, strings.NewReader(stdin)
		start := time.Now()
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
		return time.Since(start)
	}
	runOnce()
	ds := make([]time.Duration, n)
	for i := range ds {
		ds[i] = runOnce()
	}
	sort.Slice(ds, func(i, j int) bool { return ds[i] < ds[j] })
	return ds[n/2]
}

func budget(t *testing.T, d time.Duration) time.Duration {
	return time.Duration(float64(d) * slack(t))
}

// TestAR_AC_00011_StartupIsWithinBudget: the median of 50 runs of version on a release build is at most 30 ms on
// Linux and macOS and 60 ms on Windows.
func TestAR_AC_00011_StartupIsWithinBudget(t *testing.T) {
	bin := releaseBinary(t)
	limit := 30 * time.Millisecond
	if runtime.GOOS == "windows" {
		limit = 60 * time.Millisecond
	}
	limit = budget(t, limit)
	got := median(t, 50, t.TempDir(), os.Environ(), "", bin, "version")
	t.Logf("version: median %s (budget %s)", got.Round(time.Microsecond), limit)
	if got > limit {
		t.Fatalf("start-up %s is over the budget of %s", got, limit)
	}
}

// TestAR_AC_00021_TheReferenceTransactionFastPathIsQuick (AR-NFR-0002): git runs the hook on every change of a ref, and
// for one that no rule protects it takes at most 100 ms on Linux and macOS and 200 ms on Windows, where starting a
// process costs more; the start of the process is included.
func TestAR_AC_00021_TheReferenceTransactionFastPathIsQuick(t *testing.T) {
	bin := releaseBinary(t)
	testkit.Isolate(t)
	dir := testkit.ExistingProject(t)
	(&testkit.Runner{Dir: dir}).Must(t, "init")
	limit := 100 * time.Millisecond
	if runtime.GOOS == "windows" {
		limit = 200 * time.Millisecond
	}
	limit = budget(t, limit)
	in := strings.Repeat("0", 40) + " " + strings.Repeat("a", 40) + " ORIG_HEAD\n"
	got := median(t, 50, dir, os.Environ(), in, bin, "hook", "reference-transaction", "prepared")
	t.Logf("hook reference-transaction: median %s (budget %s)", got.Round(time.Microsecond), limit)
	if got > limit {
		t.Fatalf("the fast path %s is over the budget of %s", got, limit)
	}
}

// TestAR_AC_00031_StatusAndNextAreWithinBudgetOnALargeVault: on a vault of 10,000 items and 100,000 events, warm
// status and next take at most 500 ms each.
func TestAR_AC_00031_StatusAndNextAreWithinBudgetOnALargeVault(t *testing.T) {
	bin := releaseBinary(t)
	testkit.Isolate(t)
	dir := testkit.LargeVault(t, testkit.LargeVaultBudget)
	limit := budget(t, 500*time.Millisecond)
	for _, args := range [][]string{{"status"}, {"next"}} {
		got := median(t, 7, dir, os.Environ(), "", bin, args...)
		t.Logf("%v: median %s (budget %s)", args, got.Round(time.Millisecond), limit)
		if got > limit {
			t.Errorf("%v takes %s, over the budget of %s", args, got, limit)
		}
	}
}
