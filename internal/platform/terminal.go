package platform

import (
	"os"

	"golang.org/x/term"
)

// IsTerminal reports whether f is a terminal — the question the human channel asks of the standard
// input and the standard output (05 §5). A pipe, a file on disk and the null device are no
// terminal, and neither is no file. MinTTY, the pseudo-terminal of MSYS2 and Git Bash, answers no
// for a native program: it hands the program a pipe, not a terminal (02 §8, IMP-09).
func IsTerminal(f *os.File) bool {
	if f == nil {
		return false
	}
	return term.IsTerminal(int(f.Fd()))
}
