//go:build windows

package platform

import (
	"strings"
	"testing"
)

// TestCmdKeepsQuotesInTheCommandLine: a line run with cmd /C keeps its double quotes as written, so a gate such as
// go test -run "A|B" reaches cmd.exe unchanged instead of with backslash-escaped quotes.
func TestCmdKeepsQuotesInTheCommandLine(t *testing.T) {
	res, err := Run(Cmd{Args: []string{"cmd", "/C", `echo "a b"`}, Cap: 4096})
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("cmd: %v %d", err, res.ExitCode)
	}
	if got := strings.TrimSpace(string(res.Stdout)); got != `"a b"` {
		t.Fatalf("cmd /C printed %q, want %q", got, `"a b"`)
	}
}
