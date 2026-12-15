package eventlog

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// damaged writes one good event, then the given raw text, into the same daily file.
func damaged(t *testing.T, raw string) (Log, string) {
	t.Helper()
	l, _ := newLog(t)
	if _, err := l.Append(Event{Type: "test.one"}); err != nil {
		t.Fatal(err)
	}
	files, err := l.files()
	if err != nil || len(files) != 1 {
		t.Fatalf("files %v %v", files, err)
	}
	fh, err := os.OpenFile(files[0], os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fh.WriteString(raw); err != nil {
		t.Fatal(err)
	}
	if err := fh.Close(); err != nil {
		t.Fatal(err)
	}
	return l, files[0]
}

func TestABrokenLineIsReportedByEveryReader(t *testing.T) {
	l, _ := damaged(t, "{not json\n\n")
	if _, _, err := l.LastEvent(); err == nil || !strings.Contains(err.Error(), "not valid JSON") {
		t.Errorf("LastEvent: %v", err)
	}
	if err := l.Each(func(Event) error { return nil }); err == nil || !strings.Contains(err.Error(), "line 2") {
		t.Errorf("Each: %v", err)
	}
	if _, err := l.Last(5); err == nil {
		t.Error("Last read a broken line")
	}
	v, err := l.Verify()
	if err != nil || len(v.Problems) == 0 || !strings.Contains(v.Problems[0].Reason, "not valid JSON") {
		t.Errorf("Verify: %+v %v", v, err)
	}
}

func TestAnInterruptedFirstLineIsLeftOut(t *testing.T) {
	l, _ := newLog(t)
	if err := os.MkdirAll(filepath.Join(l.Dir, "2026", "11"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(l.Dir, "2026", "11", "10.jsonl"), []byte(`{"seq":1`), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := l.Last(3); err != nil || len(got) != 0 {
		t.Fatalf("Last = %v, %v", got, err)
	}
	if got, err := l.Last(0); got != nil || err != nil {
		t.Fatalf("Last(0) = %v, %v", got, err)
	}
	if _, ok, err := l.LastEvent(); ok || err != nil {
		t.Fatalf("LastEvent found an event in an interrupted line: %v", err)
	}
	// An empty daily file has no first sequence number, so EachFrom starts from the beginning.
	empty := filepath.Join(l.Dir, "2026", "11", "09.jsonl")
	if err := os.WriteFile(empty, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := firstSeq(empty); ok || err != nil {
		t.Fatalf("firstSeq of an empty file: %v %v", ok, err)
	}
	if _, _, err := firstSeq(filepath.Join(l.Dir, "missing.jsonl")); err == nil {
		t.Fatal("firstSeq of a missing file")
	}
	if err := l.EachFrom(5, func(Event) error { return nil }); err != nil {
		t.Fatalf("EachFrom: %v", err)
	}
}

func TestAppendReportsAnUnwritableLog(t *testing.T) {
	l, _ := newLog(t)
	if err := os.MkdirAll(filepath.Dir(l.Dir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(l.Dir, []byte("a file, not a directory"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Append(Event{Type: "test.one"}); err == nil {
		t.Fatal("an event was appended under a regular file")
	}
	if _, err := ComputeHash(Event{Type: "x", Data: map[string]any{"f": 1.5}}); err == nil {
		t.Fatal("a floating-point value was hashed")
	}
}
