package guard

import (
	"path"
	"strings"
)

// gitGlobalValue lists git's global options that take a value.
var gitGlobalValue = map[string]bool{"-C": true, "-c": true, "--git-dir": true, "--work-tree": true, "--namespace": true,
	"--super-prefix": true, "--config-env": true, "--exec-path": true, "--list-cmds": true}

// gitValue lists, per git subcommand, the options whose value is free text or a pattern (never matched by rules).
var gitValue = map[string]map[string]bool{
	"commit": set("-m", "--message", "-F", "--file", "-C", "-c", "--reuse-message", "--reedit-message", "--author",
		"--date", "-t", "--template", "--cleanup", "--fixup", "--squash", "--trailer"),
	"log": set("--grep", "--author", "--committer", "-S", "-G", "--format", "--pretty", "--since", "--until", "-n",
		"--max-count", "--skip"),
	"shortlog": set("--grep", "--author", "--format"),
	"show":     set("--format", "--pretty"),
	"tag":      set("-m", "--message", "-F", "--file", "-u", "--local-user"),
	"merge":    set("-m", "--message", "-F", "--file", "-s", "--strategy", "-X", "--strategy-option"),
	"stash":    set("-m", "--message"),
	"notes":    set("-m", "--message", "-F", "--file"),
	"grep":     set("-e", "-f"),
	"revert":   set("-m", "--mainline"),
	"am":       set("--patch-format"),
	"config":   set("--file", "-f", "--blob", "--type", "--default"),
	"push":     set("--repo", "--receive-pack", "--exec", "-o", "--push-option"),
	"branch":   set("--contains", "--no-contains", "--merged", "--no-merged", "--points-at", "--format", "--sort"),
	"worktree": set("--reason"),
	"switch":   set("-c", "--create"),
	"checkout": set("-b", "--orphan"),
}

// gitLong lists, per git subcommand, the long options the rule table names. Git accepts any unambiguous prefix of a
// long option ("--no-verif", "--har", "--delet"), so a prefix of one of these is read as the option itself. A prefix
// that fits several of them is read as all of them: git refuses an ambiguous prefix, so that can only judge a command
// that will not run.
var gitLong = map[string][]string{
	"":         {"--no-verify"},
	"reset":    {"--hard", "--merge", "--keep", "--soft", "--mixed"},
	"checkout": {"--force"},
	"restore":  {"--staged", "--worktree", "--source"},
	"clean":    {"--dry-run", "--force"},
	"branch": {"--delete", "--force", "--move", "--copy", "--set-upstream-to", "--unset-upstream", "--edit-description",
		"--list", "--all", "--remotes"},
	"tag":    {"--delete", "--force", "--annotate", "--sign", "--list"},
	"rebase": {"--abort", "--quit", "--continue", "--skip"},
	"commit": {"--amend"},
	"gc":     {"--prune"},
	"switch": {"--force-create", "--force", "--discard-changes", "--create"},
	"config": {"--unset", "--unset-all", "--remove-section", "--rename-section", "--get", "--get-all", "--get-regexp",
		"--list", "--show-origin"},
	"push": {"--force", "--force-with-lease", "--force-if-includes", "--mirror", "--delete", "--dry-run", "--all",
		"--branches"},
	"merge": {"--abort"},
	"rm":    {"--cached"},
}

// gitExpand returns the long options a git argument abbreviates (with its "=value"), or the argument itself.
func gitExpand(sub, a string) []string {
	name, val, hasVal := strings.Cut(a, "=")
	if !strings.HasPrefix(name, "--") || len(name) < 3 {
		return []string{a}
	}
	var out []string
	for _, opts := range [][]string{gitLong[""], gitLong[sub]} {
		for _, o := range opts {
			if o == name {
				return []string{a}
			}
			if strings.HasPrefix(o, name) {
				if hasVal {
					o += "=" + val
				}
				out = append(out, o)
			}
		}
	}
	if len(out) == 0 {
		return []string{a}
	}
	return out
}

// toolValue lists options that take a value for other programs, so that the value is not taken for a positional word.
var toolValue = map[string]map[string]bool{
	"agentready": set("--vault", "--session", "--reason", "--note", "--verdict", "--path", "--command", "--decision",
		"--lens", "--model", "--role", "--tool", "--task", "--feature", "--plan", "--phase", "--profile", "--gate",
		"--name", "--version", "--branch", "--tag", "--title", "--body", "--commit", "--review", "--event", "--answer"),
	"gh":    set("--title", "-t", "--body", "-b", "--repo", "-R", "--base", "-B", "--head", "-H", "--label", "-l", "-F", "-f"),
	"pip":   set("-r", "--requirement", "-c", "--constraint", "-e", "--editable", "-t", "--target", "-i", "--index-url", "--extra-index-url", "-f", "--find-links", "--prefix", "--root", "--python-version", "--platform"),
	"pip3":  set("-r", "--requirement", "-c", "--constraint", "-e", "--editable", "-t", "--target", "-i", "--index-url", "--extra-index-url", "-f", "--find-links"),
	"npm":   set("--prefix", "-w", "--workspace", "--registry", "--tag"),
	"pnpm":  set("--filter", "-F", "-C", "--dir", "-w", "--workspace"),
	"yarn":  set("--cwd"),
	"go":    set("-C", "-o", "-run", "-bench", "-tags", "-ldflags", "-gcflags", "-mod", "-modfile", "-p", "-count", "-timeout"),
	"grep":  set("-e", "-f", "--regexp", "-m", "-A", "-B", "-C"),
	"rg":    set("-e", "--regexp", "-g", "--glob", "-t", "--type", "-m", "-A", "-B", "-C"),
	"sed":   set("-e", "--expression", "-f", "--file"),
	"cargo": set("-p", "--package", "--features", "--target", "-j", "--manifest-path"),
}

func set(xs ...string) map[string]bool {
	m := make(map[string]bool, len(xs))
	for _, x := range xs {
		m[x] = true
	}
	return m
}

// gitEnvValue marks the value of a "--config-env key=VAR" option, which git reads from the variable VAR.
const gitEnvValue = "@env:"

// normaliseGit strips git's global options (keeping "-c key=value" as a flag-shaped "-c=key=value" argument), expands
// clusters of short options and moves free-text option values out of the arguments.
func normaliseGit(s *Segment) {
	var args []string
	i := 0
	for i < len(s.Args) {
		a := s.Args[i]
		if !strings.HasPrefix(a, "-") {
			break
		}
		name, val, hasVal := strings.Cut(a, "=")
		switch {
		case name == "-c" || name == "--config-env":
			v := val
			if !hasVal && i+1 < len(s.Args) {
				v = s.Args[i+1]
				i++
			} else if !hasVal {
				break
			}
			if name == "--config-env" {
				// The value is read from an environment variable the guard cannot see: marked so that no rule
				// takes the variable's name for the value.
				if k, env, ok := strings.Cut(v, "="); ok {
					v = k + "=" + gitEnvValue + env
				}
			}
			args = append(args, "-c="+v)
		case strings.HasPrefix(a, "-c") && len(a) > 2 && !strings.HasPrefix(a, "--"):
			args = append(args, "-c="+a[2:])
		case gitGlobalValue[name]:
			v := val
			if !hasVal && i+1 < len(s.Args) {
				v = s.Args[i+1]
			}
			if name == "-C" || name == "--git-dir" || name == "--work-tree" {
				s.gitDirs = append(s.gitDirs, gitDir{name, v})
			}
			if !hasVal {
				i++
			}
		}
		i++
	}
	rest := s.Args[min(i, len(s.Args)):]
	sub := ""
	if len(rest) > 0 {
		sub = rest[0]
	}
	vf := gitValue[sub]
	if len(rest) > 1 {
		expanded := []string{rest[0]}
		for j, a := range rest[1:] {
			if a == "--" {
				expanded = append(expanded, rest[1+j:]...)
				break
			}
			expanded = append(expanded, gitExpand(sub, a)...)
		}
		rest = expanded
	}
	out := []string{}
	if sub != "" {
		out = append(out, sub)
	}
	afterDD := false
	for j := 1; j < len(rest); j++ {
		a := rest[j]
		if afterDD {
			out = append(out, a)
			continue
		}
		if a == "--" {
			afterDD = true
			out = append(out, a)
			continue
		}
		name, val, hasVal := strings.Cut(a, "=")
		if strings.HasPrefix(a, "--") && hasVal && vf[name] {
			s.Values = append(s.Values, val)
			out = append(out, name+"=…")
			continue
		}
		if vf[a] && j+1 < len(rest) {
			s.Values = append(s.Values, rest[j+1])
			out = append(out, a)
			j++
			continue
		}
		if len(a) > 2 && a[0] == '-' && a[1] != '-' {
			// A cluster of short options (-Df, -nm "msg"): add each letter; a value-taking letter ends the cluster.
			out = append(out, a)
			for k := 1; k < len(a); k++ {
				c := a[k]
				if !nameRune(rune(c), false) || c == '_' {
					break
				}
				f := "-" + string(c)
				out = append(out, f)
				if vf[f] {
					if k == len(a)-1 && j+1 < len(rest) {
						s.Values = append(s.Values, rest[j+1])
						j++
					}
					break
				}
			}
			continue
		}
		out = append(out, a)
	}
	s.Args = append(out, args...)
}

// stripValues moves the values of known value-taking options out of the arguments of other programs.
func stripValues(s *Segment) {
	vf := toolValue[s.Program]
	if vf == nil {
		return
	}
	var out []string
	for j := 0; j < len(s.Args); j++ {
		a := s.Args[j]
		if a == "--" {
			out = append(out, s.Args[j:]...)
			break
		}
		name, val, hasVal := strings.Cut(a, "=")
		if strings.HasPrefix(a, "-") && hasVal && vf[name] {
			s.Values = append(s.Values, val)
			out = append(out, name+"=…")
			continue
		}
		if vf[a] && j+1 < len(s.Args) {
			s.Values = append(s.Values, s.Args[j+1])
			out = append(out, a)
			j++
			continue
		}
		out = append(out, a)
	}
	s.Args = out
}

// writesOf returns the paths a command writes, beyond its redirections.
func writesOf(s Segment) []string {
	pos := s.Positional()
	switch s.Program {
	case "tee", "tee-object", "touch", "mkdir", "truncate", "new-item", "md":
		return pos
	case "cp", "install", "ln", "rsync", "mv":
		// The target may be a folder: each source then lands in it under its own name.
		var dst string
		var srcs []string
		for i, a := range s.Args {
			if (a == "-t" || a == "--target-directory") && i+1 < len(s.Args) {
				dst = s.Args[i+1]
			} else if v, ok := strings.CutPrefix(a, "--target-directory="); ok {
				dst = v
			}
		}
		if dst != "" {
			srcs = nil
			for _, p := range pos {
				if p != dst {
					srcs = append(srcs, p)
				}
			}
		} else if len(pos) >= 2 {
			dst, srcs = pos[len(pos)-1], pos[:len(pos)-1]
		} else {
			break
		}
		out := []string{dst}
		if s.Program == "mv" {
			out = append(out, srcs...)
		}
		return out
	case "copy", "copy-item", "xcopy", "robocopy":
		if len(pos) >= 2 {
			return pos[len(pos)-1:]
		}
	case "move", "move-item", "rename", "ren", "rename-item":
		return pos
	case "set-content", "add-content", "out-file", "clear-content":
		if p := valueOfFold(s.Args, "-path", "-filepath", "-literalpath"); p != "" {
			return []string{p}
		}
		if len(pos) > 0 {
			return pos[:1]
		}
	case "sed":
		inPlace := false
		for _, a := range s.Args {
			if a == "-i" || strings.HasPrefix(a, "-i.") || strings.HasPrefix(a, "--in-place") || (len(a) > 2 && a[0] == '-' && a[1] != '-' && strings.Contains(a, "i")) {
				inPlace = true
			}
		}
		if !inPlace {
			return nil
		}
		if len(s.Values) > 0 { // the script came with -e or -f
			return pos
		}
		if len(pos) > 1 {
			return pos[1:]
		}
	case "perl":
		for _, a := range s.Args {
			if strings.HasPrefix(a, "-") && strings.Contains(a, "i") && !strings.HasPrefix(a, "--") {
				return pos
			}
		}
	case "dd":
		for _, a := range s.Args {
			if strings.HasPrefix(a, "of=") {
				return []string{a[3:]}
			}
		}
	}
	return nil
}

// intoOf returns where the sources of a copy, move or link land when its target is a folder: the target joined with
// each source's name. The guard cannot tell whether the target is a folder, so these paths are checked for the
// engine's files and protected paths, never for the scope.
func intoOf(s Segment) []string {
	switch s.Program {
	case "cp", "install", "ln", "rsync", "mv":
	default:
		return nil
	}
	pos := s.Positional()
	dst, srcs := "", pos
	for i, a := range s.Args {
		if (a == "-t" || a == "--target-directory") && i+1 < len(s.Args) {
			dst = s.Args[i+1]
		} else if v, ok := strings.CutPrefix(a, "--target-directory="); ok {
			dst = v
		}
	}
	if dst != "" {
		srcs = nil
		for _, p := range pos {
			if p != dst {
				srcs = append(srcs, p)
			}
		}
	} else if len(pos) >= 2 {
		dst, srcs = pos[len(pos)-1], pos[:len(pos)-1]
	}
	var out []string
	for _, src := range srcs {
		if b := path.Base(strings.ReplaceAll(src, `\`, "/")); b != "." && b != "/" && b != ".." {
			out = append(out, strings.TrimSuffix(strings.ReplaceAll(dst, `\`, "/"), "/")+"/"+b)
		}
	}
	return out
}

// readsOf returns the files a command reads that matter to the guard (sourcing a file).
func readsOf(s Segment) []string {
	if s.Program == "source" || s.Program == "." {
		return s.Positional()
	}
	return nil
}

func valueOfFold(args []string, flags ...string) string {
	for i, a := range args {
		for _, f := range flags {
			if strings.EqualFold(a, f) && i+1 < len(args) {
				return args[i+1]
			}
		}
	}
	return ""
}
