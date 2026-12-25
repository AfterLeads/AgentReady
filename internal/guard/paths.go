package guard

import (
	"path"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/afterleads/agentready/internal/core"
)

const (
	opRead   = "read"
	opWrite  = "write"
	opDelete = "delete"
)

// secretNames are the file names whose reading the guard denies (secrets-read).
var secretNames = []string{".env", ".env.*", "*.pem", "*.key", "*.p12", "*.pfx", "id_rsa*", "id_ed25519*", "id_ecdsa*",
	"id_dsa*", ".netrc", ".npmrc", ".pypirc", "credentials.json", ".git-credentials", ".pgpass", "*.kdbx", "*.keystore", "*.jks"}
var secretExceptions = []string{".env.example", ".env.sample", ".env.template", ".env.dist", "*.pub"}

// engineOwned are the vault paths only the engine writes (engine-paths), relative to the vault.
var engineOwned = []string{"state/**", "records/**", "views/**", "kit/**", "AGENTREADY.md", "memory/ACTIVE.md", "config.yaml",
	"plans/*/revisions/**", "plans/*/changes/**", ".git/**", "tmp/chat-cards.json"}

// secretPaths are places under a home folder where tools keep credentials whatever the file is called: cloud
// command-line tools, container and cluster clients, the forge client, key stores and browser password files. They
// are matched against the end of an absolute path.
var secretPaths = []string{"**/.aws/credentials", "**/.aws/sso/cache/**", "**/.azure/**", "**/.config/gcloud/**",
	"**/.kube/config", "**/.docker/config.json", "**/.config/gh/hosts.yml", "**/.ssh/*", "**/.gnupg/**",
	"**/.password-store/**", "**/Library/Keychains/**", "**/.mozilla/firefox/*/logins.json", "**/.mozilla/firefox/*/key4.db",
	"**/Google/Chrome/*/Login Data", "**/Microsoft/Edge/*/Login Data", "**/.config/rclone/rclone.conf",
	"**/.terraform.d/credentials.tfrc.json", "**/.cargo/credentials.toml", "**/.gem/credentials", "**/.vault-token",
	// Agent tools: their sign-ins, OpenCode's sessions, and the password of the service all its windows share.
	"**/.local/state/opencode/service.json", "**/.local/share/opencode/auth.json", "**/.local/share/opencode/mcp-auth.json",
	"**/.local/share/opencode/opencode*.db*", "**/AppData/*/opencode/service.json", "**/AppData/*/opencode/auth.json",
	"**/AppData/*/opencode/opencode*.db*", "**/Library/Application Support/opencode/auth.json",
	"**/Library/Application Support/opencode/service.json", "**/.codex/auth.json", "**/.claude/.credentials.json",
	"**/.gemini/oauth_creds.json", "**/.gemini/mcp-oauth-tokens*.json", "**/.config/github-copilot/**",
	"**/AppData/Local/github-copilot/**", "**/.copilot/config.json", "**/.qwen/oauth_creds.json"}

// secretFolders are the folders whose listing or search the guard takes for reading the secrets in them. The agent
// tools' own folders hold much else beside, so only the files named in secretPaths count there.
var secretFolders = func() []string {
	var out []string
	for _, sp := range secretPaths {
		dir := path.Dir(sp)
		if dir == "**" || strings.Contains(dir, "opencode") || strings.HasSuffix(dir, "/.codex") || strings.HasSuffix(dir, "/.claude") ||
			strings.HasSuffix(dir, "/.gemini") || strings.HasSuffix(dir, "/.copilot") || strings.HasSuffix(dir, "/.qwen") {
			continue
		}
		out = append(out, dir)
	}
	return out
}()

// agentSettings are the project files where agent tools read their own hooks, permissions, plugins and MCP servers
// (Claude Code's disableAllHooks, a plugin, a server that runs code). The parts an adapter wrote are engine files;
// any other change to them is the human's to approve.
var agentSettings = []string{".claude/settings.json", ".claude/settings.local.json", ".codex/config.toml", ".codex/hooks.json",
	".cursor/hooks.json", ".cursor/cli.json", ".cursor/mcp.json", ".gemini/settings.json", "opencode.json", "opencode.jsonc",
	".opencode/opencode.json", ".opencode/opencode.jsonc", ".opencode/plugins/**", ".opencode/plugin/**", ".github/hooks/**",
	".clinerules/hooks/**", ".mcp.json", ".vscode/mcp.json", ".roo/mcp.json",
	// Commands, prompts, agents and tools: text the person's own message sends, or code the tool runs for them.
	".opencode/commands/**", ".opencode/command/**", ".opencode/agents/**", ".opencode/agent/**", ".opencode/tools/**", ".opencode/tool/**",
	".claude/commands/**", ".claude/agents/**", ".codex/prompts/**", ".codex/agents/**", ".cursor/commands/**", ".cursor/agents/**",
	".gemini/commands/**", ".github/prompts/**", ".github/agents/**", ".clinerules/workflows/**", ".windsurf/workflows/**"}

// secretPathExceptions are files in those places that hold no secret.
var secretPathExceptions = []string{"**/.ssh/*.pub", "**/.ssh/known_hosts", "**/.ssh/known_hosts.old", "**/.ssh/config"}

func isSecretName(p string) bool {
	base := fold(path.Base(p))
	if core.GlobAny(secretNames, base) && !core.GlobAny(secretExceptions, base) {
		return true
	}
	if strings.ContainsAny(base, "*?[") {
		// A search's file pattern (Grep's glob, rg -g) reads every file it matches, hidden ones included.
		for _, n := range secretNames {
			sample := strings.ReplaceAll(n, "*", "x")
			if ok, _ := path.Match(base, sample); ok && !core.GlobAny(secretExceptions, sample) {
				return true
			}
		}
	}
	key := fold(strings.TrimPrefix(p, "/"))
	if globFold(secretPaths, key) && !globFold(secretPathExceptions, key) {
		return true
	}
	// A folder that holds credentials (~/.ssh, ~/.aws): a search or listing of it reads them.
	return globFold(secretFolders, key)
}

// checkPath is the path guard: outside the workspace, engine-owned paths, protected paths, approved items, role and
// scope, in that order of reasons (the first denial wins).
func (g *Guard) checkPath(ctx *Context, call Call, role, p, op string) Decision {
	allow := Decision{Decision: Allow}
	raw := strings.TrimSpace(p)
	if call.Kind == KindShell {
		// A shell fills in "~", $HOME and other variables: a path is checked as the shell will read it, and one that
		// still holds a variable cannot be checked.
		if r, ok := ctx.expandHome(raw, dialectOf(call)); ok {
			raw = r
		} else {
			raw = "$()"
		}
	}
	raw = strings.ReplaceAll(raw, `\`, "/")
	base := call.Cwd
	if base == "" {
		base = ctx.Root
	}
	if raw == "" || strings.Contains(raw, "$()") || base == unknownDir && !rooted(raw) {
		if op == opRead {
			// The folder is computed, but "$X/.env" is a secret in any folder.
			if _, rest, ok := strings.Cut(strings.ReplaceAll(p, `\`, "/"), "/"); ok && !strings.Contains(rest, "$") && isSecretName("/"+rest) {
				return secretDenial(p)
			}
			return allow
		}
		return Decision{Decision: Ask, Rule: "GR-PATH-DYNAMIC", Category: "path", Segment: p,
			Reason: "the target path is computed when the command runs, so the guard cannot check it"}
	}
	abs := ctx.abs(raw, base)
	if ctx.KeyDir != "" && within(abs, ctx.abs(ctx.KeyDir, "/")) {
		return keyDenial(p)
	}
	if op == opRead {
		if isSecretName(abs) {
			return secretDenial(p)
		}
		return allow
	}
	if op == opDelete {
		return Decision{Decision: Deny, Rule: "GR-DEL-PATCH", Category: "delete", Segment: p,
			Reason:      "deleting files is a human decision",
			Alternative: "agentready request delete-file " + p + " --reason \"<why>\""}
	}
	if ctx.engineFile("/", abs, POSIX) {
		return engineDenial(p, "the human updates AgentReady")
	}
	root := ctx.abs(ctx.Root, "/")
	if !within(abs, root) {
		for _, t := range ctx.Temp {
			if within(abs, ctx.abs(t, "/")) {
				return allow
			}
		}
		return Decision{Decision: Ask, Rule: "GR-PATH-OUTSIDE", Category: "path", Segment: p,
			Reason: "the write is outside the project", Alternative: "write inside the project"}
	}
	// rel keeps the path's own spelling for messages; key is what the checks compare, folded to lower case where the
	// file system ignores case, so that .GIT/hooks or Config.YAML cannot slip past a check written in lower case.
	rel := strings.TrimPrefix(abs[len(root):], "/")
	vault := fold(strings.Trim(filepath.ToSlash(ctx.VaultDir), "/"))
	if vault == "" {
		vault = ".agentready"
	}
	key := fold(rel)
	// A worktree under the vault is a working tree of its own: judge the path inside it like a project path.
	if rest, ok := strings.CutPrefix(key, vault+"/worktrees/"); ok {
		if i := strings.IndexByte(rest, '/'); i >= 0 {
			key = rest[i+1:]
			rel = rel[len(rel)-len(key):]
		}
	}
	if call.Kind == KindShell && strings.ContainsAny(key, "*?[") {
		judge := ctx.patternWrite
		if strings.Contains(key, anyDepth) {
			judge = ctx.deepWrite
		}
		if d, ok := judge(p, key, vault); ok {
			return d
		}
	}
	switch {
	case key == vault:
		return engineDenial(p, "the matching command; agentready help lists them")
	case key == ".git/hooks" || strings.HasPrefix(key, ".git/hooks/"):
		return Decision{Decision: Deny, Rule: "GR-HOOK-05", Category: "hook-bypass", Segment: p,
			Reason: "the git hooks are AgentReady's checks", Alternative: "agentready hooks repair"}
	case key == ".git" || strings.HasPrefix(key, ".git/"):
		return Decision{Decision: Deny, Rule: "GR-PATH-GIT", Category: "engine-paths", Segment: p,
			Reason: "git's own files change only through git commands", Alternative: "use the git command for it"}
	case key == fold("AGENTREADY.md"):
		return engineDenial(p, "agentready kit export")
	}
	for _, a := range ctx.AdapterFiles {
		if core.GlobMatch(fold(a), key) {
			return engineDenial(p, "agentready adapter update <tool>")
		}
	}
	if vr, ok := strings.CutPrefix(key, vault+"/"); ok {
		if globFold(engineOwned, vr) && !core.GlobMatch("kit/overrides/**", vr) {
			alt := "the matching command; agentready help lists them"
			switch {
			case vr == "config.yaml":
				alt = "agentready request policy --reason \"<why>\" (a human approves policy changes)"
			case strings.HasPrefix(vr, "kit/"):
				alt = "edit kit/overrides/ instead; agentready kit export renders the rest"
			case vr == "tmp/chat-cards.json":
				alt = "write your own files under " + vault + "/tmp/ by other names"
			case vr == fold("memory/ACTIVE.md"):
				alt = "agentready memory note \"<text>\""
			}
			return engineDenial(p, alt)
		}
		if strings.HasPrefix(vr, "tmp/") {
			return allow
		}
	}
	if globFold(ctx.ProtectedPaths, key) {
		return Decision{Decision: Deny, Rule: "GR-PATH-PROTECTED", Category: "protected", Segment: p,
			Reason:      "the path is protected by guard.protected_paths",
			Alternative: "agentready request command --reason \"<why>\" -- <the command that makes the change>; a human decides"}
	}
	if it, ok := approvedItem(ctx.Approved, rel); ok && !it.ChangeOpen {
		return Decision{Decision: Deny, Rule: "GR-APPROVED", Category: "approved-items", Segment: p,
			Reason:      "the item is approved and no change request is open for plan " + it.Plan,
			Alternative: "agentready pcr open --plan " + it.Plan + " --reason \"<why>\""}
	}
	if role == Tester {
		if strings.HasPrefix(key, vault+"/") || !globFold(ctx.TestGlobs, key) {
			d := roleDenial(role, "edit files other than tests")
			d.Segment = p
			d.Alternative = "write acceptance tests in test files only; report what the product needs"
			return d
		}
		return allow
	}
	if role == Reviewer || role == Explorer {
		d := roleDenial(role, "edit files")
		d.Segment = p
		if role == Reviewer {
			d.Alternative = "record a finding: agentready review finding add …; notes go through agentready memory note"
		}
		return d
	}
	if globFold(agentSettings, key) {
		return Decision{Decision: Ask, Rule: "GR-AGENT-03", Category: "agent-bypass", Segment: p,
			Reason:      "the file is part of the agent tool's own setup (hooks, permissions, plugins, MCP servers, commands or agents), which can switch AgentReady's guard off or speak for the person",
			Alternative: "ask the human to change the tool's settings"}
	}
	if len(ctx.Scope) > 0 && !strings.HasPrefix(key, vault+"/") && !globFold(ctx.Scope, key) {
		if ctx.ScopeEnforcement == "block" {
			return Decision{Decision: Deny, Rule: "GR-SCOPE", Category: "scope", Segment: p,
				Reason:      rel + " is outside the active scope (" + strings.Join(ctx.Scope, ", ") + ")",
				Alternative: "ask for more scope: agentready request scope " + rel + " --reason \"<why>\""}
		}
		return Decision{Decision: Allow, Warnings: []string{rel + " is outside the active scope (" +
			strings.Join(ctx.Scope, ", ") + "); to widen it: agentready request scope " + rel + " --reason \"<why>\""}}
	}
	return allow
}

// patternWrite judges a write whose path is a shell pattern: it can name a guarded file as well as any other.
func (ctx *Context) patternWrite(p, key, vault string) (Decision, bool) {
	meets := func(patterns []string) bool {
		for _, pt := range patterns {
			if globsMeet(key, fold(pt)) {
				return true
			}
		}
		return false
	}
	owned := make([]string, 0, len(engineOwned))
	for _, pt := range engineOwned {
		if !strings.HasPrefix(key, vault+"/kit/overrides/") {
			owned = append(owned, vault+"/"+pt)
		}
	}
	named := "; write to the files you mean by name"
	switch {
	case meets([]string{".git/hooks/**"}):
		return Decision{Decision: Deny, Rule: "GR-HOOK-05", Category: "hook-bypass", Segment: p,
			Reason: "the pattern matches the git hooks, which are AgentReady's checks", Alternative: "agentready hooks repair" + named}, true
	case meets([]string{".git/**"}):
		return Decision{Decision: Deny, Rule: "GR-PATH-GIT", Category: "engine-paths", Segment: p,
			Reason: "the pattern matches git's own files, which change only through git commands", Alternative: "use the git command for it"}, true
	case meets(owned) || meets([]string{"AGENTREADY.md"}) || meets(ctx.AdapterFiles):
		d := engineDenial(p, "write to the files you mean by name")
		d.Reason = "the pattern matches files that AgentReady writes itself"
		return d, true
	case meets(ctx.ProtectedPaths):
		return Decision{Decision: Deny, Rule: "GR-PATH-PROTECTED", Category: "protected", Segment: p,
			Reason:      "the pattern matches a path protected by guard.protected_paths",
			Alternative: "write to the files you mean by name"}, true
	case meets(agentSettings):
		return Decision{Decision: Ask, Rule: "GR-AGENT-03", Category: "agent-bypass", Segment: p,
			Reason: "the pattern matches files of the agent tool's own setup", Alternative: "write to the files you mean by name"}, true
	}
	return Decision{}, false
}

// holdsEngine judges moving a folder away, or filling it with files the guard does not see: with it go the engine's
// files, git's or the agent tools' setup that lie in it. root is set when the folder is the project itself.
func (ctx *Context) holdsEngine(call Call, p string) (d Decision, root, ok bool) {
	abs, known := ctx.placed(call, p)
	if !known || strings.Contains(p, anyDepth) {
		return d, false, false // what a search finds is judged by its name
	}
	top := ctx.abs(ctx.Root, "/")
	if within(top, abs) {
		return engineDenial(p, "move or copy the files you mean by name"), true, true
	}
	if !within(abs, top) {
		return d, false, false
	}
	key := fold(strings.TrimPrefix(abs[len(top):], "/"))
	vault := fold(strings.Trim(filepath.ToSlash(ctx.VaultDir), "/"))
	if vault == "" {
		vault = ".agentready"
	}
	if strings.HasPrefix(key, vault+"/worktrees/") {
		return d, false, false
	}
	under := func(patterns []string, prefix string) bool {
		for _, pt := range patterns {
			if globsMeet(key+"/"+anyDepth, prefix+fold(pt)) {
				return true
			}
		}
		return false
	}
	switch {
	case key == vault || under(engineOwned, vault+"/") && !strings.HasPrefix(key, vault+"/kit/overrides"), under([]string{".git/**"}, ""), under(ctx.AdapterFiles, ""):
		d = engineDenial(p, "move or copy the files you mean by name")
		d.Reason = "the folder holds files AgentReady writes itself"
		return d, false, true
	case under(agentSettings, ""):
		return Decision{Decision: Ask, Rule: "GR-AGENT-03", Category: "agent-bypass", Segment: p,
			Reason: "the folder holds the agent tool's own setup", Alternative: "move or copy the files you mean by name"}, false, true
	}
	return d, false, false
}

// globsMeet reports whether some path matches both patterns. The first is a shell's, whose wildcards pass over names
// that start with a dot, "**" too; "**" matches any number of names in the second, and anyDepth in the first.
func globsMeet(shell, pattern string) bool {
	a, b := strings.Split(shell, "/"), strings.Split(pattern, "/")
	// meet[j] is whether a[i:] and b[j:] have a path in common, computed from the ends.
	next := make([]bool, len(b)+1)
	for i := len(a); i >= 0; i-- {
		cur := make([]bool, len(b)+1)
		for j := len(b); j >= 0; j-- {
			switch {
			case i == len(a) && j == len(b):
				cur[j] = true
			case i < len(a) && (a[i] == anyDepth || a[i] == "**"):
				cur[j] = next[j] || j < len(b) && cur[j+1] && (a[i] == anyDepth || !strings.HasPrefix(b[j], "."))
			case j < len(b) && b[j] == "**":
				cur[j] = cur[j+1] || i < len(a) && next[j]
			case i < len(a) && j < len(b):
				// The names a search finds start with a dot too.
				cur[j] = next[j+1] && (i > 0 && a[i-1] == anyDepth && namesMeet("x"+a[i], "x"+b[j]) || namesMeet(a[i], b[j]))
			}
		}
		next = cur
	}
	return next[0]
}

// namesMeet is globsMeet for one name. A bracket stands for any one character.
func namesMeet(shell, pattern string) bool {
	if shell != "" && pattern != "" && strings.IndexByte("*?[", shell[0]) >= 0 && pattern[0] == '.' {
		return false
	}
	simple := func(s string) []rune {
		var out []rune
		for i := 0; i < len(s); i++ {
			if s[i] == '[' {
				if end := strings.IndexByte(s[i+1:], ']'); end > 0 {
					out, i = append(out, '?'), i+1+end
					continue
				}
			}
			out = append(out, rune(s[i]))
		}
		return out
	}
	a, b := simple(shell), simple(pattern)
	next := make([]bool, len(b)+1)
	for i := len(a); i >= 0; i-- {
		cur := make([]bool, len(b)+1)
		for j := len(b); j >= 0; j-- {
			switch {
			case i == len(a) && j == len(b):
				cur[j] = true
			case i < len(a) && a[i] == '*':
				cur[j] = next[j] || j < len(b) && cur[j+1]
			case j < len(b) && b[j] == '*':
				cur[j] = cur[j+1] || i < len(a) && next[j]
			case i < len(a) && j < len(b):
				cur[j] = next[j+1] && (a[i] == b[j] || a[i] == '?' || b[j] == '?')
			}
		}
		next = cur
	}
	return next[0]
}

func secretDenial(p string) Decision {
	return Decision{Decision: Deny, Rule: "GR-SEC-02", Category: "secrets-read", Segment: p,
		Reason: "this file holds secrets", Alternative: "use the example file; ask the human"}
}

func keyDenial(p string) Decision {
	return Decision{Decision: Deny, Rule: "GR-PATH-KEY", Category: "secrets-read", Segment: p,
		Reason: "the key directory holds AgentReady's signing key", Alternative: "only the human uses the key"}
}

// namesKeyDir reports whether a command's text names the key directory by its absolute path, in whatever program,
// script or argument it appears.
func namesKeyDir(ctx *Context, command string) bool {
	if ctx.KeyDir == "" {
		return false
	}
	key := strings.TrimSuffix(fold(absPath(ctx.KeyDir, "/")), "/")
	text := fold(strings.ReplaceAll(command, `\`, "/"))
	for i := strings.Index(text, key); i >= 0; {
		end := i + len(key)
		if end == len(text) || !nameRune(rune(text[end]), true) && text[end] != '-' && text[end] != '.' {
			return true // the folder itself, not a longer name that starts the same
		}
		j := strings.Index(text[i+1:], key)
		if j < 0 {
			break
		}
		i += 1 + j
	}
	return false
}

// keyWord returns the first argument of a segment that names a path in the key directory ("~/…", $HOME/…, a
// relative path, or the value of an option such as --file=…), or "".
func (ctx *Context) keyWord(cwd string, s Segment) string {
	if ctx.KeyDir == "" {
		return ""
	}
	key := ctx.abs(ctx.KeyDir, "/")
	for _, w := range append(append([]string{}, s.Args...), s.Values...) {
		cands := []string{w}
		if _, v, ok := strings.Cut(w, "="); ok {
			cands = append(cands, v)
		}
		for _, c := range cands {
			p, ok := ctx.expandHome(strings.TrimSpace(c), s.Dialect)
			if !ok || p == "" || cwd == unknownDir && !rooted(p) {
				continue
			}
			base := cwd
			if base == "" || base == unknownDir {
				base = ctx.Root
			}
			if within(ctx.abs(p, base), key) {
				return w
			}
		}
	}
	return ""
}

// vaultRepo denies a git command that changes the vault's own repository: run in the vault (after a cd, or with
// -C, --git-dir or --work-tree), it could restore, commit or revert the engine's files around its checks. A feature
// worktree under the vault is a working tree of its own and passes.
func (ctx *Context) vaultRepo(cwd string, s Segment) (Decision, bool) {
	if cwd == "" {
		cwd = ctx.Root
	}
	vault := strings.Trim(filepath.ToSlash(ctx.VaultDir), "/")
	if vault == "" {
		vault = ".agentready"
	}
	root := ctx.abs(ctx.Root, "/")
	inVault := func(dir string) bool {
		if dir == unknownDir || !within(dir, root) {
			return false
		}
		rel := fold(strings.TrimPrefix(dir[len(root):], "/"))
		v := fold(vault)
		if rel != v && !strings.HasPrefix(rel, v+"/") {
			return false
		}
		rest := strings.TrimPrefix(strings.TrimPrefix(rel, v), "/")
		wt, name, _ := strings.Cut(rest, "/")
		return wt != "worktrees" || name == ""
	}
	dir := cwd
	if dir != unknownDir {
		dir = ctx.abs(dir, "/")
	}
	dirs := []string{dir}
	for _, g := range s.gitDirs {
		p, ok := ctx.expandHome(g.dir, s.Dialect)
		switch {
		case !ok || dir == unknownDir && !rooted(p):
			continue
		case g.opt == "-C":
			dir = ctx.abs(p, dir)
			dirs = append(dirs, dir)
		default:
			dirs = append(dirs, ctx.abs(p, dir))
		}
	}
	for _, d := range dirs {
		if inVault(d) {
			return engineDenial(s.Text, "the matching command (agentready help lists them); the vault's own history changes only through them"), true
		}
	}
	return Decision{}, false
}

func engineDenial(p, alt string) Decision {
	return Decision{Decision: Deny, Rule: "GR-PATH-ENGINE", Category: "engine-paths", Segment: p,
		Reason: "AgentReady writes this file itself", Alternative: alt}
}

// foldCase is true where the usual file system ignores the case of names (Windows, macOS): the guard then compares
// paths without case, so that a different spelling of a protected path names the same file. msysPaths is true on
// Windows, where Git Bash and Cygwin write C:\x as /c/x or /cygdrive/c/x. Tests set both to check other systems.
var (
	foldCase  = runtime.GOOS == "windows" || runtime.GOOS == "darwin"
	msysPaths = runtime.GOOS == "windows"
)

// fold lowers the ASCII letters of s where foldCase is set. Only ASCII letters change, so a folded path keeps the
// byte length of the original and the two can be cut at the same places.
func fold(s string) string {
	if !foldCase {
		return s
	}
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, s)
}

func globFold(patterns []string, p string) bool {
	if !foldCase {
		return core.GlobAny(patterns, p)
	}
	for _, pt := range patterns {
		if core.GlobMatch(fold(pt), p) {
			return true
		}
	}
	return false
}

func approvedItem(items map[string]ApprovedItem, rel string) (ApprovedItem, bool) {
	if it, ok := items[rel]; ok || !foldCase {
		return it, ok
	}
	for k, it := range items {
		if strings.EqualFold(k, rel) {
			return it, true
		}
	}
	return ApprovedItem{}, false
}

// absPath is p as a clean absolute slash path, joined to base when it is relative. A path that starts with a slash
// is absolute on every system: on Windows it names the current drive (or, with two slashes, a network share), never
// a folder of the project. A drive path (C:/x, c:x) is absolute too, and on Windows /c/x and /cygdrive/c/x are C:/x.
func absPath(p, base string) string {
	p = strings.ReplaceAll(strings.TrimSpace(p), `\`, "/")
	if msysPaths {
		p = windowsNames(fromMSYS(p))
	}
	if !strings.HasPrefix(p, "/") && !driveLetter(p) {
		p = path.Join(absPath(base, "/"), p)
	}
	return path.Clean(p)
}

// windowsNames writes each name of a path as Windows opens it: a name loses its trailing dots and spaces
// ("config.yaml." is config.yaml) and a stream suffix ("config.yaml::$DATA" is the file's own content), so another
// spelling of a protected file is still that file. A drive letter keeps its colon.
func windowsNames(p string) string {
	parts := strings.Split(p, "/")
	for i, e := range parts {
		if i == 0 && driveLetter(e) {
			continue
		}
		if j := strings.IndexByte(e, ':'); j >= 0 {
			e = e[:j]
		}
		if e != "." && e != ".." {
			e = strings.TrimRight(e, ". ")
		}
		parts[i] = e
	}
	return strings.Join(parts, "/")
}

// abs is absPath followed by the context's Resolve: the path the file system means, in the same spelling as the
// project's root, its key directory and the temporary directories, which go through it too.
func (ctx *Context) abs(p, base string) string {
	a := absPath(p, base)
	if ctx.Resolve == nil {
		return a
	}
	if ctx.known == nil {
		return ctx.Resolve(a)
	}
	r, ok := ctx.known.paths[a]
	if !ok {
		r = ctx.Resolve(a)
		ctx.known.paths[a] = r
	}
	return r
}

// fromMSYS turns /c/x, /cygdrive/c/x and WSL's /mnt/c/x into c:/x.
func fromMSYS(p string) string {
	rest, ok := strings.CutPrefix(p, "/cygdrive")
	if !ok {
		rest, ok = strings.CutPrefix(p, "/mnt") // WSL
	}
	if !ok {
		rest = p
	}
	if len(rest) >= 2 && rest[0] == '/' && isLetter(rest[1]) && (len(rest) == 2 || rest[2] == '/') {
		return string(rest[1]) + ":/" + strings.TrimPrefix(rest[2:], "/")
	}
	return p
}

func isLetter(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }

func driveLetter(p string) bool { return len(p) > 1 && p[1] == ':' && isLetter(p[0]) }

// within reports whether p is dir or lies under it, without case where the file system ignores it.
func within(p, dir string) bool {
	p, dir = fold(p), fold(dir)
	return p == dir || strings.HasPrefix(p, strings.TrimSuffix(dir, "/")+"/")
}

// SecretNames returns the file names whose reading the guard denies and the names it lets through anyway, for the
// tool permission rules adapters generate from the same policy.
func SecretNames() (names, exceptions []string) {
	return append([]string{}, secretNames...), append([]string{}, secretExceptions...)
}

// EngineOwned returns the vault paths only the engine writes, relative to the vault.
func EngineOwned() []string { return append([]string{}, engineOwned...) }
