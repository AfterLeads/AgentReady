package adapter

import (
	"strings"
	"testing"
)

// TestBlockRoundTrip: a block appended to a user's file and removed again leaves the file byte for byte as it was,
// whatever its line endings and final newline; a second SetBlock replaces the block in place.
func TestBlockRoundTrip(t *testing.T) {
	for name, original := range map[string]string{
		"empty":           "",
		"lf":              "# Notes\n\nKeep this.\n",
		"crlf":            "# Notes\r\n\r\nKeep this.\r\n",
		"no final eol":    "# Notes\nKeep this.",
		"crlf no eol":     "# Notes\r\nKeep this.",
		"trailing blanks": "text\n\n\n",
	} {
		t.Run(name, func(t *testing.T) {
			out, added := SetBlock([]byte(original), "line one\nline two\n")
			if !strings.HasPrefix(string(out), original) {
				t.Fatalf("user text changed: %q", out)
			}
			_, _, inner, ok := FindBlock(out)
			if !ok || inner != "line one\nline two\n" {
				t.Fatalf("block not found or wrong: %q %v", inner, ok)
			}
			if strings.Contains(original, "\r\n") && strings.Count(string(out), "\n") != strings.Count(string(out), "\r\n") {
				t.Errorf("mixed line endings: %q", out)
			}
			again, added2 := SetBlock(out, "changed\n")
			if added2 != "" || !strings.HasPrefix(string(again), original) {
				t.Errorf("update in place: %q added %q", again, added2)
			}
			if _, _, in, _ := FindBlock(again); in != "changed\n" {
				t.Errorf("updated inner = %q", in)
			}
			if back := RemoveBlock(again, added); string(back) != original {
				t.Errorf("removal: got %q, want %q", back, original)
			}
		})
	}
}

// TestBlockInTheMiddle: text after the block survives an update and a removal.
func TestBlockInTheMiddle(t *testing.T) {
	src := "before\n\n" + BeginMarker + "\nold\n" + EndMarker + "\nafter\n"
	out, added := SetBlock([]byte(src), "new\n")
	if want := "before\n\n" + BeginMarker + "\nnew\n" + EndMarker + "\nafter\n"; string(out) != want || added != "" {
		t.Fatalf("got %q", out)
	}
	if back := RemoveBlock(out, ""); string(back) != "before\n\nafter\n" {
		t.Errorf("removal: %q", back)
	}
	if b := RemoveBlock([]byte("no block\n"), "\n"); string(b) != "no block\n" {
		t.Errorf("no block: %q", b)
	}
}

func TestGenericAdapterFiles(t *testing.T) {
	tool, ok := LookupTool("generic")
	if !ok || len(tool.Matrix) != len(MatrixRows) {
		t.Fatalf("generic adapter: %v %d", ok, len(tool.Matrix))
	}
	for _, name := range ToolNames() {
		if tl, _ := LookupTool(name); len(tl.Matrix) != len(MatrixRows) {
			t.Errorf("%s: matrix has %d cells, want %d", name, len(tl.Matrix), len(MatrixRows))
		}
	}
	if lines := strings.Count(PointerLines(".agentready"), "\n"); lines < 2 || lines > 4 {
		t.Errorf("pointer is %d lines", lines)
	}
}
