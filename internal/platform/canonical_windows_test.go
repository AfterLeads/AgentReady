package platform

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// TestCanonicalExpandsWindowsShortNames: %TEMP% and a process's working directory may name a folder in short 8.3
// names (C:\Users\RUNNER~1) while git names it in long ones. Both spellings have the same canonical form, and Within
// treats them as the same folder.
func TestCanonicalExpandsWindowsShortNames(t *testing.T) {
	long := filepath.Join(t.TempDir(), "a folder with a long name", "proj")
	if err := os.MkdirAll(long, 0o755); err != nil {
		t.Fatal(err)
	}
	short := shortName(t, long)
	if strings.EqualFold(short, long) {
		t.Skip("this volume makes no short names")
	}
	if got, want := Canonical(short), Canonical(long); got != want {
		t.Fatalf("short name %s: %s, want %s", short, got, want)
	}
	if !Within(long, filepath.Join(short, ".agentready", "config.yaml")) || !Within(short, filepath.Join(long, "new.txt")) {
		t.Fatalf("%s and %s are the same folder", short, long)
	}
	if !Within(strings.ToUpper(long), filepath.Join(long, "x")) {
		t.Fatal("a different case names the same folder")
	}
}

func shortName(t *testing.T, p string) string {
	t.Helper()
	in, err := windows.UTF16PtrFromString(p)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n, err := windows.GetShortPathName(in, &buf[0], uint32(len(buf)))
	if err != nil || n == 0 {
		t.Fatalf("GetShortPathName %s: %v", p, err)
	}
	return windows.UTF16ToString(buf[:n])
}

// TestCanonicalLeavesANetworkShareAsWritten: a path on a network share is not resolved, so that a guard decision
// never waits on a server; it comes back cleaned and at once.
func TestCanonicalLeavesANetworkShareAsWritten(t *testing.T) {
	took := time.Hour
	for _, host := range []string{"one", "two", "three"} { // a server's name is looked up anew each time; a busy machine is not what this measures
		share := `\\agentready-no-such-host-` + host + `.invalid\share\`
		start := time.Now()
		if got := Canonical(share + `dir\..\x.txt`); got != share+"x.txt" {
			t.Fatalf("network share: %s", got)
		}
		took = min(took, time.Since(start))
	}
	if took > time.Second {
		t.Fatalf("Canonical took %v on a network path; it must not reach the network", took)
	}
}
