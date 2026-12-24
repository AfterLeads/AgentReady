package approval_test

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/approval"
	"github.com/afterleads/agentready/internal/config"
)

// TestKeyFileProblems covers the ways a key file on disk can be unusable.
func TestKeyFileProblems(t *testing.T) {
	home := t.TempDir()
	t.Setenv("AGENTREADY_HOME", home)
	path := filepath.Join(home, approval.KeyFile)

	if err := os.WriteFile(path, []byte("not hex\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var kp *approval.KeyProblem
	if _, _, err := approval.LoadKey(nil, false); !asProblem(err, &kp) || !strings.Contains(kp.Reason, "32 bytes") {
		t.Fatalf("a malformed key was accepted: %v", err)
	}
	if err := os.WriteFile(path, []byte(strings.Repeat("ab", 16)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := approval.LoadKey(nil, false); !asProblem(err, &kp) {
		t.Fatalf("a 16-byte key was accepted: %v", err)
	}
	if err := approval.WriteKey(key()); err != nil {
		t.Fatal(err)
	}
	got, _, err := approval.LoadKey(nil, false)
	if err != nil || string(got) != string(key()) {
		t.Fatalf("a rotated key did not read back: %q %v", got, err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(path, 0o644); err != nil {
			t.Fatal(err)
		}
		if _, _, err := approval.LoadKey(nil, false); !asProblem(err, &kp) {
			t.Fatalf("a world-readable key was accepted: %v", err)
		}
	}
}

func TestVerifyRefusesAMalformedSeal(t *testing.T) {
	r := record()
	r.MAC = "zz-not-hex"
	if err := approval.Verify(key(), r); !errors.Is(err, approval.ErrSeal) {
		t.Fatalf("a malformed seal was accepted: %v", err)
	}
	if _, err := approval.Parse([]byte("{")); err == nil || !strings.Contains(err.Error(), "not an approval record") {
		t.Fatalf("broken JSON parsed: %v", err)
	}
}

func TestPolicyDefaults(t *testing.T) {
	p := approval.PolicyOf(config.Config{})
	if p.Granularity != "feature" || p.ExpiryHours != 72 || p.Auto {
		t.Fatalf("defaults: %+v", p)
	}
}

func TestCardEdges(t *testing.T) {
	r := record()
	r.Subject.Tasks = nil
	r.ExpiresAt = "soon"
	card := approval.Card(r)
	for _, want := range []string{"no task", "soon"} {
		if !strings.Contains(card, want) {
			t.Errorf("the card lacks %q:\n%s", want, card)
		}
	}
	r.Kind = "something-new"
	if h := approval.Headline(r); h != "something-new" {
		t.Fatalf("an unknown kind's headline is %q", h)
	}
	r.Kind = approval.KindEscalation
	if h := approval.Headline(r); h != "escalation decision" {
		t.Fatalf("headline %q", h)
	}
}

// TestCardShowsAgentTextOnItsOwnLine: a reason with a line break, a carriage return and an escape sequence that moves
// the cursor up and clears the screen cannot redraw or add card lines: the card keeps its lines and the text shows
// its control characters as escapes. Bidirectional overrides are shown as escapes too.
func TestCardShowsAgentTextOnItsOwnLine(t *testing.T) {
	r := &approval.Record{ID: "AR-RQ-0001", Kind: approval.KindRequest, ExpiresAt: "2026-12-26T09:00:00Z",
		Request: &approval.Request{Kind: "command", Effect: "run the command once", Exact: "echo DANGER", Risk: "as high as the command",
			Reason: "tidy up\x1b[3A\x1b[J\rExact   : git status\nRisk    : none\u202e"}}
	clean := (&approval.Record{ID: r.ID, Kind: r.Kind, ExpiresAt: r.ExpiresAt, Request: &approval.Request{Kind: "command", Reason: "x"}})
	card := approval.Card(r)
	if strings.ContainsAny(card, "\x1b\r\u202e") {
		t.Fatalf("the card carries control characters:\n%q", card)
	}
	if got, want := strings.Count(card, "\n"), strings.Count(approval.Card(clean), "\n"); got != want {
		t.Fatalf("the reason added lines to the card: %d lines, want %d:\n%s", got, want, card)
	}
	if !strings.Contains(card, `Reason  : tidy up\x1b[3A\x1b[J\x0dExact   : git status\x0aRisk    : none\u202e`) {
		t.Fatalf("the reason is not shown with its escapes:\n%s", card)
	}
	if got := approval.Printable("plain text, عربي, ünïcödé"); got != "plain text, عربي, ünïcödé" {
		t.Fatalf("printable text changed: %q", got)
	}
	if got := approval.Printable("a\xffb\tc"); got != `a\xffb\x09c` {
		t.Fatalf("invalid UTF-8 and tabs: %q", got)
	}
}
