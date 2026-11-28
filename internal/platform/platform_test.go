package platform

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// AR-AC-01101: engine writes normalise CRLF to LF, strip a BOM and guarantee a final newline.
func TestAR_AC_01101_WritesNormaliseCRLFStripBOMFinalNewline(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "item.md")
	if err := AtomicWriteText(p, []byte("\xEF\xBB\xBF# Title\r\nline one\r\nline two"), 0o600); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	got := string(data)
	if strings.ContainsRune(got, '\r') || strings.HasPrefix(got, "\xEF\xBB\xBF") {
		t.Fatalf("write kept CR or BOM: %q", got)
	}
	if !strings.HasSuffix(got, "\n") {
		t.Fatalf("write did not guarantee a final newline: %q", got)
	}
	if got != "# Title\nline one\nline two\n" {
		t.Fatalf("unexpected normalised content: %q", got)
	}
}

// AR-AC-00051: atomic write never leaves a partial file and never removes an existing file on
// failure. The failure is forced deterministically: renaming over an existing directory fails after
// the temporary file has been written, so the test observes the post-failure state exactly.
func TestAR_AC_00051_AtomicWriteNeverPartialNeverRemovesOnFailure(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "state.json")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := AtomicWrite(target, []byte("new content"), 0o600); err == nil {
		t.Fatal("renaming over an existing directory must fail")
	}
	if fi, err := os.Stat(target); err != nil || !fi.IsDir() {
		t.Fatalf("the existing target must be untouched, got %v", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("no temporary file may survive a failed write, found %d entries", len(entries))
	}
	// The success path over many sizes is exact, never partial.
	for n := 0; n < 25; n++ {
		content := strings.Repeat("x", n*137)
		p := filepath.Join(dir, "f")
		if err := AtomicWrite(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		data, _ := os.ReadFile(p)
		if string(data) != content {
			t.Fatalf("write %d was partial: %d of %d bytes", n, len(data), len(content))
		}
	}
	entries, _ = os.ReadDir(dir)
	if len(entries) != 2 { // the directory target and "f"
		t.Fatalf("temporary files leaked, found %d entries", len(entries))
	}
}

func TestFaultPointKillsProcessWhenEnvVarSet(t *testing.T) {
	if os.Getenv("AR_FAULT_TEST_CHILD") == "1" {
		Fault("atomic.write", "before") // must kill this child process
		return
	}
	cmd := testCommand(os.Args[0], "-test.run", "TestFaultPointKillsProcessWhenEnvVarSet")
	cmd.Env = append(os.Environ(), "AR_FAULT_TEST_CHILD=1", FaultEnv+"=atomic.write.before")
	err := cmd.Run()
	if err == nil {
		t.Fatal("the fault point must kill the child process")
	}
}
