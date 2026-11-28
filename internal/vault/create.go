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

func template(path string) ([]byte, error) {
	data, err := templates.ReadFile("templates/" + path)
	if err != nil {
		return nil, err
	}
	return platform.NormaliseText(data), nil
}

// Create lays out the canonical vault at <projectRoot>/.agentready (AR-REQ-0102): files come from
// the embedded templates and existing files are never overwritten (AR-NFR-0005); the directories
// are created; the vault becomes its own repository; the project's .git/info/exclude gains exactly
// one /.agentready/ entry; and the initial vault commit carries the engine identity, unsigned and
// without hooks (AR-REQ-0114). Create is idempotent.
func Create(projectRoot string, env []string) error {
	vault := filepath.Join(projectRoot, VaultDirName)
	if err := platform.MkdirAllUser(vault); err != nil {
		return err
	}
	for _, d := range canonicalDirs {
		if err := platform.MkdirAllUser(filepath.Join(vault, d)); err != nil {
			return err
		}
	}
	for _, d := range stateDirs {
		if err := platform.MkdirAllUser(filepath.Join(vault, "state", d)); err != nil {
			return err
		}
	}
	for _, d := range memoryDirs {
		if err := platform.MkdirAllUser(filepath.Join(vault, "memory", d)); err != nil {
			return err
		}
	}
	for _, d := range specsDirs {
		if err := platform.MkdirAllUser(filepath.Join(vault, "specs", d)); err != nil {
			return err
		}
	}
	for _, d := range recordsDirs {
		if err := platform.MkdirAllUser(filepath.Join(vault, "records", d)); err != nil {
			return err
		}
	}
	for _, d := range kitDirs {
		if err := platform.MkdirAllUser(filepath.Join(vault, "kit", d)); err != nil {
			return err
		}
	}
	seed := func(rel string, data []byte) error {
		p := filepath.Join(vault, rel)
		if _, err := os.Stat(p); err == nil {
			return nil // never overwrite existing content (AR-NFR-0005)
		}
		return platform.AtomicWritePoint("vault.create."+filepath.ToSlash(rel), p, data, 0o600)
	}
	for _, f := range []struct{ tmpl, target string }{
		{"AGENTREADY.md", "AGENTREADY.md"}, {"config.yaml", "config.yaml"}, {"gitignore", ".gitignore"},
	} {
		data, err := template(f.tmpl)
		if err != nil {
			return err
		}
		if err := seed(f.target, data); err != nil {
			return err
		}
	}
	for _, f := range memoryFiles {
		data, err := template("memory/" + f)
		if err != nil {
			return err
		}
		if err := seed(filepath.Join("memory", f), data); err != nil {
			return err
		}
	}
	if err := seed(filepath.Join("state", "VERSION"), []byte("1\n")); err != nil {
		return err
	}
	if err := seed(filepath.Join("state", "counters.json"), []byte("{}\n")); err != nil {
		return err
	}
	if err := seed(filepath.Join("state", "state.json"), []byte("{\"last_seq\":0,\"last_hash\":\"\"}\n")); err != nil {
		return err
	}
	if err := seed(filepath.Join("state", "inbox.jsonl"), []byte("")); err != nil {
		return err
	}

	if _, err := os.Stat(filepath.Join(vault, ".git")); os.IsNotExist(err) {
		if out, err := platform.Run(vault, env, "git", "init", "-q", "-b", "main"); err != nil {
			return fmt.Errorf("init the vault repository: %s", out)
		}
	}
	if err := ensureExclude(filepath.Join(projectRoot, ".git", "info", "exclude")); err != nil {
		return err
	}
	return CommitAll(vault, "chore(vault): create the vault", env)
}

// ensureExclude appends the vault entry to the project's .git/info/exclude exactly once
// (AR-REQ-0101: the vault is never tracked and never mentioned in .gitignore). The entry derives
// from the brand so a rename keeps working (AR-REQ-0117).
func ensureExclude(path string) error {
	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	lines := strings.Split(string(data), "\n")
	entry := "/" + VaultDirName + "/"
	for _, line := range lines {
		if strings.TrimSpace(line) == entry {
			return nil
		}
	}
	if len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) != "" {
		lines = append(lines, "")
	}
	lines = append(lines, "/"+VaultDirName+"/")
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
		return fmt.Errorf("vault status: %s", out)
	} else if strings.TrimSpace(out) == "" {
		return nil
	}
	if out, err := platform.Run(vaultDir, env, "git", append(args, "add", "-A")...); err != nil {
		return fmt.Errorf("vault add: %s", out)
	}
	if out, err := platform.Run(vaultDir, append(engineEnv(), env...), "git",
		append(args, "commit", "-q", "-m", message)...); err != nil {
		return fmt.Errorf("vault commit: %s", out)
	}
	return nil
}
