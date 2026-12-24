//go:build unix

package cli_test

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/afterleads/agentready/internal/testkit"
)

// TestChecksAndScansSkipALinkToANamedPipe: the working tree lists a symbolic link to a named pipe (or a device);
// reading through it would block for ever, so the checks and the secret scan pass over it.
func TestChecksAndScansSkipALinkToANamedPipe(t *testing.T) {
	r, dir := verifyProject(t)
	fifo := filepath.Join(t.TempDir(), "pipe")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skip("no named pipes: ", err)
	}
	if err := os.Symlink(fifo, filepath.Join(dir, "pipe.txt")); err != nil {
		t.Fatal(err)
	}
	// Should a read block, open the pipe for writing and close it, so that the reader sees its end.
	t.Cleanup(func() {
		if f, err := os.OpenFile(fifo, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
			_ = f.Close()
		}
	})
	for _, args := range [][]string{{"check"}, {"secrets", "scan", "--project"}} {
		done := make(chan testkit.Result, 1)
		go func() { done <- r.Run(args...) }()
		select {
		case res := <-done:
			if res.Code != 0 {
				t.Fatalf("%v: %d %s %s", args, res.Code, res.Stdout, res.Stderr)
			}
		case <-time.After(60 * time.Second):
			t.Fatalf("%v blocked on the link to a named pipe", args)
		}
	}
}
