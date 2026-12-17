package hooks

import (
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/config"
)

func TestAR_AC_01324_IdentityEntriesMatchNameEmailAndDomain(t *testing.T) {
	allowed := []string{"Ada Lovelace <ada@example.com>", "ci@example.org", "*@team.example"}
	for _, c := range []struct {
		name, email string
		ok          bool
	}{
		{"Ada Lovelace", "ADA@example.com", true},
		{"Someone Else", "ada@example.com", false},
		{"Bot", "ci@example.org", true},
		{"Anyone", "x@team.example", true},
		{"Anyone", "x@evil-team.example", false},
		{"Anyone", "x@team.example.com", false},
		{"", "", false},
	} {
		if got := IdentityAllowed(allowed, c.name, c.email); got != c.ok {
			t.Errorf("%s <%s>: %v, want %v", c.name, c.email, got, c.ok)
		}
	}
	if !IdentityAllowed(nil, "", "") {
		t.Error("an empty list must allow everyone")
	}
}

func TestAR_AC_01325_SizeLimitsAndTypeMatches(t *testing.T) {
	staged := ParseNumstat([]byte("10\t5\ta.go\x0090\t0\tb.go\x00-\t-\tlogo.png\x00400\t400\tgo.sum\x00"))
	if len(staged) != 4 || staged[2].Added != -1 {
		t.Fatalf("numstat = %+v", staged)
	}
	a := config.Atomic{MaxFiles: 2, MaxLines: 100, Ignore: []string{"**/go.sum"}}
	bad := CheckSize(a, staged)
	if len(bad) != 2 || !strings.Contains(bad[0], "3 files") || !strings.Contains(bad[1], "105 lines") {
		t.Fatalf("problems = %v", bad)
	}
	if bad := CheckSize(config.Atomic{MaxFiles: 3, MaxLines: 105, Ignore: a.Ignore}, staged); len(bad) != 0 {
		t.Fatalf("at the limits: %v", bad)
	}
	if bad := CheckSize(config.Atomic{}, staged); len(bad) != 0 {
		t.Fatalf("no limits: %v", bad)
	}
	if bad := CheckTypeMatches("docs: explain setup\n", []string{"README.md", "docs/setup.md", "LICENSE"}); bad != nil {
		t.Fatalf("a docs commit with docs: %v", bad)
	}
	if bad := CheckTypeMatches("docs(api): explain\n", []string{"docs/api.md", "main.go"}); len(bad) != 1 || !strings.Contains(bad[0], "main.go") {
		t.Fatalf("a docs commit with code: %v", bad)
	}
	if bad := CheckTypeMatches("test: cover parser\n", []string{"parser_test.go", "testdata/x.json", "parser.go"}); len(bad) != 1 || !strings.Contains(bad[0], "parser.go") {
		t.Fatalf("a test commit with code: %v", bad)
	}
	if bad := CheckTypeMatches("feat: anything\n", []string{"main.go", "README.md"}); bad != nil {
		t.Fatalf("other types are free: %v", bad)
	}
}

func TestAR_AC_01326_SigningProblemFollowsGitConfig(t *testing.T) {
	for _, c := range []struct {
		want, sign, format, key string
		problem                 string
	}{
		{"off", "", "", "", ""},
		{"any", "", "", "", "commit.gpgsign"},
		{"any", "true", "", "", ""},
		{"gpg", "true", "", "", ""},
		{"gpg", "true", "ssh", "~/.ssh/id.pub", "gpg.format is ssh"},
		{"ssh", "true", "openpgp", "", "gpg.format is openpgp"},
		{"ssh", "true", "ssh", "", "user.signingkey is empty"},
		{"ssh", "yes", "SSH", "~/.ssh/id.pub", ""},
	} {
		got := SigningProblem(c.want, c.sign, c.format, c.key)
		if (c.problem == "") != (got == "") || !strings.Contains(got, c.problem) {
			t.Errorf("%+v: %q", c, got)
		}
	}
}
