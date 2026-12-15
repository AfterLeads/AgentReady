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
