package guard

import (
	"path"
	"strings"
)

// engineName is the program name the rules know the engine by.
const engineName = "agentready"

// recordID is an identifier of the engine's own records (AR-APR-0001), which the person's commands take.
var recordID = newPattern(`(?i)^AR-[A-Z]+-[0-9]+$`)

// scriptFile matches a program that is a script by its name, such as "./manage.py", whose words are its own.
var scriptFile = newPattern(`(?i)\.(py|sh|bash|js|mjs|ts|rb|pl|php|ps1)$`)

// textPrograms only print, search or store the words after them, so "echo approve AR-APR-0001" is text and not the
// engine under another name. The agent tools are here too: their rules judge such words as a chat message.
var textPrograms = set("echo", "printf", "write-output", "write-host", "grep", "egrep", "fgrep", "rg", "ag", "ack", "git", "gh", "glab",
	"cat", "ls", "find", "fd", "man", "less", "head", "tail", "touch", "mkdir", "test", "[", "[[", "read", "set", "export", "say",
	"notify-send", "logger", "wall", "jq", "yq", "awk", "sed", "expr", "true", "false", ":", "select-string", "findstr", "help", "xargs",
	"tmux", "screen", "npm", "yarn", "pnpm", "bun", "make", "just", "task", "docker", "podman", "kubectl", "ssh", "curl", "wget")

// engineShape reports whether a program under another name gets the engine's own arguments: a copy or a link of the
// binary answers to them whatever it is called. Words that other tools could take too count only when the program is
// given by its path.
func engineShape(prog, raw string, args []string) bool {
	if textPrograms[prog] || agentToolName(prog) != "" || len(args) == 0 {
		return false
	}
	seg := Segment{Program: engineName, Args: engineArgs(args), Dialect: POSIX}
	stripValues(&seg)
	pos := seg.Positional()
	if len(pos) == 0 {
		return false
	}
	has := func(flags ...string) bool {
		for _, f := range flags {
			if contains(seg.Args, f) || contains(seg.Args, f+"=…") {
				return true
			}
		}
		return false
	}
	second := ""
	if len(pos) > 1 {
		second = pos[1]
	}
	switch pos[0] {
	case "hook":
		if second == "agent" && has("--event", "--tool") {
			return true
		}
	case "approve", "deny", "resolve":
		for _, p := range pos[1:] {
			if recordID.MatchString(p) {
				return true
			}
		}
	}
	if !strings.ContainsAny(raw, `/\`) || scriptFile.MatchString(raw) {
		return false
	}
	switch pos[0] {
	case "ui":
		// Other programs have a "ui" too: only one called by a full path outside the project is taken for the engine.
		return strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "~") || driveLetter(raw)
	case "approve", "deny", "resolve", "uninstall", "stop", "hook", "hooks", "key", "mandate", "lazy", "interview", "production",
		"adapter", "vault", "check", "evidence", "mcp", "remote":
		return engineClass(seg) == classHuman && (len(pos) > 1 || has("--clear"))
	}
	return false
}

// enginePackage reports whether a Go package path is the engine's own command.
func enginePackage(pkg string) bool {
	pkg, _, _ = strings.Cut(pkg, "@")
	pkg = strings.TrimSuffix(path.Clean(pkg), "/main.go")
	return pkg == engineName || pkg == "cmd/"+engineName || strings.HasSuffix(pkg, "/cmd/"+engineName)
}

// goRunPackage returns the index of the package or file "go run" runs, or 0.
func goRunPackage(args []string) int {
	value := set("-C", "-o", "-exec", "-ldflags", "-tags", "-mod", "-modfile", "-gcflags", "-asmflags", "-p", "-overlay", "-toolexec",
		"-buildmode", "-compiler", "-pkgdir", "-installsuffix", "-coverpkg", "-covermode", "-pgo")
	n := skipOpts(args, value)
	if n >= len(args) || args[n] != "run" {
		return 0
	}
	n += 1 + skipOpts(args[n+1:], value)
	for n+1 < len(args) && strings.HasSuffix(args[n], ".go") && strings.HasSuffix(args[n+1], ".go") {
		n++ // go run a.go b.go …
	}
	if n >= len(args) {
		return 0
	}
	return n
}

// engineArgs writes the engine's arguments in the one form the rules know: "--flag" for Go's "-flag" and
// "--flag=true", and "help <command>" for a command with --help, which prints its help and does nothing else.
func engineArgs(args []string) []string {
	out := make([]string, 0, len(args)+1)
	run, help := false, false
	for i, a := range args {
		if a == "--" {
			out = append(out, args[i:]...)
			break
		}
		if len(a) > 2 && a[0] == '-' && a[1] != '-' {
			a = "-" + a
		}
		if name, v, ok := strings.Cut(a, "="); ok && strings.HasPrefix(name, "--") {
			switch strings.ToLower(v) {
			case "true", "t", "1":
				a = name
			}
		}
		run = run || a == "run"
		help = help || a == "--help" || a == "-h"
		out = append(out, a)
	}
	if !help || run {
		return out
	}
	// The option must not be another option's value ("--note --help").
	seg := Segment{Program: engineName, Args: out}
	stripValues(&seg)
	for _, a := range seg.Args {
		if a == "--" {
			break
		}
		if a == "--help" || a == "-h" {
			return append([]string{"help"}, out...)
		}
	}
	return out
}

// carriers copy, link, move or print a file, so that its content is there under another name.
var carriers = set("cp", "ln", "mv", "install", "rsync", "scp", "dd", "copy", "copy-item", "xcopy", "robocopy", "move", "move-item", "rename",
	"rename-item", "ren", "new-item", "mklink", "cat", "get-content", "base64", "xxd", "tar", "zip", "7z", "gzip", "upx", "patchelf",
	"objcopy", "strip", "compress-archive", "tee")

// carriesEngine reports whether a command copies, links or moves the engine's binary: by its name, or by one of the
// paths the context gives. The source folder of a Go command of that name is no binary.
func (ctx *Context) carriesEngine(cwd string, s Segment) bool {
	if !carriers[s.Program] {
		return false
	}
	words := append(append([]string{}, s.Args...), s.Values...)
	words = append(words, s.Reads...)
	if n := len(s.Positional()); n > 1 && (s.Program == "cp" || s.Program == "copy" || s.Program == "copy-item") {
		// The last word is where the copy goes: installing a build of the engine is not copying it away.
		dst := s.Positional()[n-1]
		for i, w := range words {
			if w == dst {
				words = append(words[:i], words[i+1:]...)
				break
			}
		}
	}
	for _, w := range words {
		w = strings.TrimPrefix(w, "if=")
		if strings.HasPrefix(w, "-") {
			continue
		}
		p := strings.ReplaceAll(w, `\`, "/")
		base := strings.TrimSuffix(strings.ToLower(path.Base(p)), ".exe")
		if base == engineName && !strings.HasSuffix(strings.TrimSuffix(p, "/"), "cmd/"+engineName) && !strings.HasSuffix(p, "/") {
			return true
		}
		if ctx.engineFile(cwd, w, s.Dialect) {
			return true
		}
	}
	return false
}

// engineFile reports whether a path names the engine's binary.
func (ctx *Context) engineFile(cwd, w string, d Dialect) bool {
	if len(ctx.engine) == 0 || !strings.ContainsAny(w, `/\`) {
		return false
	}
	p, ok := ctx.expandHome(strings.TrimSpace(w), d)
	if !ok || cwd == unknownDir && !rooted(p) {
		return false
	}
	if cwd == "" || cwd == unknownDir {
		cwd = ctx.Root
	}
	return contains(ctx.engine, strings.TrimSuffix(fold(ctx.abs(p, cwd)), ".exe"))
}
