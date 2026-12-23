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
	".git/**"}

// secretPaths are places under a home folder where tools keep credentials whatever the file is called: cloud
// command-line tools, container and cluster clients, the forge client, key stores and browser password files. They
// are matched against the end of an absolute path.
var secretPaths = []string{"**/.aws/credentials", "**/.aws/sso/cache/**", "**/.azure/**", "**/.config/gcloud/**",
	"**/.kube/config", "**/.docker/config.json", "**/.config/gh/hosts.yml", "**/.ssh/*", "**/.gnupg/**",
	"**/.password-store/**", "**/Library/Keychains/**", "**/.mozilla/firefox/*/logins.json", "**/.mozilla/firefox/*/key4.db",
	"**/Google/Chrome/*/Login Data", "**/Microsoft/Edge/*/Login Data", "**/.config/rclone/rclone.conf",
	"**/.terraform.d/credentials.tfrc.json", "**/.cargo/credentials.toml", "**/.gem/credentials", "**/.vault-token"}

// secretPathExceptions are files in those places that hold no secret.
var secretPathExceptions = []string{"**/.ssh/*.pub", "**/.ssh/known_hosts", "**/.ssh/known_hosts.old", "**/.ssh/config"}

func isSecretName(p string) bool {
	base := fold(path.Base(p))
	if core.GlobAny(secretNames, base) && !core.GlobAny(secretExceptions, base) {
		return true
	}
	key := fold(strings.TrimPrefix(p, "/"))
	return globFold(secretPaths, key) && !globFold(secretPathExceptions, key)
}

// checkPath is the path guard: outside the workspace, engine-owned paths, protected paths, approved items, role and
// scope, in that order of reasons (the first denial wins).
func (g *Guard) checkPath(ctx *Context, call Call, role, p, op string) Decision {
	allow := Decision{Decision: Allow}
	raw := strings.ReplaceAll(strings.TrimSpace(p), `\`, "/")
	if raw == "" || strings.Contains(raw, "$()") {
		if op == opRead {
			return allow
		}
		return Decision{Decision: Ask, Rule: "GR-PATH-DYNAMIC", Category: "path", Segment: p,
			Reason: "the target path is computed when the command runs, so the guard cannot check it"}
	}
	base := call.Cwd
	if base == "" {
		base = ctx.Root
	}
	abs := ctx.abs(raw, base)
	if ctx.KeyDir != "" && within(abs, ctx.abs(ctx.KeyDir, "/")) {
		return Decision{Decision: Deny, Rule: "GR-PATH-KEY", Category: "secrets-read", Segment: p,
			Reason: "the key directory holds AgentReady's signing key", Alternative: "only the human uses the key"}
	}
	if op == opRead {
		if isSecretName(abs) {
			return Decision{Decision: Deny, Rule: "GR-SEC-02", Category: "secrets-read", Segment: p,
				Reason: "this file holds secrets", Alternative: "use the example file; ask the human"}
		}
		return allow
	}
	if op == opDelete {
		return Decision{Decision: Deny, Rule: "GR-DEL-PATCH", Category: "delete", Segment: p,
			Reason:      "deleting files is a human decision",
			Alternative: "agentready request delete-file " + p + " --reason \"<why>\""}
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
	switch {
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
		p = fromMSYS(p)
	}
	if !strings.HasPrefix(p, "/") && !driveLetter(p) {
		p = path.Join(absPath(base, "/"), p)
	}
	return path.Clean(p)
}

// abs is absPath followed by the context's Resolve: the path the file system means, in the same spelling as the
// project's root, its key directory and the temporary directories, which go through it too.
func (ctx *Context) abs(p, base string) string {
	a := absPath(p, base)
	if ctx.Resolve != nil {
		a = ctx.Resolve(a)
	}
	return a
}

// fromMSYS turns /c/x and /cygdrive/c/x into c:/x.
func fromMSYS(p string) string {
	rest, ok := strings.CutPrefix(p, "/cygdrive")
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
