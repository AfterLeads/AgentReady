package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestDispatchServesGenAndRefusesUnknownCommands(t *testing.T) {
	var log bytes.Buffer
	if code := dispatch([]string{"gen"}, &log); code != 0 || !strings.Contains(log.String(), "gen: nothing to generate yet") {
		t.Fatalf("gen must exit 0 with its note, log:\n%s", log.String())
	}
	log.Reset()
	if code := dispatch([]string{"nope"}, &log); code != 2 || !strings.Contains(log.String(), "usage:") {
		t.Fatalf("unknown command must print usage and exit 2, log:\n%s", log.String())
	}
	log.Reset()
	if code := dispatch(nil, &log); code != 2 {
		t.Fatalf("no command must exit 2, log:\n%s", log.String())
	}
	log.Reset()
	if code := dispatch([]string{"a", "b"}, &log); code != 2 {
		t.Fatalf("too many arguments must exit 2, log:\n%s", log.String())
	}
}
