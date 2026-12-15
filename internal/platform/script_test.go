package platform

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// A "#!" script named by its path runs on every system: by itself on Unix, through Git's sh on Windows, where only
// programs with a known extension start. A file that is no script, or a script named without a path, is not found.
func TestAScriptNamedByItsPathRunsEverywhere(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "gh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nread line\necho \"$1 $line\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	res, err := Run(Cmd{Args: []string{script, "pr"}, Stdin: strings.NewReader("create\n"), Timeout: time.Minute})
	if err != nil || res.ExitCode != 0 || strings.TrimSpace(string(res.Stdout)) != "pr create" {
		t.Fatalf("the script: %v exit %d %q %q", err, res.ExitCode, res.Stdout, res.Stderr)
	}
	plain := filepath.Join(dir, "notes")
	if err := os.WriteFile(plain, []byte("echo no\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(Cmd{Args: []string{plain}, Timeout: time.Minute}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a file that is no program: %v", err)
	}
	if _, err := Run(Cmd{Args: []string{"agentready-no-such-script-" + filepath.Base(dir)}, Timeout: time.Minute}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a missing program: %v", err)
	}
	if isScript("gh") || isScript(dir) || !isScript(script) {
		t.Fatal("only a file named by its path that starts with #! is a script")
	}
}

// Where the system cannot start a script itself, the script runs as the shell's first argument with its own after it.
// This is how Windows runs one; here a script without its executable bit stands in for that.
func TestAScriptTheSystemCannotStartRunsThroughTheShell(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh on this system")
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "gh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nprintf '%s|' \"$0\" \"$@\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	saved := shellForScript
	defer func() { shellForScript = saved }()
	shellForScript = func(p string) string {
		if isScript(p) {
			return sh
		}
		return ""
	}
	if _, err := exec.LookPath(script); err == nil {
		t.Skip("this system starts the script by itself")
	}
	res, err := Run(Cmd{Args: []string{script, "pr", "a b"}, Timeout: time.Minute})
	if err != nil || res.ExitCode != 0 || string(res.Stdout) != filepath.ToSlash(script)+"|pr|a b|" {
		t.Fatalf("through the shell: %v exit %d %q %q", err, res.ExitCode, res.Stdout, res.Stderr)
	}
}

// A working folder longer than Windows allows is named as the reason a program cannot start there; elsewhere the
// program simply runs.
func TestAWorkingFolderTooLongForWindowsIsExplained(t *testing.T) {
	dir := t.TempDir()
	for i := 0; len(dir) <= 300; i++ {
		dir = filepath.Join(dir, "a-folder-with-a-long-name")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	res, err := Run(Cmd{Args: []string{"git", "version"}, Dir: dir, Timeout: time.Minute})
	if runtime.GOOS != "windows" {
		if err != nil || res.ExitCode != 0 {
			t.Fatalf("git in a long folder: %v %d %s", err, res.ExitCode, res.Stderr)
		}
		return
	}
	if err == nil || !strings.Contains(err.Error(), "at most 258 characters") || !strings.Contains(err.Error(), "shorter path") {
		t.Fatalf("the reason must name the folder's length: %v", err)
	}
}
