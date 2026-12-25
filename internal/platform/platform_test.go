package platform

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestAR_AC_01101_WritesNormaliseCRLFStripABOMAndEndWithANewline(t *testing.T) {
	cases := map[string]string{
		"":                 "",
		"a":                "a\n",
		"a\r\nb\r\n":       "a\nb\n",
		"\xEF\xBB\xBFx\ry": "x\ny\n",
		"line\n":           "line\n",
	}
	for in, want := range cases {
		if got := string(Normalise([]byte(in))); got != want {
			t.Errorf("Normalise(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestAR_AC_00051_AtomicWriteNeverLeavesAPartialFileAndKeepsTheOldOneOnFailure(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "sub dir", "ünïcode.txt")
	if err := WriteText(p, []byte("one")); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); string(b) != "one\n" {
		t.Fatalf("content %q", b)
	}
	if err := WriteFile(p, []byte("two"), 0o644); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		// A write into a read-only directory fails and leaves the existing file untouched.
		ro := filepath.Join(dir, "ro")
		_ = os.MkdirAll(ro, 0o755)
		target := filepath.Join(ro, "f")
		_ = os.WriteFile(target, []byte("keep"), 0o644)
		_ = os.Chmod(ro, 0o555)
		defer func() { _ = os.Chmod(ro, 0o755) }()
		if os.Geteuid() != 0 {
			if err := WriteFile(target, []byte("new"), 0o644); err == nil {
				t.Fatal("expected a failure in a read-only directory")
			}
			if b, _ := os.ReadFile(target); string(b) != "keep" {
				t.Fatal("the existing file changed")
			}
		}
	}
	entries, _ := os.ReadDir(filepath.Dir(p))
	for _, e := range entries {
		if strings.Contains(e.Name(), ".tmp-") {
			t.Fatalf("temporary file left behind: %s", e.Name())
		}
	}
}

func TestCreateExclusiveAppendRemoveMove(t *testing.T) {
	dir := t.TempDir()
	lock := filepath.Join(dir, "lock")
	if err := CreateExclusive(lock, []byte("me")); err != nil {
		t.Fatal(err)
	}
	if err := CreateExclusive(lock, []byte("you")); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("second create: %v", err)
	}
	if err := Remove(lock); err != nil || Exists(lock) {
		t.Fatal("remove")
	}
	if err := Remove(lock); err != nil {
		t.Fatal("removing a missing file is not an error")
	}
	log := filepath.Join(dir, "a", "log")
	_ = AppendSync(log, []byte("x\n"))
	_ = AppendSync(log, []byte("y\n"))
	if b, _ := os.ReadFile(log); string(b) != "x\ny\n" {
		t.Fatalf("append %q", b)
	}
	if err := TruncateTo(log, 2); err != nil {
		t.Fatal(err)
	}
	if err := Move(log, filepath.Join(dir, "b", "log")); err != nil || !Exists(filepath.Join(dir, "b", "log")) {
		t.Fatal("move", err)
	}
	if !IsDir(dir) || IsDir(filepath.Join(dir, "b", "log")) {
		t.Fatal("IsDir")
	}
	if _, err := ReadFile(filepath.Join(dir, "b", "log"), 1); err == nil {
		t.Fatal("limit not enforced")
	}
	if es, err := ListDir(filepath.Join(dir, "missing")); err != nil || es != nil {
		t.Fatal("ListDir of a missing directory")
	}
}

func TestWithinAndRel(t *testing.T) {
	base := t.TempDir()
	if !Within(base, filepath.Join(base, "x", "y")) || !Within(base, base) {
		t.Fatal("inside")
	}
	if Within(base, filepath.Dir(base)) || Within(base, filepath.Join(base, "..", "other")) {
		t.Fatal("outside")
	}
	if r, _ := Rel(base, filepath.Join(base, "a", "b")); r != "a/b" {
		t.Fatal(r)
	}
}

func TestRunCapturesOutputExitCodeAndTimeout(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh not available")
	}
	r, err := Run(Cmd{Args: ShellArgs("echo out; echo err >&2; exit 3"), Extra: []string{"X=1"}})
	if err != nil {
		t.Fatal(err)
	}
	if r.ExitCode != 3 || strings.TrimSpace(string(r.Stdout)) != "out" || strings.TrimSpace(string(r.Stderr)) != "err" {
		t.Fatalf("%+v", r)
	}
	var buf bytes.Buffer
	r, err = Run(Cmd{Args: ShellArgs("printf %s \"$X\""), Extra: []string{"X=hello"}, Stdout: &buf})
	if err != nil || buf.String() != "hello" || r.ExitCode != 0 {
		t.Fatalf("env/stdout: %q %v", buf.String(), err)
	}
	start := time.Now()
	r, err = Run(Cmd{Args: ShellArgs("sleep 60 & sleep 60; wait"), Timeout: 200 * time.Millisecond})
	if err != nil || !r.TimedOut {
		t.Fatalf("timeout not reported: %+v %v", r, err)
	}
	if time.Since(start) > 45*time.Second {
		t.Fatal("the process tree was not terminated")
	}
	if _, err := Run(Cmd{Args: []string{"definitely-not-a-program-xyz"}}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing program: %v", err)
	}
	if _, err := Run(Cmd{}); err == nil {
		t.Fatal("empty command must fail")
	}
}

func TestUserDirOverrideAndPrivateKeys(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(HomeEnv, dir)
	got, err := UserDir()
	if err != nil || got != dir {
		t.Fatal(got, err)
	}
	pinned := t.TempDir()
	t.Setenv(PinnedHomeEnv, pinned) // what a hook shim fixes comes before the variable of one command
	if got, err := UserDir(); err != nil || got != pinned {
		t.Fatal(got, err)
	}
	t.Setenv(PinnedHomeEnv, filepath.Join(pinned, "gone"))
	if got, err := UserDir(); err != nil || got != dir {
		t.Fatal("a pinned folder that is not there is passed over", got, err)
	}
	key := filepath.Join(dir, "keys", "k")
	if err := WritePrivate(key, []byte("secret")); err != nil {
		t.Fatal(err)
	}
	if err := CheckPrivate(key); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		_ = os.Chmod(key, 0o644)
		if err := CheckPrivate(key); err == nil {
			t.Fatal("a world-readable key must be refused")
		}
	}
	if UserName() == "" || Hostname() == "" || PID() <= 0 {
		t.Fatal("identity facts")
	}
}

func TestProcessAlive(t *testing.T) {
	if !ProcessAlive(os.Getpid()) {
		t.Fatal("own process must be alive")
	}
	if ProcessAlive(0) || ProcessAlive(-5) {
		t.Fatal("invalid pids are not alive")
	}
}

func TestFaultInjection(t *testing.T) {
	if os.Getenv("FAULT_CHILD") == "1" {
		Fault("write.before")
		Fault("write.before")
		os.Exit(0)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestFaultInjection$")
	cmd.Env = append(os.Environ(), "FAULT_CHILD=1", FaultEnv+"=write.before#2")
	err := cmd.Run()
	var ee *exec.ExitError
	if !errors.As(err, &ee) || ee.ExitCode() != faultExit {
		t.Fatalf("expected exit %d at the second hit, got %v", faultExit, err)
	}
	Fault("write.before") // not selected in this process: no effect
	if len(FaultPoints) == 0 {
		t.Fatal("fault points must be listed")
	}
}

func TestReadLine(t *testing.T) {
	l, err := ReadLine(strings.NewReader("abc\r\nnext"))
	if err != nil || l != "abc" {
		t.Fatal(l, err)
	}
	if _, err := ReadLine(strings.NewReader("")); err == nil {
		t.Fatal("EOF expected")
	}
}
