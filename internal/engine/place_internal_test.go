package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestNotAProject(t *testing.T) {
	home := t.TempDir()
	env := func(k string) string {
		switch k {
		case "HOME", "USERPROFILE":
			return home
		case "SystemRoot":
			return os.Getenv("SystemRoot")
		}
		return ""
	}
	root := filepath.VolumeName(home) + string(filepath.Separator)
	for dir, want := range map[string]string{root: "the top of a drive", home: "your home folder", filepath.Dir(home): "a folder that holds home folders",
		filepath.Join(home, "code"): "", filepath.Join(home, "code", "Desktop"): "", filepath.Join(filepath.Dir(home), "project"): ""} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if got, _ := notAProject(dir, env); got != want {
			t.Errorf("%s: %q, want %q", dir, got, want)
		}
	}
	if w := os.Getenv("SystemRoot"); w != "" {
		if got, _ := notAProject(filepath.Join(w, "System32"), env); got != "a folder of Windows" {
			t.Errorf("System32: %q", got)
		}
	}
	if got, _ := notAProject(home, func(string) string { return "" }); got != "" {
		t.Errorf("without a home folder: %q", got)
	}
}

// With sudo the home folder is the administrator's, and the person's own is still no project.
func TestNotAProjectWithSudo(t *testing.T) {
	person, root := t.TempDir(), t.TempDir()
	was := AdminOf
	t.Cleanup(func() { AdminOf = was })
	AdminOf = func(string, func(string) string) (string, string) { return "sam", person }
	env := func(k string) string {
		if k == "HOME" || k == "USERPROFILE" {
			return root
		}
		return ""
	}
	if err := os.Mkdir(filepath.Join(person, "Documents"), 0o755); err != nil {
		t.Fatal(err)
	}
	for dir, want := range map[string]place{root: homePlace, person: homePlace, filepath.Join(person, "Documents"): personalPlace} {
		if _, got := notAProject(dir, env); got != want && runtime.GOOS != "windows" {
			t.Errorf("%s: %d, want %d", dir, got, want)
		}
	}
}

// Linux on Windows sees the drives below /mnt, and a window that Windows opens for it starts in the person's folder there.
func TestWindowsDrive(t *testing.T) {
	for dir, want := range map[string]string{"/mnt/c": "true ", "/mnt/c/Users/sam": "true Users/sam", "/mnt/c/Users/sam/code": "true Users/sam/code",
		"/mnt/data/Users/sam": "false ", "/mnt": "false ", "/c/Users/sam": "false ", "/srv/mnt/c/Users": "false "} {
		yes, below := windowsDrive(dir)
		if got := fmt.Sprint(yes, " ", strings.Join(below, "/")); got != want {
			t.Errorf("%s: %q, want %q", dir, got, want)
		}
	}
}
