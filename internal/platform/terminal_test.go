package platform

import (
	"os"
	"path/filepath"
	"testing"
)

// A pipe, a file on disk and the null device are no terminal, and neither is no file: the question
// is answered for the file itself (02 §3). A terminal cannot be made in a test on every platform;
// the false answers are what the human channel refuses on (05 §5), and a true answer needs a person
// at a real terminal — the human test of the feature that installs the first human-only command.
func TestIsTerminalIsFalseForAPipeAFileTheNullDeviceAndNoFile(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reader.Close() }()
	defer func() { _ = writer.Close() }()
	if IsTerminal(reader) || IsTerminal(writer) {
		t.Fatal("a pipe is no terminal")
	}
	path := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	if IsTerminal(file) {
		t.Fatal("a file on disk is no terminal")
	}
	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = null.Close() }()
	if IsTerminal(null) {
		t.Fatal("the null device is no terminal")
	}
	if IsTerminal(nil) {
		t.Fatal("no file is no terminal")
	}
}
