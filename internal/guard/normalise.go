package guard

import (
	"path"
	"strings"
)

// gitGlobalValue lists git's global options that take a value.
var gitGlobalValue = map[string]bool{"-C": true, "-c": true, "--git-dir": true, "--work-tree": true, "--namespace": true,
	"--super-prefix": true, "--config-env": true, "--exec-path": true, "--list-cmds": true, "--attr-source": true, "--shallow-file": true}

// gitGlobalFlags are git's global options without a value.
var gitGlobalFlags = set("--help", "-h", "--version", "-v", "--html-path", "--man-path", "--info-path", "-p", "--paginate", "-P", "--no-pager",
	"--no-replace-objects", "--no-lazy-fetch", "--no-optional-locks", "--no-advice", "--bare", "--literal-pathspecs", "--glob-pathspecs",
	"--noglob-pathspecs", "--icase-pathspecs", "--build-options")

// gitAttached are the short options of a subcommand whose value, if any, is attached to them, so that they end a
// cluster: "-SABC" is a signature with the key ABC, not -S, -A, -B and -C.
var gitAttached = map[string]string{"commit": "Su", "merge": "S", "cherry-pick": "S", "revert": "S", "rebase": "SC", "am": "SCp", "apply": "Cp",
	"status": "u", "tag": "n", "commit-tree": "S", "grep": "O", "diff": "MCBUOlSG", "log": "MCBUOlLn", "show": "MCBUOl"}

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
	"clean":    set("-e", "--exclude"),
	"rm":       set("--pathspec-from-file"),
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
	"checkout": {"--force", "--pathspec-from-file", "--pathspec-file-nul"},
	"restore":  {"--staged", "--worktree", "--source"},
	"clean":    {"--dry-run", "--force", "--exclude"},
	"branch": {"--delete", "--force", "--move", "--copy", "--set-upstream-to", "--unset-upstream", "--edit-description",
		"--list", "--all", "--remotes"},
	"tag":    {"--delete", "--force", "--annotate", "--sign", "--list"},
	"rebase": {"--abort", "--quit", "--continue", "--skip"},
	"commit": {"--amend"},
	"gc":     {"--prune"},
	"switch": {"--force-create", "--force", "--discard-changes", "--create"},
	"config": {"--unset", "--unset-all", "--remove-section", "--rename-section", "--get", "--get-all", "--get-regexp",
		"--list", "--show-origin", "--edit"},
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
	engineName: set("--vault", "--session", "--reason", "--note", "--verdict", "--path", "--command", "--decision",
		"--lens", "--model", "--role", "--tool", "--task", "--feature", "--plan", "--phase", "--profile", "--gate",
		"--name", "--version", "--branch", "--tag", "--title", "--body", "--commit", "--review", "--event", "--answer"),
	"gh":   set("--title", "-t", "--body", "-b", "--repo", "-R", "--base", "-B", "--head", "-H", "--label", "-l", "-F", "-f"),
	"pip":  set("-r", "--requirement", "-c", "--constraint", "-e", "--editable", "-t", "--target", "-i", "--index-url", "--extra-index-url", "-f", "--find-links", "--prefix", "--root", "--python-version", "--platform"),
	"pip3": set("-r", "--requirement", "-c", "--constraint", "-e", "--editable", "-t", "--target", "-i", "--index-url", "--extra-index-url", "-f", "--find-links"),
	"uv": set("-r", "--requirement", "--requirements", "-c", "--constraint", "-e", "--editable", "-t", "--target", "-i", "--index-url",
		"--extra-index-url", "--index", "--default-index", "-f", "--find-links", "-p", "--python", "--prefix", "--group", "--extra", "--optional",
		"--package", "--project", "--directory", "--tag", "--rev", "--branch"),
	"poetry": set("-G", "--group", "--source", "--python", "--platform", "-E", "--extras", "-C", "--directory", "-P", "--project", "--only", "--with", "--without"),
	"pdm":    set("-G", "--group", "-p", "--project"),
	"npm":    set("--prefix", "-w", "--workspace", "--registry", "--tag"),
	"pnpm":   set("--filter", "-F", "-C", "--dir", "-w", "--workspace"),
	"yarn":   set("--cwd"),
	"go":     set("-C", "-o", "-run", "-bench", "-tags", "-ldflags", "-gcflags", "-mod", "-modfile", "-p", "-count", "-timeout"),
	"grep":   set("-e", "-f", "--regexp", "-m", "-A", "-B", "-C"),
	"rg":     set("-e", "--regexp", "-g", "--glob", "-t", "--type", "-m", "-A", "-B", "-C"),
	"sed":    set("-e", "--expression", "-f", "--file"),
	"cargo":  set("-p", "--package", "--features", "--target", "-j", "--manifest-path"),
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
		case name == "--exec-path" && hasVal:
			args = append(args, a) // git's own programs from another folder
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
		case !hasVal && !gitGlobalFlags[a]:
			s.Hidden = true // an option of a later git, whose value may be the word that looks like the subcommand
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
	rest = lastWord(rest)
	switch sub {
	case "config":
		if len(rest) > 1 { // "git config unset x": the subcommands of git 2.46 are the options before it
			if o := set("unset", "rename-section", "remove-section", "edit"); o[rest[1]] {
				rest = append([]string{sub, "--" + rest[1]}, rest[2:]...)
			}
		}
	case "checkout":
		for j, a := range rest {
			if a == "--" {
				break
			}
			if j > 0 && isPathspec(a) {
				rest = append(append(append([]string{}, rest[:j]...), "--"), rest[j:]...)
				break
			}
		}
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
				if strings.IndexByte(gitAttached[sub], c) >= 0 && !vf[f] {
					break
				}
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

// isPathspec reports whether a word that is no option can only name files, because no branch or commit is written so:
// "./", "src/", "*.go", ":(top)src". "HEAD~1" and "@{-1}" are commits, and so is ":/text", which is a file too.
func isPathspec(w string) bool {
	return w != "" && (w[0] == ':' || w[0] == '/' || strings.HasPrefix(w, "./") || strings.HasPrefix(w, "../") || w == ".." || strings.HasSuffix(w, "/") ||
		strings.ContainsAny(w, `*?[\`))
}

// lastWord drops the options a later "--no-<option>" takes back, as git reads "--dry-run --no-dry-run".
func lastWord(args []string) []string {
	short := map[string]string{"dry-run": "-n", "staged": "-S", "worktree": "-W"}
	out := make([]string, 0, len(args))
	for i, a := range args {
		if a == "--" {
			return append(out, args[i:]...)
		}
		if name, ok := strings.CutPrefix(a, "--no-"); ok && contains([]string{"dry-run", "staged", "cached", "worktree", "abort", "quit"}, name) {
			kept := out[:0]
			for _, o := range out {
				if o != "--"+name && o != short[name] {
					kept = append(kept, o)
				}
			}
			out = kept
			continue
		}
		out = append(out, a)
	}
	return out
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

// copyParts splits the operands of a copy, move or link into its target and its sources.
func copyParts(s Segment) (dst string, srcs []string) {
	if s.Dialect == PowerShell && strings.HasSuffix(s.Program, "-item") {
		pos := psOperands(s.Args)
		if v := psParam(s.Args, "destination newname"); len(v) > 0 {
			dst = v[0]
		} else if len(pos) > 1 {
			dst, pos = pos[len(pos)-1], pos[:len(pos)-1]
		}
		for _, v := range append(psParam(s.Args, "path literalpath"), pos...) {
			srcs = append(srcs, strings.Split(v, ",")...)
		}
		return dst, srcs
	}
	pos := s.Positional()
	valued := ""
	switch s.Program {
	case "cp", "mv", "ln":
		valued = "S"
	case "install":
		valued = "gmoS"
	}
	if t := optValues(s.Args, valued, "t", "--target-directory"); len(t) > 0 && s.Dialect != Cmd && s.Program != "rsync" {
		dst = t[0]
		for _, p := range pos {
			if p != dst {
				srcs = append(srcs, p)
			}
		}
		return dst, srcs
	}
	switch {
	case s.Program == "robocopy" && len(pos) >= 2:
		return pos[1], pos[:1]
	case len(pos) >= 2:
		return pos[len(pos)-1], pos[:len(pos)-1]
	}
	return "", pos
}

// writesOf returns the paths a command writes, beyond its redirections and what innerOf finds.
func writesOf(s Segment) []string {
	pos := s.Positional()
	switch s.Program {
	case "tee", "touch", "mkdir", "truncate", "md", "sponge":
		return pos
	case "sd":
		if len(pos) > 2 {
			return pos[2:]
		}
	case "aws", "gsutil", "rclone", "s3cmd", "mc":
		if len(pos) > 2 && !strings.Contains(pos[len(pos)-1], ":") && contains([]string{"cp", "sync", "copy", "mv", "get"}, pos[len(pos)-3]) {
			return pos[len(pos)-1:]
		}
	case "tee-object", "new-item":
		if s.Dialect != PowerShell {
			return pos
		}
		paths := append(psParam(s.Args, "path literalpath filepath"), psOperands(s.Args)...)
		if names := psParam(s.Args, "name"); s.Program == "new-item" && len(names) > 0 {
			for _, n := range names {
				for _, p := range paths[:len(paths):len(paths)] {
					paths = append(paths, strings.TrimSuffix(p, "/")+"/"+n)
				}
				paths = append(paths, n)
			}
		}
		return paths
	case "cp", "install", "ln", "rsync", "copy", "copy-item", "xcopy", "robocopy":
		if dst, _ := copyParts(s); dst != "" {
			return []string{dst}
		}
	case "rename":
		if s.Dialect == POSIX { // rename <expression> <file>…: it changes the names that match, not every file
			var out []string
			for _, p := range pos {
				if !wildcardOnly(p) && strings.Contains(p, "/") {
					out = append(out, p)
				}
			}
			return out
		}
		return pos
	case "mv", "move", "move-item", "ren", "rename-item":
		dst, srcs := copyParts(s)
		if dst == "" {
			return nil
		}
		return append([]string{dst}, srcs...)
	case "mklink":
		for _, p := range pos {
			if !strings.HasPrefix(p, "/") || len(p) > 2 {
				return []string{p}
			}
		}
	case "chmod", "chown", "chgrp", "chattr", "setfacl", "chflags":
		// Taking a hook's execute bit away turns it off, so the mode of a file is guarded like its content.
		if s.Program == "setfacl" {
			return operands(s.Args, "mMxX")
		}
		for _, a := range s.Args {
			if modeFlag.MatchString(a) || strings.HasPrefix(a, "--reference") {
				return pos // "chmod -x file": the mode is the word that looks like an option
			}
		}
		if len(pos) > 1 {
			return pos[1:]
		}
	case "attrib", "icacls", "takeown", "cacls":
		var out []string
		for _, a := range s.Args {
			if !strings.HasPrefix(a, "+") && !strings.HasPrefix(a, "-") && (!strings.HasPrefix(a, "/") || strings.Count(a, "/") > 1) {
				out = append(out, a)
			}
		}
		return out[:min(1, len(out))]
	case "set-content", "add-content", "out-file", "clear-content":
		if p := psParam(s.Args, "path literalpath filepath pspath"); len(p) > 0 {
			return strings.Split(p[0], ",")
		}
		if ops := psOperands(s.Args); len(ops) > 0 {
			return strings.Split(ops[0], ",")
		}
	case "sed", "gsed":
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
	case "perl", "ruby":
		for _, a := range s.Args {
			if strings.HasPrefix(a, "-") && strings.Contains(a, "i") && !strings.HasPrefix(a, "--") && !strings.ContainsAny(a[1:2], "IMm") {
				return pos
			}
		}
	case "dd":
		for _, a := range s.Args {
			if strings.HasPrefix(a, "of=") {
				return []string{a[3:]}
			}
		}
	case "git":
		if len(pos) > 2 && pos[0] == "mv" {
			return pos[1:]
		}
	}
	return nil
}

// modeFlag matches a mode that takes permissions away, which looks like an option.
var modeFlag = newPattern(`^-[rwxXst]+$`)

// intoOf returns where the sources of a copy, move or link land when its target is a folder: the target joined with
// each source's name. The guard cannot tell whether the target is a folder, so these paths are checked for the
// engine's files and protected paths, never for the scope.
func intoOf(s Segment) []string {
	var dst string
	var srcs []string
	switch s.Program {
	case "cp", "install", "ln", "rsync", "mv", "copy", "copy-item", "xcopy", "move", "move-item":
		dst, srcs = copyParts(s)
	case "git":
		if pos := s.Positional(); len(pos) > 2 && pos[0] == "mv" {
			dst, srcs = pos[len(pos)-1], pos[1:len(pos)-1]
		}
	}
	if dst == "" && s.Program != "ln" {
		return nil
	}
	var out []string
	for _, src := range srcs {
		if b := path.Base(strings.ReplaceAll(src, `\`, "/")); b != "." && b != "/" && b != ".." {
			out = append(out, strings.TrimSuffix(strings.ReplaceAll(dst, `\`, "/"), "/")+"/"+b)
		}
	}
	if dst == "" { // "ln -s x": the link has the source's name, here
		for i := range out {
			out[i] = strings.TrimPrefix(out[i], "/")
		}
	}
	return out
}

// movedOf returns the files and folders a command moves away.
func movedOf(s Segment) []string {
	switch s.Program {
	case "mv", "move", "move-item", "ren", "rename-item", "rename":
		if s.Program == "rename" && s.Dialect == POSIX {
			return nil
		}
		_, srcs := copyParts(s)
		return srcs
	case "cp":
		if !hasLetter(s.Args, "ls", "tS") && !contains(s.Args, "--link") && !contains(s.Args, "--symbolic-link") {
			return nil
		}
		_, srcs := copyParts(s) // links to the files, not copies of them
		return srcs
	case "ln": // another name for a folder is a way into it
		_, srcs := copyParts(s)
		return srcs
	case "mklink":
		if pos := s.Positional(); len(pos) > 1 {
			return pos[len(pos)-1:]
		}
	case "new-item":
		if s.Dialect == PowerShell {
			return psParam(s.Args, "target")
		}
	case "git":
		if pos := s.Positional(); len(pos) > 2 && pos[0] == "mv" {
			return pos[1 : len(pos)-1]
		}
	}
	return nil
}

// fillsOf returns the folders a command fills with files whose names the guard does not see.
func fillsOf(s Segment) []string {
	recursive := false
	for _, a := range s.Args {
		recursive = recursive || len(a) > 1 && a[0] == '-' && a[1] != '-' && strings.ContainsAny(a, "rRa") || a == "--recursive" || a == "--archive" ||
			strings.EqualFold(a, "/s") || strings.EqualFold(a, "/e") || strings.EqualFold(a, "/mir") || len(a) > 3 && strings.HasPrefix("-recurse", strings.ToLower(a))
	}
	switch s.Program {
	case "cp", "rsync", "copy-item", "xcopy", "robocopy":
		if dst, _ := copyParts(s); recursive && dst != "" {
			return []string{dst}
		}
	case "tar", "gtar", "bsdtar", "unzip", "expand-archive":
		return s.Writes
	}
	return nil
}

// readers are the programs that print or copy the files given to them, with their short options that take a value.
var readers = map[string]string{"cat": "", "tac": "bs", "head": "nc", "tail": "ncs", "bat": "lHrm", "batcat": "lHrm", "nl": "bdfhilnpsvw", "od": "AjNStw",
	"hexdump": "efns", "strings": "ent", "base64": "wbi", "base32": "w", "rev": "", "fold": "w", "fmt": "w", "pr": "hlowW", "paste": "d",
	"sort": "kStTo", "comm": "", "join": "12aejotv", "expand": "t", "unexpand": "t", "column": "csNRHOTE", "cut": "bcdf", "diff": "", "cmp": "in",
	"sdiff": "ow", "iconv": "fto", "gzip": "S", "zcat": "", "bzcat": "", "xzcat": "", "zless": "", "zmore": "", "bzip2": "", "xz": "T", "zstd": "To",
	"split": "abClnt", "csplit": "bfn", "7z": "", "lz4": "", "gpg": "ruo", "aws": "", "gsutil": "", "rclone": "", "s3cmd": "", "pv": "", "tee-object": "",
	"xclip": "", "highlight": "", "pygmentize": "lfO", "glow": "", "cp": "tS", "mv": "tS", "ln": "tS", "install": "gmotS", "rsync": "efTBM"}

// patternReaders take a pattern or a program before their files, unless an option gives it.
var patternReaders = map[string]string{"grep": "efmABCdD", "egrep": "efmABCdD", "fgrep": "efmABCdD", "zgrep": "efmABCdD", "rg": "efgtTmABCjrM", "ag": "ABCgGmp",
	"ack": "ABCm", "jq": "fL"}

// searchedFiles are the files and folders a search is given after its pattern.
func searchedFiles(s Segment) []string {
	out := operands(s.argv, patternReaders[s.Program], "--regexp", "--file", "--glob", "--type", "--include", "--exclude", "--max-count", "--context")
	given := len(optValues(s.argv, "mABCdDgtTjrMGpL", "ef", "--regexp", "--file")) > 0
	if !given && len(out) > 0 {
		out = out[1:]
	}
	return out
}

// readsOf returns the files a command prints, copies or runs.
func readsOf(s Segment) []string {
	var out []string
	if valued, ok := readers[s.Program]; ok && s.Dialect != PowerShell {
		out = operands(s.Args, valued)
		if contains([]string{"cp", "mv", "ln", "install", "rsync"}, s.Program) {
			_, out = copyParts(s)
		}
	}
	if _, ok := patternReaders[s.Program]; ok {
		args := s.argv
		out = searchedFiles(s)
		if s.Program == "jq" {
			for i, a := range args {
				if (a == "--rawfile" || a == "--slurpfile") && i+2 < len(args) {
					out = append(out, "", args[i+2])
				}
			}
		}
		for _, g := range append(optValues(args, "efmABCtTjrMGp", "g", "--glob", "--include"), after(args, "--iglob")...) {
			if !strings.HasPrefix(g, "!") {
				out = append(out, g)
			}
		}
	}
	switch s.Program {
	case "source", ".":
		return append(out, s.Positional()...)
	case "dd":
		for _, a := range s.Args {
			if f, ok := strings.CutPrefix(a, "if="); ok {
				out = append(out, f)
			}
		}
	case "select-string":
		ops := psOperands(s.Args)
		if len(psParam(s.Args, "pattern")) == 0 && len(ops) > 0 {
			ops = ops[1:]
		}
		for _, v := range append(psParam(s.Args, "path literalpath include"), ops...) {
			out = append(out, strings.Split(v, ",")...)
		}
	case "findstr":
		given := false
		for _, a := range s.Args {
			given = given || len(a) > 2 && strings.EqualFold(a[:2], "/c") || len(a) > 2 && strings.EqualFold(a[:2], "/g")
		}
		if ops := s.Positional(); !given && len(ops) > 0 {
			out = append(out, ops[1:]...)
		} else {
			out = append(out, ops...)
		}
	case "get-content", "import-csv", "import-clixml", "format-hex", "get-filehash", "convertfrom-json", "copy-item", "move-item":
		if s.Program == "copy-item" || s.Program == "move-item" {
			_, out = copyParts(s)
			return out
		}
		for _, v := range append(psParam(s.Args, "path literalpath pspath"), psOperands(s.Args)...) {
			out = append(out, strings.Split(v, ",")...)
		}
	case "type", "copy", "xcopy", "move", "ren", "rename", "more", "print", "clip":
		if s.Dialect == Cmd {
			out = append(out, s.Positional()...)
		}
	case "gh":
		if pos := s.Positional(); len(pos) > 2 && pos[0] == "gist" {
			out = append(out, pos[2:]...)
		}
		out = append(out, optValues(s.argv, "", "", "--env-file")...)
	case "git":
		if pos := s.Positional(); len(pos) > 0 && (contains(s.Args, "--no-index") || pos[0] == "hash-object" || pos[0] == "blame" || pos[0] == "annotate") {
			out = append(out, pos[1:]...)
		}
	case engineName:
		out = append(out, engineReads(s)...)
	}
	return out
}

// engineReads returns the files an agentready command reads because the caller names them: a report or a document
// whose content it copies into the vault or prints in a message.
func engineReads(s Segment) []string {
	pos := s.Positional()
	if len(pos) == 0 {
		return nil
	}
	var out []string
	switch pos[0] {
	case "adopt", "import", "lint", "secrets", "tests":
		out = append(out, pos[1:]...)
	case "evidence":
		if len(pos) > 2 && pos[1] == "import" {
			out = append(out, pos[2:]...)
		}
		out = append(out, optValues(s.argv, "", "", "--key")...)
	case "context", "memory", "review", "report", "plan", "spec", "deps":
	default:
		return nil
	}
	return append(out, optValues(s.argv, "", "", "--file", "--path", "--from-file")...)
}
