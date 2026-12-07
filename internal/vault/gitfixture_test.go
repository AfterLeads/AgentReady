package vault

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AfterLeads/AgentReady/internal/platform"
)

// hermeticGit hides the developer's git settings from a git call a test makes: neither the global
// nor the system configuration is read (GIT_CONFIG_GLOBAL and GIT_CONFIG_NOSYSTEM, git(1),
// "Environment Variables"). A CI runner has no git user at all; a test must need none.
var hermeticGit = []string{"GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_CONFIG_NOSYSTEM=1"}

// ownIdentity gives a test's repository an author of its own, so that its commits take nothing
// from whoever runs the suite.
func ownIdentity(t *testing.T, repo string) {
	t.Helper()
	for _, setting := range [][2]string{{"user.name", "AgentReady Test"}, {"user.email", "test@example.invalid"}} {
		if out, err := platform.Run(repo, hermeticGit, "git", "config", setting[0], setting[1]); err != nil {
			t.Fatalf("git config %s: %s", setting[0], out)
		}
	}
}

// AR-AC-00082: the test fixtures that commit into a git repository carry their own identity and
// need none from the developer: with no git user configured, their commits succeed. The condition
// is made real here rather than assumed: a global identity that this git does read is hidden by
// hermeticGit, and the fixture's repository commits with its own identity alone.
func TestAR_AC_00082_FixturesCommitWithoutTheDevelopersIdentity(t *testing.T) {
	// A developer's identity, placed where git reads the global configuration: this git honours
	// the file, so hiding it below means something.
	global := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(global, []byte("[user]\n\tname = Developer Canary\n\temail = canary@example.invalid\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	bare := t.TempDir()
	if out, err := platform.Run(bare, nil, "git", "init", "-q", "-b", "main"); err != nil {
		t.Fatalf("git init: %s", out)
	}
	withCanary := []string{"GIT_CONFIG_GLOBAL=" + filepath.ToSlash(global)}
	out, err := platform.Run(bare, withCanary, "git", "config", "--global", "--get", "user.name")
	if err != nil || strings.TrimSpace(out) != "Developer Canary" {
		t.Fatalf("this git must read the identity from the given global configuration, got %q (%v)", out, err)
	}
	// Hidden, the same identity is no longer there: a test that uses hermeticGit sees no git user.
	out, err = platform.Run(bare, hermeticGit, "git", "config", "--global", "--get", "user.name")
	if err == nil || strings.TrimSpace(out) != "" {
		t.Fatalf("with the developer's settings hidden no global identity may be found, got %q (%v)", out, err)
	}
	// The fixture's repository commits with its own identity and needs nothing else.
	proj := handBuiltVault(t)
	if out, err := platform.Run(proj, hermeticGit, "git", "commit", "-q", "--allow-empty", "-m", "seed"); err != nil {
		t.Fatalf("the fixture's commit must need nothing from the developer: %s", out)
	}
	if out, err := platform.Run(proj, hermeticGit, "git", "log", "-1", "--format=%an <%ae>"); err != nil ||
		strings.TrimSpace(out) != "AgentReady Test <test@example.invalid>" {
		t.Fatalf("the commit must carry the fixture's own identity, got %q (%v)", out, err)
	}

	// A developer's settings reach a commit in other ways than the identity. With signing switched
	// on globally and nothing to sign with, every commit of a fixture that reads the developer's
	// configuration fails. The creation fixture seeds a project repository with two commits before
	// any of its tests begins; it must succeed with those settings in view.
	signed := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(signed, []byte("[commit]\n\tgpgsign = true\n\tgpgprogram = missing-program\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.ToSlash(signed))
	if out, err := platform.Run(bare, nil, "git", "config", "--global", "--get", "commit.gpgsign"); err != nil ||
		strings.TrimSpace(out) != "true" {
		t.Fatalf("this git must read the signing switch from the given global configuration, got %q (%v)", out, err)
	}
	projectRepo(t)
}
