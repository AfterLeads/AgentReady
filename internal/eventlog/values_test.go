package eventlog

import (
	"encoding/json"
	"testing"
)

func TestDataValuesReadTheSameInMemoryAndDecoded(t *testing.T) {
	e := Event{Data: map[string]any{"a": 3, "b": int64(4), "c": 5.0, "d": json.Number("6"), "e": "7", "s": "x",
		"l": []any{"p", 1, "q"}, "m": []string{"r"}}}
	for k, want := range map[string]int{"a": 3, "b": 4, "c": 5, "d": 6, "e": 0, "missing": 0} {
		if got := e.Int(k); got != want {
			t.Errorf("Int(%s) = %d, want %d", k, got, want)
		}
	}
	if e.Str("s") != "x" || e.Str("a") != "" {
		t.Error("Str")
	}
	if got := e.Strs("l"); len(got) != 2 || got[1] != "q" {
		t.Errorf("Strs from a decoded list: %v", got)
	}
	if got := e.Strs("m"); len(got) != 1 {
		t.Errorf("Strs from memory: %v", got)
	}
	if got := e.Strs("s"); len(got) != 0 {
		t.Errorf("Strs of a string: %v", got)
	}
}
