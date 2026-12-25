package guard

import "strings"

// unknownDir is the working directory after a "cd" whose target is computed when the command runs: a relative path
// after it cannot be placed, so a write to one is asked about.
const unknownDir = "$()"

// walker follows the working directory through the segments of one command line, so that "cd .agentready && echo x >
// config.yaml" is judged as a write to .agentready/config.yaml. A "cd" inside a subshell is followed as if it were not:
// that can only place a later relative path in a folder the command did not reach, which errs on the side of a check.
type walker struct {
	ctx    *Context
	dir    string
	stack  []string
	before string // the folder before the last command
	branch string // the branch a "git switch" or "git checkout" earlier in the line moved to
}

func (w *walker) step(s Segment) {
	prog := s.Program
	if prog == "git" {
		w.gitBranch(s)
		return
	}
	if contains(s.Env, "CDPATH") {
		w.dir = unknownDir // a "cd" can land in another folder
	}
	if s.filled && w.dir == unknownDir && w.before != "" {
		w.dir = w.before // "cd $x", now with the value the line shows
	}
	w.before = w.dir
	if s.Dialect == Cmd && len(prog) > 2 && strings.HasPrefix(prog, "cd") && strings.ContainsRune(`./\`, rune(prog[2])) {
		w.cd(prog[2:], s.Dialect) // cmd.exe reads "cd.." and "cd\x" as cd with a target
		return
	}
	switch prog {
	case "cd", "chdir", "set-location", "pushd", "push-location":
		if prog == "pushd" || prog == "push-location" {
			w.stack = append(w.stack, w.dir)
		}
		pos := s.Positional()
		switch {
		case len(pos) > 0:
			w.cd(pos[0], s.Dialect)
		case s.Dialect == Cmd: // a bare cd prints the folder
		case w.ctx.Home != "":
			w.dir = absPath(w.ctx.Home, "/")
		default:
			w.dir = unknownDir
		}
	case "popd", "pop-location":
		if n := len(w.stack); n > 0 {
			w.dir, w.stack = w.stack[n-1], w.stack[:n-1]
		} else {
			w.dir = unknownDir
		}
	}
}

func (w *walker) cd(target string, d Dialect) {
	t, ok := w.ctx.expandHome(target, d)
	if !ok || t == "-" || w.dir == unknownDir && !rooted(t) {
		w.dir = unknownDir
		return
	}
	w.dir = absPath(t, w.dir)
}

// rooted reports whether a path does not depend on the working directory.
func rooted(p string) bool {
	p = strings.ReplaceAll(p, `\`, "/")
	return strings.HasPrefix(p, "/") || driveLetter(p)
}

// expandHome replaces a leading "~", home variable or temporary-folder variable with the folder it names. ok is false
// when the path still holds something computed when the command runs: another variable, a substitution, or a folder
// the guard does not know.
func (ctx *Context) expandHome(p string, d Dialect) (string, bool) {
	q := strings.ReplaceAll(p, `\`, "/")
	temp := ""
	if len(ctx.Temp) > 0 {
		temp = ctx.Temp[0]
	}
	for _, v := range []struct {
		prefix, dir string
		in          Dialect // "": POSIX and PowerShell
	}{
		{"~", ctx.Home, ""}, {"$HOME", ctx.Home, ""}, {"${HOME}", ctx.Home, POSIX}, {"$env:HOME", ctx.Home, PowerShell},
		{"$env:USERPROFILE", ctx.Home, PowerShell}, {"%USERPROFILE%", ctx.Home, Cmd},
		{"$TMPDIR", temp, POSIX}, {"${TMPDIR}", temp, POSIX}, {"$env:TEMP", temp, PowerShell}, {"$env:TMP", temp, PowerShell},
		{"%TEMP%", temp, Cmd}, {"%TMP%", temp, Cmd},
	} {
		rest, found := cutPrefixFold(q, v.prefix)
		if !found || rest != "" && rest[0] != '/' || v.in != "" && v.in != d || v.in == "" && d == Cmd {
			continue
		}
		if v.dir == "" {
			return p, false
		}
		q = strings.TrimSuffix(strings.ReplaceAll(v.dir, `\`, "/"), "/") + rest
		break
	}
	if computed(q, d) {
		return p, false
	}
	return q, true
}

// computed reports whether a word holds a variable, a substitution or a home folder the shell fills in.
func computed(p string, d Dialect) bool {
	if strings.Contains(p, "$()") || strings.HasPrefix(p, "~") && d != Cmd {
		return true
	}
	if d == Cmd {
		i := strings.IndexByte(p, '%')
		return i >= 0 && strings.IndexByte(p[i+1:], '%') >= 0
	}
	return strings.Contains(p, "$")
}

func cutPrefixFold(s, prefix string) (string, bool) {
	if len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix) {
		return s[len(prefix):], true
	}
	return s, false
}

// gitBranch follows "git switch <branch>", "git switch -c <branch>" and "git checkout [-b] <branch>", so that a merge
// or a push later in the line is judged on the branch it runs on.
func (w *walker) gitBranch(s Segment) {
	pos := s.Positional()
	if len(pos) == 0 || pos[0] != "switch" && pos[0] != "checkout" || contains(s.Args, "--") {
		return
	}
	created := contains(s.Args, "-c") || contains(s.Args, "--create") || contains(s.Args, "-b")
	switch {
	case contains(s.Args, "--detach") || contains(s.Args, "-d") && pos[0] == "switch":
		w.branch = ""
	case created && len(s.Values) > 0:
		w.branch = s.Values[0]
	case len(pos) == 2:
		w.branch = pos[1]
	}
}
