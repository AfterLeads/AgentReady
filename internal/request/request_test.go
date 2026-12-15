package request_test

import (
	"testing"

	"github.com/afterleads/agentready/internal/request"
)

func TestShellQuotesWhatAShellWouldSplit(t *testing.T) {
	cases := map[string][]string{
		"go test ./...":              {"go", "test", "./..."},
		"rm -rf 'build dir'":         {"rm", "-rf", "build dir"},
		`echo 'it'\''s' ''`:          {"echo", "it's", ""},
		"sh -c 'make clean && make'": {"sh", "-c", "make clean && make"},
	}
	for want, argv := range cases {
		if got := request.Shell(argv); got != want {
			t.Fatalf("%q: got %q", want, got)
		}
	}
}

func TestEveryKindHasARisk(t *testing.T) {
	for _, k := range request.Kinds {
		if request.Risk(k, false) == "unknown" || !request.Known(k) {
			t.Fatalf("kind %s", k)
		}
	}
	if len(request.Later) != 0 {
		t.Fatalf("every request kind can be filed now: %v", request.Later)
	}
	for _, internal := range []string{request.WorktreeRemove, request.RemoteProtect, request.Rollback} {
		if request.Known(internal) || request.Risk(internal, false) == "unknown" {
			t.Fatalf("%s is filed by its own command and has a risk", internal)
		}
	}
}
