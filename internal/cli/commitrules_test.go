package cli_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/testkit"
)

// TestAR_AC_01324_CommitIdentitySizeAndSigning: the pre-commit hook refuses an author outside
// git.commit.identity.allowed, a commit larger than git.commit.atomic allows and a commit git would not sign as
// git.commit.signing asks; commit-msg refuses a docs commit that changes code; doctor warns ahead of time.
func TestAR_AC_01324_CommitIdentitySizeAndSigning(t *testing.T) {
	r, dir := verifyProject(t)
	testkit.Git(t, dir, "switch", "-q", "-c", "topic")
	testkit.WriteFile(t, dir, "src/a.go", "package src\n")
	testkit.WriteFile(t, dir, "src/b.go", "package src\n")
	testkit.Git(t, dir, "add", "-A")
	if res := r.Run("hook", "pre-commit"); res.Code != 0 {
		t.Fatalf("no commit rules: %d %s", res.Code, res.Stderr)
	}

	setConfigLine(t, dir, `^            allowed: \[\]$`, `            allowed: ["*@team.example", "Release Bot <bot@example.org>"]`)
	if res := r.Run("hook", "pre-commit"); res.Code == 0 || !strings.Contains(res.Stderr, "AR-E0964") || !strings.Contains(res.Stderr, "test@example.com") {
		t.Fatalf("an author outside the list: %d %s", res.Code, res.Stderr)
	}
	if res := r.Run("doctor"); !strings.Contains(res.Stdout, "commit identity") {
		t.Fatalf("doctor names the identity: %s", res.Stdout)
	}
	t.Setenv("GIT_AUTHOR_EMAIL", "dev@team.example")
	if res := r.Run("hook", "pre-commit"); res.Code != 0 {
		t.Fatalf("an allowed author: %d %s", res.Code, res.Stderr)
	}
	setConfigLine(t, dir, `^            committer: false$`, `            committer: true`)
	if res := r.Run("hook", "pre-commit"); res.Code == 0 || !strings.Contains(res.Stderr, "committer") {
		t.Fatalf("the committer must be allowed too: %d %s", res.Code, res.Stderr)
	}
	t.Setenv("GIT_COMMITTER_NAME", "Release Bot")
	t.Setenv("GIT_COMMITTER_EMAIL", "bot@example.org")
	if res := r.Run("hook", "pre-commit"); res.Code != 0 {
		t.Fatalf("an allowed committer: %d %s", res.Code, res.Stderr)
	}

	setConfigLine(t, dir, `^            max_files: 0$`, `            max_files: 1`)
	if res := r.Run("hook", "pre-commit"); res.Code == 0 || !strings.Contains(res.Stderr, "AR-E0965") || !strings.Contains(res.Stderr, "2 files") {
		t.Fatalf("too many files: %d %s", res.Code, res.Stderr)
	}
	setConfigLine(t, dir, `^            max_files: 1$`, `            max_files: 2`)
	if res := r.Run("hook", "pre-commit"); res.Code != 0 {
		t.Fatalf("within the limit: %d %s", res.Code, res.Stderr)
	}

	setConfigLine(t, dir, `^            match_types: false$`, `            match_types: true`)
	msg := filepath.Join(dir, ".git", "MSG")
	testkit.WriteFile(t, dir, ".git/MSG", "docs: explain the source\n")
	if res := r.Run("hook", "commit-msg", msg); res.Code == 0 || !strings.Contains(res.Stderr, "AR-E0954") || !strings.Contains(res.Stderr, "src/a.go") {
		t.Fatalf("a docs commit with code: %d %s", res.Code, res.Stderr)
	}
	testkit.WriteFile(t, dir, ".git/MSG", "feat: add the source\n")
	if res := r.Run("hook", "commit-msg", msg); res.Code != 0 {
		t.Fatalf("a feat commit: %d %s", res.Code, res.Stderr)
	}

	setConfigLine(t, dir, `^        signing: "?off"?$`, `        signing: ssh`)
	if res := r.Run("hook", "pre-commit"); res.Code == 0 || !strings.Contains(res.Stderr, "AR-E0966") || !strings.Contains(res.Stderr, "commit.gpgsign") {
		t.Fatalf("an unsigned commit: %d %s", res.Code, res.Stderr)
	}
	if res := r.Run("doctor"); !strings.Contains(res.Stdout, "commit signing") {
		t.Fatalf("doctor names signing: %s", res.Stdout)
	}
	testkit.Git(t, dir, "config", "commit.gpgsign", "true")
	testkit.Git(t, dir, "config", "gpg.format", "ssh")
	if res := r.Run("hook", "pre-commit"); res.Code == 0 || !strings.Contains(res.Stderr, "user.signingkey") {
		t.Fatalf("ssh signing without a key: %d %s", res.Code, res.Stderr)
	}
	testkit.Git(t, dir, "config", "user.signingkey", "~/.ssh/id_ed25519.pub")
	if res := r.Run("hook", "pre-commit"); res.Code != 0 {
		t.Fatalf("signing set up: %d %s", res.Code, res.Stderr)
	}

	setConfigLine(t, dir, `^        signing: ssh$`, `        signing: sometimes`)
	if res := r.Run("config", "validate"); res.Code == 0 || !strings.Contains(res.Stderr, "git.commit.signing") {
		t.Fatalf("an unknown signing value: %d %s", res.Code, res.Stderr)
	}
}
