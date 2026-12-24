package lazy

import (
	"fmt"
	"strings"

	"github.com/afterleads/agentready/internal/core"
)

// Tier is how much a change could hurt if it were wrong.
type Tier int

const (
	// T0: only tests and documentation change.
	T0 Tier = iota
	// T1: ordinary product code inside the plan.
	T1
	// T2: sensitive code (security paths, dependencies, migrations, infrastructure, a large change, medium risk):
	// it may reach the staging branch on evidence, with two independent reviewers, and the person sees it at the
	// checkpoint.
	T2
	// T3: a person decides before it goes anywhere (deleting work that existed before the plan, CI and agent
	// instruction files, protected paths, high risk).
	T3
)

func (t Tier) String() string { return fmt.Sprintf("T%d", int(t)) }

// File is one changed path of a feature branch compared with its target.
type File struct {
	Path    string
	Status  byte // 'A' added, 'M' modified, 'D' deleted, 'R' renamed (Path is the new name)
	Added   int
	Removed int
	Existed bool // the path existed before the plan's first revision was approved
}

// Change is what a feature changed.
type Change struct {
	Files       []File
	Risk        string   // the feature's risk: low, medium or high
	Tags        []string // the feature's risk tags, such as migration
	DepsChanged bool     // a dependency manifest or lockfile changed
}

// Rules are the project's patterns the tiers read.
type Rules struct {
	SecurityGlobs  []string // review.security_globs
	ProtectedPaths []string // guard.protected_paths
	TestGlobs      []string // tests.globs; empty: the built-in test patterns
	DocGlobs       []string // docs.globs
	MaxLines       int      // a change larger than this (added + removed) is at least T2; 0: 1500
}

// Reason explains one rule that raised the tier.
type Reason struct {
	Tier Tier
	Why  string
}

var (
	// Paths whose change runs with secrets, steers agents or changes the rules: always a person's decision. Agent
	// tools read their instructions and settings, and start the MCP servers those name, so each tool's files count.
	t3Globs = []string{
		".github/workflows/**", ".github/actions/**", ".gitlab-ci.yml", ".circleci/**", "Jenkinsfile",
		"azure-pipelines.yml", "bitbucket-pipelines.yml", ".buildkite/**",
		"AGENTS.md", "**/AGENTS.md", "CLAUDE.md", "**/CLAUDE.md", "CLAUDE.local.md", "**/CLAUDE.local.md", "GEMINI.md", "**/GEMINI.md",
		"AGENTREADY.md", ".claude/**", ".opencode/**", ".codex/**", ".cursor/**", ".cursorrules", ".gemini/**", ".agents/**",
		".clinerules", ".clinerules/**", ".windsurf/**", ".windsurfrules", ".roo/**", ".roomodes", ".vscode/**",
		".github/copilot-instructions.md", ".github/instructions/**", ".github/prompts/**", ".github/chatmodes/**",
		".github/agents/**", ".github/hooks/**", ".agentready/**", "opencode.json", "opencode.jsonc", ".mcp.json",
		".husky/**", ".githooks/**", ".pre-commit-config.yaml", "LICENSE", "LICENSE.*", "COPYING",
		"CODEOWNERS", ".github/CODEOWNERS",
	}
	// Paths that need two reviewers and a place on the checkpoint.
	t2Globs = []string{
		"**/migrations/**", "**/migrate/**", "**/*.sql", "**/schema.prisma",
		"**/*.tf", "**/terraform/**", "**/k8s/**", "**/helm/**", "**/charts/**", "Dockerfile", "**/Dockerfile",
		"**/docker-compose*.yml", "**/compose*.yaml", "Makefile", "**/*.mk", "**/CMakeLists.txt", "**/*.cmake",
		"**/auth/**", "**/crypto/**", "**/*secret*", "**/*token*", "**/*password*", "**/payment*/**", "**/billing/**",
	}
	builtinTests = []string{
		"**/*_test.go", "**/test_*.py", "**/*_test.py", "**/tests/**", "**/test/**", "**/__tests__/**",
		"**/*.test.*", "**/*.spec.*", "**/testdata/**", "**/*Test.java", "**/*Tests.cs", "**/*_spec.rb",
	}
	builtinDocs = []string{"docs/**", "**/*.md", "**/*.mdx", "**/*.rst", "**/*.txt"}
)

// IsTest reports whether a path is a test file under the rules.
func (r Rules) IsTest(p string) bool {
	if len(r.TestGlobs) > 0 {
		return core.GlobAny(r.TestGlobs, p)
	}
	return core.GlobAny(builtinTests, p)
}

// TestPatterns are the patterns that name test files under the rules.
func (r Rules) TestPatterns() []string {
	if len(r.TestGlobs) > 0 {
		return append([]string{}, r.TestGlobs...)
	}
	return append([]string{}, builtinTests...)
}

// IsDoc reports whether a path is documentation under the rules.
func (r Rules) IsDoc(p string) bool {
	return core.GlobAny(builtinDocs, p) || (len(r.DocGlobs) > 0 && core.GlobAny(r.DocGlobs, p))
}

// globAnyFold matches without regard to case: on Windows and macOS, where the file system ignores it, claude.md or
// .Claude/settings.json is the file an agent tool reads, so a riskier tier never depends on how a name is spelled.
func globAnyFold(patterns []string, p string) bool {
	lp := strings.ToLower(p)
	for _, g := range patterns {
		if core.GlobMatch(strings.ToLower(g), lp) {
			return true
		}
	}
	return false
}

// Classify gives the tier of a change and every reason above T0.
func Classify(c Change, r Rules) (Tier, []Reason) {
	var out []Reason
	add := func(t Tier, why string) { out = append(out, Reason{Tier: t, Why: why}) }
	maxLines := r.MaxLines
	if maxLines <= 0 {
		maxLines = 1500
	}
	lines := 0
	for _, f := range c.Files {
		lines += f.Added + f.Removed
		p := strings.TrimPrefix(f.Path, "./")
		switch {
		case f.Status == 'D' && f.Existed:
			add(T3, "deletes "+p+", which existed before the plan")
		case globAnyFold(t3Globs, p):
			add(T3, "changes "+p+" (CI, agent instructions, hooks or licence)")
		case len(r.ProtectedPaths) > 0 && globAnyFold(r.ProtectedPaths, p):
			add(T3, "changes the protected path "+p)
		case len(r.SecurityGlobs) > 0 && globAnyFold(r.SecurityGlobs, p):
			add(T2, "changes the security path "+p)
		case globAnyFold(t2Globs, p):
			add(T2, "changes the sensitive path "+p)
		case r.IsTest(p) || r.IsDoc(p):
			// T0
		default:
			add(T1, "changes product code "+p)
		}
	}
	switch strings.ToLower(c.Risk) {
	case "high":
		add(T3, "the feature's risk is high")
	case "medium":
		add(T2, "the feature's risk is medium")
	}
	for _, tag := range c.Tags {
		if strings.EqualFold(tag, "migration") || strings.EqualFold(tag, "data-loss") {
			add(T2, "the feature carries the risk tag "+tag)
		}
	}
	if c.DepsChanged {
		add(T2, "a dependency manifest or lockfile changed")
	}
	if lines > maxLines {
		add(T2, fmt.Sprintf("the change is %d lines, over %d", lines, maxLines))
	}
	top := T0
	for _, x := range out {
		if x.Tier > top {
			top = x.Tier
		}
	}
	// Keep only the reasons that set the tier, plus every T2 and T3 reason: a person reads them.
	var keep []Reason
	seenT1 := false
	for _, x := range out {
		if x.Tier == T1 {
			if top == T1 && !seenT1 {
				keep = append(keep, x)
				seenT1 = true
			}
			continue
		}
		keep = append(keep, x)
	}
	return top, keep
}
