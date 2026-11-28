package platform

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestRunPassesEnvironmentAndReportsFailures(t *testing.T) {
	if runtime.GOOS == "windows" {
		out, err := Run("", []string{"AR_TEST_VAR=hello"}, "cmd", "/c", "echo", "%AR_TEST_VAR%")
		if err != nil || !strings.Contains(out, "hello") {
			t.Fatalf("run must pass the environment, got %q %v", out, err)
		}
	} else {
		out, err := Run("", []string{"AR_TEST_VAR=hello"}, "sh", "-c", "echo $AR_TEST_VAR")
		if err != nil || !strings.Contains(out, "hello") {
			t.Fatalf("run must pass the environment, got %q %v", out, err)
		}
	}
	if _, err := Run(t.TempDir(), nil, "git", "status"); err == nil {
		t.Fatal("a failing child must be reported as an error")
	}
	if _, err := Run(filepath.Join(t.TempDir(), "missing"), nil, "git", "status"); err == nil {
		t.Fatal("an unusable working directory must be reported as an error")
	}
}

func TestProcessAliveRejectsNonPositivePids(t *testing.T) {
	if ProcessAlive(0) || ProcessAlive(-1) {
		t.Fatal("non-positive pids are not alive")
	}
}

func TestIsSharingViolationOnNil(t *testing.T) {
	if isSharingViolation(nil) {
		t.Fatal("nil is not a sharing violation")
	}
}

func TestAtomicWriteFailsWhenTheParentIsAFile(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := AtomicWrite(filepath.Join(blocker, "f"), []byte("data"), 0o600); err == nil {
		t.Fatal("an unusable parent must fail the write")
	}
}

func TestMkdirAllUserCreatesNestedDirectories(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "a", "b", "c")
	if err := MkdirAllUser(dir); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		t.Fatalf("the directory must exist, %v", err)
	}
}
