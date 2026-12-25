package guard

import (
	"path"
	"strings"
)

// anyDepth stands in a path for any number of folders, hidden ones included: what find and a recursive program reach
// below a folder. A shell's own "**" passes over hidden folders.
const anyDepth = "***"

// deepRead is a folder that a command reads with everything below it.
type deepRead struct {
	root   string
	hidden bool // hidden files and folders below it too
}

// findStarts returns the folders find looks in and the tests after them.
func findStarts(args []string) (starts, tests []string) {
	i := 0
	for i < len(args) && len(args[i]) > 1 && args[i][0] == '-' && strings.Trim(args[i][1:], "HLP") == "" || i < len(args) && strings.HasPrefix(args[i], "-O") {
		i++
	}
	for i < len(args) && !strings.HasPrefix(args[i], "-") && args[i] != "(" && args[i] != "!" {
		starts = append(starts, args[i])
		i++
	}
	if len(starts) == 0 {
		starts = []string{"."}
	}
	return starts, args[i:]
}

// findFiles are the paths that stand for what find gives the commands after it; sensitive is set when it looks in a
// hidden folder or for a secret file's name.
func findFiles(args []string) (files []string, sensitive bool) {
	if f, ok := findSensitive(args); ok {
		return []string{f}, true
	}
	starts, tests := findStarts(args)
	var names []string
	depth, not := anyDepth, false
	for i := 0; i < len(tests); i++ {
		t := tests[i]
		next := ""
		if i+1 < len(tests) {
			next = tests[i+1]
		}
		switch t {
		case "!", "-not":
			not = true
			continue
		case "-exec", "-execdir", "-ok", "-okdir":
			i = len(tests)
		case "-name", "-iname":
			if !not {
				names = append(names, next)
			}
			i++
		case "-path", "-wholename", "-ipath", "-iwholename":
			if (not || contains(tests, "-prune")) && contains([]string{"*/.*", "./.*", `*/\.*`, "*/.*/*", "./.*/*", ".*"}, next) {
				depth = "**" // the hidden folders are left out
			}
			i++
		case "-type":
			if next == "d" {
				return nil, false // folders, whose content stays
			}
			i++
		case "-maxdepth":
			if next == "0" || next == "1" {
				depth = ""
			}
			i++
		}
		not = false
	}
	if len(names) == 0 {
		names = []string{""}
	}
	for _, s := range starts {
		for _, n := range names {
			f := strings.TrimSuffix(s, "/")
			if depth != "" {
				f += "/" + depth
			}
			if n != "" {
				f += "/" + n
			} else if depth == "" {
				f += "/*"
			}
			if len(files) < 20 {
				files = append(files, f)
			}
		}
	}
	return files, false
}

// plainPath reports whether a path can stand in a command line without quotes.
func plainPath(p string) bool {
	return p != "" && strings.IndexFunc(p, func(r rune) bool { return !nameRune(r, true) && !strings.ContainsRune("./*?-[]~$@+:\\%,", r) }) < 0
}

// with fills the files a program works on into the command it runs for them: at the mark, or behind the words. The
// name of the program, and the word that decides what it does, stay unknown.
func with(words []string, mark string, files []string) [][]string {
	if len(words) == 0 {
		return nil
	}
	prog := normProgram(words[0], POSIX)
	if mark == "" {
		return [][]string{append(append([]string{}, words...), files...)}
	}
	var out [][]string
	for _, f := range files {
		if !plainPath(f) {
			f = computedText
		}
		w := make([]string, len(words))
		for i, x := range words {
			by := f
			if i == 0 || i == 1 && (decisive[prog] || prog == "eval") {
				by = computedText
			}
			w[i] = strings.ReplaceAll(x, mark, by)
		}
		out = append(out, w)
	}
	return out
}

// deepOf are the folders a command reads with everything below them, beside those its own reader found.
func deepOf(s Segment) []deepRead {
	var out []deepRead
	add := func(roots []string, hidden bool) {
		for _, r := range roots {
			out = append(out, deepRead{r, hidden})
		}
	}
	long := func(names ...string) bool {
		for _, a := range s.Args {
			if contains(names, a) {
				return true
			}
		}
		return false
	}
	switch s.Program {
	case "grep", "egrep", "fgrep", "zgrep", "rg", "ag", "ack":
		files := searchedFiles(s)
		recursive, hidden := true, true
		if strings.HasSuffix(s.Program, "grep") {
			recursive = hasLetter(s.argv, "rR", patternReaders[s.Program]) || long("--recursive", "--dereference-recursive", "--directories=recurse") || contains(after(s.argv, "-d", "--directories"), "recurse")
		} else {
			hidden = hasLetter(s.argv, "u.", patternReaders[s.Program]) || long("--hidden", "--unrestricted", "--no-ignore")
		}
		if len(files) == 0 && (strings.HasSuffix(s.Program, "grep") || !s.pipe) {
			files = []string{"."} // grep -r looks there whatever it is fed, the others read what they are fed
		}
		if recursive {
			add(files, hidden)
		}
	case "cp", "rsync", "scp", "copy-item", "xcopy", "robocopy", "diff":
		recursive := hasLetter(s.Args, "rRa", "tS") || long("--recursive", "--archive")
		for _, a := range s.Args {
			l := strings.ToLower(a)
			recursive = recursive || l == "/s" || l == "/e" || l == "/mir" || len(l) > 2 && strings.HasPrefix("-recurse", l)
		}
		if recursive {
			add(s.Reads, true)
		}
	case "compress-archive", "7z", "7za":
		add(s.Reads, true)
	}
	for _, r := range s.Reads {
		if root, rest, ok := strings.Cut(r, "/"+anyDepth); ok && rest == "" {
			out = append(out, deepRead{root + "/", true})
		}
	}
	return out
}

// secretRoots are the folders that hold secrets on this computer: the key directory and those of the known tools
// under the home folder.
func (ctx *Context) secretRoots() []string {
	if ctx.known != nil && ctx.known.roots != nil {
		return ctx.known.roots
	}
	out := []string{}
	if ctx.KeyDir != "" {
		out = append(out, ctx.abs(ctx.KeyDir, "/"))
	}
	if ctx.Home != "" {
		home := ctx.abs(ctx.Home, "/")
		for _, sp := range secretPaths {
			dir := strings.TrimPrefix(path.Dir(sp), "**/")
			if i := strings.Index(dir, "/*"); i >= 0 {
				dir = dir[:i]
			}
			if dir != "**" && !contains(out, home+"/"+dir) {
				out = append(out, home+"/"+dir)
			}
		}
	}
	if ctx.known != nil {
		ctx.known.roots = out
	}
	return out
}

// deepSecret asks about reading a folder with everything below it when secrets of the person lie there.
func (ctx *Context) deepSecret(call Call, r deepRead) (Decision, bool) {
	abs, ok := ctx.placed(call, r.root)
	if !ok {
		return Decision{}, false
	}
	if strings.ContainsAny(abs, "*?[") {
		if ctx.known.above == nil {
			seen := map[string]bool{}
			for _, s := range ctx.secretRoots() { // the folder itself, whose content the pattern can name, and those above it
				for ; !seen[s]; s = path.Dir(s) {
					seen[s] = true
					ctx.known.above = append(ctx.known.above, fold(s))
				}
			}
		}
		key := fold(abs)
		any := strings.Contains(key, "**")
		for _, at := range ctx.known.above {
			if (any || strings.Count(key, "/") == strings.Count(at, "/")) && globsMeet(key, at) {
				return deepQuestion(r.root), true
			}
		}
		return Decision{}, false
	}
	for _, secret := range ctx.secretRoots() {
		if within(secret, abs) && !within(abs, secret) && (r.hidden || !hiddenFolder(secret[len(strings.TrimSuffix(abs, "/")):])) {
			return deepQuestion(r.root), true
		}
	}
	return Decision{}, false
}

func deepQuestion(root string) Decision {
	return Decision{Decision: Ask, Rule: "GR-SEC-03", Category: "secrets-read", Segment: root,
		Reason:      "the command reads a whole folder, and secrets such as sign-ins or AgentReady's signing key lie below it",
		Alternative: "read the files or folders you mean by name"}
}

// placed returns the absolute path a word of a shell command names; ok is false when it is computed.
func (ctx *Context) placed(call Call, p string) (string, bool) {
	raw, ok := ctx.expandHome(strings.TrimSpace(p), dialectOf(call))
	base := call.Cwd
	if base == "" {
		base = ctx.Root
	}
	if !ok || raw == "" || base == unknownDir && !rooted(raw) {
		return "", false
	}
	return ctx.abs(raw, base), true
}

// patternRead judges a file pattern that a command reads: by the folder it looks in when it names no file ("*"), and
// by the secret places it can reach. done is set when there is nothing else to check.
func (ctx *Context) patternRead(call Call, p string) (d Decision, done bool) {
	allow := Decision{Decision: Allow}
	if !strings.ContainsAny(p, "*?[") {
		return allow, false
	}
	any := wildcardOnly(p)
	abs, ok := ctx.placed(call, p)
	if !ok {
		return allow, any && !isSecretName("/"+strings.TrimLeft(path.Dir(strings.ReplaceAll(p, `\`, "/")), "$~."))
	}
	if strings.Contains(p, anyDepth) {
		root, name, _ := strings.Cut(abs, "/"+anyDepth)
		if isSecretName(root) {
			return secretDenial(p), true
		}
		if name == "" || ctx.wide(root) == "" {
			return allow, true // deepOf asks about the first
		}
		for _, sp := range secretPaths {
			if strings.Trim(path.Base(sp), "*") != "" && globsMeet(fold(abs), fold(sp)) {
				return secretDenial(p), true
			}
		}
		return allow, true
	}
	key := fold(abs)
	if ctx.KeyDir != "" && globsMeet(key, fold(ctx.abs(ctx.KeyDir, "/"))+"/*") {
		return keyDenial(p), true
	}
	if any {
		key = path.Dir(key)
		if !strings.ContainsAny(key, "*?[") {
			if isSecretName(key) {
				return secretDenial(p), true
			}
			return allow, true
		}
	}
	places := secretPaths
	if any {
		places = secretFolders
	}
	for _, sp := range places {
		if fold(sp) != "" && sharesName(key, fold(sp)) && globsMeet(key, fold(sp)) {
			return secretDenial(p), true
		}
	}
	return allow, any
}

// wide returns the secret folder that lies below a folder, or "".
func (ctx *Context) wide(root string) string {
	for _, s := range ctx.secretRoots() {
		if within(s, root) {
			return s
		}
	}
	return ""
}

// sharesName reports whether a pattern of secret files goes through a hidden folder, or shares a written-out name with
// a shell's pattern: "*/*/*" can match "Library/Keychains/x" in any folder, which says nothing.
func sharesName(key, secret string) bool {
	parts := strings.Split(key, "/")
	for _, e := range strings.Split(secret, "/") {
		if len(e) > 1 && e[0] == '.' || !strings.ContainsAny(e, "*?[") && contains(parts, e) {
			return true
		}
	}
	return false
}

// hookFiles are the hooks git runs.
var hookFiles = []string{".git/hooks/pre-commit", ".git/hooks/commit-msg", ".git/hooks/prepare-commit-msg", ".git/hooks/pre-push", ".git/hooks/pre-merge-commit",
	".git/hooks/reference-transaction", ".git/hooks/post-checkout", ".git/hooks/post-merge", ".git/hooks/post-commit", ".git/hooks/pre-rebase"}

// deepWrite judges changing the files that a search below a folder finds, by the name it looks for: a guarded file's
// own name is a write to that file, and a search without a name finds AgentReady's and git's files too.
func (ctx *Context) deepWrite(p, key, vault string) (Decision, bool) {
	root, name, _ := strings.Cut(key, anyDepth)
	name = strings.TrimPrefix(name, "/")
	if strings.HasPrefix(root, vault+"/") && !strings.HasPrefix(root, vault+"/worktrees/") || strings.HasPrefix(root, ".git/") {
		return ctx.patternWrite(p, key, vault) // a search in the engine's or git's own folder
	}
	show := strings.ReplaceAll(p, anyDepth, "…")
	meets := func(pt string) bool { return globsMeet(key, fold(pt)) }
	ask := func(reason string) (Decision, bool) {
		return Decision{Decision: Ask, Rule: "GR-PATH-FILL", Category: "engine-paths", Segment: show, Reason: reason,
			Alternative: "name the files you mean, or look only in the folders of the source"}, true
	}
	if name == "" {
		for _, pt := range append([]string{vault + "/state/**", ".git/**", vault + "/config.yaml"}, ctx.AdapterFiles...) {
			if meets(pt) {
				return ask("the command changes every file it finds, AgentReady's and git's own among them")
			}
		}
	} else if !strings.HasPrefix(root, vault+"/kit/overrides/") {
		literal := !strings.ContainsAny(name, "*?[")
		var files []string
		for _, pt := range engineOwned {
			if !strings.Contains(pt, "*") {
				files = append(files, vault+"/"+pt)
			}
		}
		files = append(files, "AGENTREADY.md")
		if literal {
			files = append(append(append(files, ".git/config"), hookFiles...), ctx.AdapterFiles...)
		}
		for _, f := range files {
			switch {
			case !meets(f):
			case !literal:
				return ask("the command changes every file of that kind, and AgentReady's own are among them")
			case strings.HasPrefix(f, ".git/hooks/"):
				return Decision{Decision: Deny, Rule: "GR-HOOK-05", Category: "hook-bypass", Segment: show,
					Reason: "the git hooks are AgentReady's checks", Alternative: "agentready hooks repair"}, true
			case strings.HasPrefix(f, ".git/"):
				return Decision{Decision: Deny, Rule: "GR-PATH-GIT", Category: "engine-paths", Segment: show,
					Reason: "git's own files change only through git commands", Alternative: "use the git command for it"}, true
			default:
				d := engineDenial(show, "name the files you mean, or look only in the folders of the source")
				d.Reason = "the command also finds " + f + ", which AgentReady writes itself"
				return d, true
			}
		}
	}
	for _, pt := range ctx.ProtectedPaths {
		if meets(pt) {
			return Decision{Decision: Ask, Rule: "GR-PATH-PROTECTED", Category: "protected", Segment: show,
				Reason: "the command can change files protected by guard.protected_paths", Alternative: "name the files you mean"}, true
		}
	}
	return Decision{}, false
}
