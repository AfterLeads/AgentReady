package platform

import (
	"bufio"
	"io"
	"os"
	"strings"

	"golang.org/x/term"
)

// StdinIsTerminal reports whether standard input is an interactive terminal. MinTTY and pipes are not.
func StdinIsTerminal() bool { return term.IsTerminal(int(os.Stdin.Fd())) }

// StdoutIsTerminal reports whether standard output is an interactive terminal (for colour decisions).
func StdoutIsTerminal() bool { return term.IsTerminal(int(os.Stdout.Fd())) }

// Stdin returns the process's standard input.
func Stdin() io.Reader { return os.Stdin }

// Stdout and Stderr return the process's output streams; only the cli package may use them.
func Stdout() io.Writer { return os.Stdout }

// Stderr returns standard error.
func Stderr() io.Writer { return os.Stderr }

// ReadLine reads one line from r without the line ending.
func ReadLine(r io.Reader) (string, error) {
	br, ok := r.(*bufio.Reader)
	if !ok {
		br = bufio.NewReader(r)
	}
	s, err := br.ReadString('\n')
	if err != nil && s == "" {
		return "", err
	}
	return strings.TrimRight(s, "\r\n"), nil
}

// TerminalWidth returns the width of the output terminal, or 100.
func TerminalWidth() int {
	if w, _, err := term.GetSize(int(os.Stdout.Fd())); err == nil && w > 20 {
		return w
	}
	return 100
}
