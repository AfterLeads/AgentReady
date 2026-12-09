package vault

import (
	"embed"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/AfterLeads/AgentReady/internal/brand"
	"github.com/AfterLeads/AgentReady/internal/platform"
)

//go:embed all:templates
var templates embed.FS

// canonicalDirs, stateDirs and the per-package subdirectories of the canonical layout (03 §1). The
// optional entries (worktrees, tmp) are not created by default.
var (
	canonicalDirs = []string{"memory", "plans", "records", "specs", "state", "views", "kit"}
	stateDirs     = []string{"events", "sessions", "checkpoints", "leases", "runs", "tokens", "backups", "cache"}
	memoryDirs    = []string{"components", "integrations", "history"}
	specsDirs     = []string{"requirements", "design", "decisions", "registers"}
	recordsDirs   = []string{"reviews", "approvals", "requests", "handoffs"}
	kitDirs       = []string{"skills", "agents", "overrides"}
	memoryFiles   = []string{"INDEX.md", "PROJECT.md", "ARCHITECTURE.md", "CONVENTIONS.md", "DECISIONS.md",
		"LESSONS.md", "KNOWN-ISSUES.md", "OPEN-QUESTIONS.md", "ACTIVE.md"}
)

// layoutFolders lists every folder of the layout under the vault, relative to it, in the order
// they are made.
func layoutFolders() []string {
	folders := append([]string{}, canonicalDirs...)
	for _, group := range []struct {
		prefix string
		dirs   []string
	}{
		{"state/", stateDirs}, {"memory/", memoryDirs}, {"specs/", specsDirs}, {"records/", recordsDirs}, {"kit/", kitDirs},
	} {
		for _, dir := range group.dirs {
			folders = append(folders, group.prefix+dir)
		}
	}
	return folders
}

func template(path string) ([]byte, error) {
	data, err := templates.ReadFile("templates/" + path)
	if err != nil {
		return nil, err
	}
	return platform.NormaliseText(data), nil
}

// Create lays out the canonical vault at <projectRoot>/.agentready (AR-REQ-0102) the way init
// makes it — see Maker — and commits it once: files come from the embedded templates and existing
// files are never overwritten, except a root file with other content, which is copied to
// state/backups and replaced (AR-REQ-0105); the vault becomes its own repository; the project's
// .git/info/exclude gains exactly one /.agentready/ entry; and the commit carries the engine
// identity, unsigned and without hooks (AR-REQ-0114). Create is idempotent.
func Create(projectRoot string, env []string) error {
	m := Maker{Root: projectRoot, Env: env}
	for _, step := range m.Steps() {
		if _, err := step.Apply(); err != nil {
			return err
		}
	}
	return CommitAll(filepath.Join(projectRoot, VaultDirName), "chore(vault): create the vault", env)
}

// records are what the engine's own records in a new vault begin as.
var records = []struct{ target, content string }{
	{"state/VERSION", "1\n"},
	{"state/counters.json", "{}\n"},
	{"state/state.json", "{\"v\":1,\"last_seq\":0,\"last_hash\":\"\",\"data\":{\"takeovers\":0,\"unknown_events\":0}}\n"},
	{"state/inbox.jsonl", ""},
}

// excludeEntry is the line that keeps the vault out of the project's repository.
var excludeEntry = "/" + VaultDirName + "/"

// hasExcludeEntry reports whether the exclude file already carries the entry.
func hasExcludeEntry(data []byte) bool {
	for _, line := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(line) == excludeEntry {
			return true
		}
	}
	return false
}

// ensureExclude appends the vault entry to the project's .git/info/exclude exactly once
// (AR-REQ-0101: the vault is never tracked and never mentioned in .gitignore). The entry derives
// from the brand so a rename keeps working (AR-REQ-0117).
func ensureExclude(path string) error {
	data, err := os.ReadFile(path)
	if err != nil && !platform.Missing(err) {
		return err
	}
	lines := strings.Split(string(data), "\n")
	for _, line := range lines {
		if strings.TrimSpace(line) == excludeEntry {
			return nil
		}
	}
	if len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) != "" {
		lines = append(lines, "")
	}
	lines = append(lines, excludeEntry)
	if err := platform.MkdirAllUser(filepath.Dir(path)); err != nil {
		return err
	}
	return platform.AtomicWritePoint("vault.exclude.entry", path,
		platform.NormaliseText([]byte(strings.Join(lines, "\n"))), 0o600)
}

// engineEnv returns the fixed engine identity for the vault commits (02 §5, AR-REQ-0114): author
// and committer come from internal/brand; signing is disabled and hooks are bypassed with -c flags.
func engineEnv() []string {
	return []string{
		"GIT_AUTHOR_NAME=" + brand.DisplayName(), "GIT_AUTHOR_EMAIL=" + brand.Email(),
		"GIT_COMMITTER_NAME=" + brand.DisplayName(), "GIT_COMMITTER_EMAIL=" + brand.Email(),
	}
}

// CommitAll records every change in the vault repository as one engine commit with a
// machine-generated message (AR-REQ-0114). It is a no-op when nothing changed.
func CommitAll(vaultDir, message string, env []string) error {
	args := []string{"-c", "commit.gpgsign=false", "-c", "core.hooksPath=" + os.DevNull}
	if out, err := platform.Run(vaultDir, env, "git", "status", "--porcelain"); err != nil {
		return fmt.Errorf("vault status: %s", gitMessage(out, err))
	} else if strings.TrimSpace(out) == "" {
		return nil
	}
	if out, err := platform.Run(vaultDir, env, "git", append(args, "add", "-A")...); err != nil {
		return fmt.Errorf("vault add: %s", gitMessage(out, err))
	}
	if out, err := platform.Run(vaultDir, append(engineEnv(), env...), "git",
		append(args, "commit", "-q", "-m", message)...); err != nil {
		return fmt.Errorf("vault commit: %s", gitMessage(out, err))
	}
	return nil
}
