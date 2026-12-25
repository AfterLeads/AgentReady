package guard

import (
	"path"
	"strings"
)

// innerOf reads, for each program that runs, writes or reads what its arguments name, those arguments.
var innerOf map[string]func(*analysis, *Segment, []string) inner

func init() {
	innerOf = map[string]func(*analysis, *Segment, []string) inner{
		"sort":           sortInner,
		"split":          textOption("abClnt", "", "--filter"),
		"find":           findInner,
		"fd":             fdInner,
		"fdfind":         fdInner,
		"xargs":          xargsInner,
		"gxargs":         xargsInner,
		"parallel":       parallelInner,
		"sem":            parallelInner,
		"flock":          flockInner,
		"watch":          watchInner,
		"script":         scriptInner,
		"tar":            tarInner,
		"gtar":           tarInner,
		"bsdtar":         tarInner,
		"zip":            zipInner,
		"unzip":          unzipInner,
		"rsync":          rsyncInner,
		"ssh":            sshInner,
		"scp":            sshInner,
		"sftp":           sshInner,
		"autossh":        sshInner,
		"mosh":           textOption("p", "", "--ssh", "--server"),
		"man":            textOption("CLmMsSeEpR", "PH", "--pager", "--html"),
		"sg":             textOption("", "c"),
		"bat":            textOption("lHrm", "", "--pager"),
		"batcat":         textOption("lHrm", "", "--pager"),
		"delta":          textOption("", "", "--pager"),
		"ag":             textOption("ABCgGmp", "", "--pager"),
		"rg":             textOption("efgtTmABCjrM", "", "--pre", "--hostname-bin"),
		"fzf":            fzfInner,
		"tmux":           tmuxInner,
		"screen":         screenInner,
		"at":             atInner,
		"batch":          atInner,
		"crontab":        crontabInner,
		"gdb":            debuggerInner,
		"lldb":           debuggerInner,
		"sqlite3":        sqlInner,
		"psql":           sqlInner,
		"mysql":          sqlInner,
		"mariadb":        sqlInner,
		"go":             goInner,
		"just":           justInner,
		"make":           makeInner,
		"gmake":          makeInner,
		"docker":         containerInner,
		"podman":         containerInner,
		"nerdctl":        containerInner,
		"docker-compose": composeInner,
		"podman-compose": composeInner,
		"nc":             textOption("ghiIopqsTVwXx", "ec", "--exec", "--sh-exec"),
		"ncat":           textOption("ghiIopqsTVwXx", "ec", "--exec", "--sh-exec"),
		"socat":          socatInner,
		"nodemon":        textOption("weVdL", "x", "--exec"),
		"watchexec":      watchexecInner,
		"concurrently":   wordsAsText("ncpPskr", "--names", "--prefix", "--prefix-colors", "--max-processes", "--kill-others-on-fail"),
		"hyperfine": wordsAsText("wrmMpPcsnNuiLDS", "--warmup", "--runs", "--min-runs", "--max-runs", "--prepare", "--setup", "--cleanup",
			"--export-json", "--export-csv", "--export-markdown", "--shell", "--parameter-list", "--style", "--output"),
		"trap":      trapInner,
		"mapfile":   textOption("dnOstuc", "C"),
		"readarray": textOption("dnOstuc", "C"),
		"hash": func(_ *analysis, _ *Segment, args []string) inner {
			return inner{hidden: len(optValues(args, "", "p")) > 0}
		},
		"eval":   evalInner,
		"source": sourceInner,
		".":      sourceInner,
		"awk":    awkInner, "gawk": awkInner, "mawk": awkInner, "nawk": awkInner,
		"sed": sedInner, "gsed": sedInner,
		"vim": vimInner, "vi": vimInner, "nvim": vimInner, "ex": vimInner, "view": vimInner, "gvim": vimInner, "vimdiff": vimInner,
		"rvim": vimInner, "mvim": vimInner,
		"ed": edInner, "red": edInner,
		"less":  func(_ *analysis, _ *Segment, args []string) inner { return pagerInner(args) },
		"more":  func(_ *analysis, _ *Segment, args []string) inner { return pagerInner(args) },
		"patch": patchInner,
		"uniq": func(_ *analysis, _ *Segment, args []string) inner {
			return secondWrites(operands(args, "fsw", "--skip-fields", "--skip-chars", "--check-chars"))
		},
		"xxd": func(_ *analysis, _ *Segment, args []string) inner {
			return secondWrites(operands(args, "cglosnR", "-cols", "-len", "-seek"))
		},
		"openssl": func(_ *analysis, _ *Segment, args []string) inner {
			in := inner{writes: after(args, "-out", "-keyout", "-writerand")}
			if len(args) > 0 && contains([]string{"enc", "base64", "asn1parse"}, args[0]) { // the others take a key to use it
				in.reads = after(args, "-in")
			}
			return in
		},
		"curl": curlInner,
		"aria2c": func(_ *analysis, _ *Segment, args []string) inner {
			return inner{writes: optValues(args, "ijkmsxZT", "do", "--dir", "--out")}
		},
		"7z": func(_ *analysis, _ *Segment, args []string) inner {
			in := inner{}
			for _, a := range args {
				if d, ok := strings.CutPrefix(a, "-o"); ok && d != "" {
					in.writes = append(in.writes, d)
				}
				if a == "-sdel" {
					in.deletes = append(in.deletes, computedText)
				}
			}
			return in
		},
		"iconv": func(_ *analysis, _ *Segment, args []string) inner {
			return inner{writes: optValues(args, "ft", "o", "--output")}
		},
		"pandoc": func(_ *analysis, _ *Segment, args []string) inner {
			return inner{writes: optValues(args, "ftrwVMHBAcT", "o", "--output")}
		},
		"gh": func(_ *analysis, _ *Segment, args []string) inner {
			if len(args) > 1 && args[1] == "download" {
				return inner{writes: optValues(args, "RpnA", "DO", "--dir", "--output")}
			}
			return inner{}
		},
		"wget": func(_ *analysis, _ *Segment, args []string) inner {
			in := inner{writes: optValues(args, "eUtTwQlARDIXQBn", "OPoa", "--output-document", "--directory-prefix", "--output-file", "--append-output")}
			for _, c := range optValues(args, "", "", "--use-askpass") {
				in.sh(c)
			}
			in.reads = optValues(args, "", "", "--post-file", "--body-file")
			return in
		},
		"yq": func(_ *analysis, _ *Segment, args []string) inner {
			ops := operands(args, "oIpP", "--output-format", "--input-format")
			in := inner{}
			if len(ops) > 0 {
				in.reads = ops[1:]
			}
			for _, a := range args {
				if a == "-i" || a == "--inplace" || a == "--in-place" {
					in.writes = in.reads
				}
			}
			return in
		},
	}
	for _, p := range []string{"sh", "bash", "zsh", "dash", "ksh", "mksh", "ash", "rbash", "csh", "tcsh", "fish", "nu", "xonsh"} {
		innerOf[p] = shellInner
	}
	for p := range interpreters {
		innerOf[p] = interpreterInner
	}
	for p, f := range windowsInner {
		innerOf[p] = f
	}
}

// textOption is a program with options whose value is a command line; valued are its other short options with a value.
func textOption(valued, letters string, longs ...string) func(*analysis, *Segment, []string) inner {
	return func(_ *analysis, _ *Segment, args []string) inner {
		var in inner
		for _, c := range optValues(args, valued, letters, longs...) {
			in.sh(c)
		}
		return in
	}
}

// wordsAsText is a program that runs each of its words as a command line.
func wordsAsText(valued string, longs ...string) func(*analysis, *Segment, []string) inner {
	return func(_ *analysis, _ *Segment, args []string) inner {
		var in inner
		for _, c := range append(operands(args, valued, longs...), optValues(args, "", "", "--prepare", "--setup", "--cleanup", "--conclude")...) {
			in.sh(c)
		}
		return in
	}
}

// after returns the words that follow one of the flags.
func after(args []string, flags ...string) []string {
	var out []string
	for i := 0; i+1 < len(args); i++ {
		if contains(flags, args[i]) {
			out = append(out, args[i+1])
		}
	}
	return out
}

func secondWrites(ops []string) inner {
	in := inner{}
	if len(ops) > 0 {
		in.reads = ops[:1]
	}
	if len(ops) > 1 {
		in.writes = ops[1:2]
	}
	return in
}

func sortInner(_ *analysis, _ *Segment, args []string) inner {
	in := inner{writes: optValues(args, "kStT", "o", "--output")}
	for _, c := range optValues(args, "kStTo", "", "--compress-program") {
		in.sh(c)
	}
	return in
}

// attachedO are the shells whose -o takes its value attached too; in the others the letters after it are options.
var attachedO = set("zsh", "ksh", "mksh")

// shellCluster reads a cluster of a shell's options: how many of the words after it are values (of -o and -O), and
// whether it asks for a command line (-c) or for standard input (-s).
func shellCluster(prog, w string) (values int, command, stdin bool) {
	for k := 1; k < len(w); k++ {
		switch w[k] {
		case 'c':
			command = true
		case 's':
			stdin = true
		case 'o', 'O':
			if prog == "fish" || prog == "csh" || prog == "tcsh" || prog == "nu" || prog == "xonsh" {
				continue
			}
			if attachedO[prog] && w[k] == 'o' && k < len(w)-1 {
				return values, command, stdin
			}
			values++
		}
	}
	return values, command, stdin
}

// shellInner reads a shell's -c command line, or the script it reads on standard input.
func shellInner(a *analysis, seg *Segment, args []string) inner {
	in := inner{}
	prog := normProgram(seg.raw, seg.Dialect)
	command, fromStdin, script := false, false, ""
	i := 0
options:
	for ; i < len(args); i++ {
		w := args[i]
		switch {
		case w == "--rcfile" || w == "--init-file":
			if i++; i < len(args) {
				in.scriptFile(seg, args[i]) // read before anything else, when the shell is interactive
			}
		case w == "--" || w == "-":
			i++
			break options
		case strings.HasPrefix(w, "--"):
			if v, ok := strings.CutPrefix(w, "--command="); ok {
				in.sh(v)
				in.only = true
				return in
			}
			command = command || w == "--command" || w == "--commands"
		case len(w) > 1 && (w[0] == '-' || w[0] == '+'):
			values, c, s := shellCluster(prog, w)
			command, fromStdin = command || c, fromStdin || s
			i += values
			if prog == "fish" && strings.Contains(w, "C") && i+1 < len(args) {
				i++
				in.sh(args[i])
			}
		default:
			break options
		}
	}
	if command {
		if i >= len(args) {
			in.hidden = len(seg.FedBy) > 0 // xargs sh -c: the script comes from the pipe
			return in
		}
		a.positional(args[i+1:], func() { in.lines = append(in.lines, a.resolved(line{text: args[i], d: POSIX})...) })
		in.only = true
		return in
	}
	if i < len(args) && !fromStdin {
		script = args[i]
	}
	if script != "" {
		in.scriptFile(seg, script)
		return in
	}
	if text, ok := fedText(seg); ok {
		in.lines = append(in.lines, line{text: text, d: POSIX, in: &feed{progs: seg.FedBy, pipe: seg.pipe}}) // what is left of the input is not for its commands
		in.only = seg.body == ""
	} else if seg.pipe && !fromStdin {
		seg.piped = true
	}
	return in
}

// scriptFile judges a script that a shell is given by a name that stands for text on the line: a "<(…)" or its own
// standard input. A script in a file is not read.
func (in *inner) scriptFile(seg *Segment, name string) {
	switch {
	case name == computedText && seg.proc:
		if seg.script != nil {
			in.sh(*seg.script)
		} else {
			in.hidden = true
		}
	case stdinFile(name):
		if text, ok := fedText(seg); ok {
			in.sh(text)
		} else {
			in.hidden = true
		}
	}
}

// positional gives $0, $1 … and $@ their values while f runs.
func (a *analysis) positional(args []string, f func()) {
	saved := map[string][]string{}
	put := func(k, v string) {
		saved[k] = a.vars[k]
		a.vars[k] = []string{v}
	}
	for i := 0; i < len(args) && i < 10; i++ {
		put(string(rune('0'+i)), args[i])
	}
	if len(args) > 1 {
		put("@", strings.Join(args[1:], " "))
		put("*", strings.Join(args[1:], " "))
	}
	f()
	for k, v := range saved {
		if v == nil {
			delete(a.vars, k)
		} else {
			a.vars[k] = v
		}
	}
}

// resolved returns a command line and, when it uses positional parameters the line shows, the line with them filled in.
func (a *analysis) resolved(l line) []line {
	out := []line{l}
	t := positionalRef.ReplaceAllStringFunc(l.text, func(m string) string {
		if v := a.vars[strings.Trim(m, `"${}`)]; len(v) > 0 {
			return v[0]
		}
		return m
	})
	if t != l.text {
		out = append(out, line{text: t, d: l.d})
	}
	return out
}

var positionalRef = newPattern(`"?\$(?:[0-9@*]|\{[0-9@*]\})"?`)

func evalInner(_ *analysis, _ *Segment, args []string) inner {
	in := inner{only: true, same: true}
	in.sh(strings.Join(args, " "))
	return in
}

func sourceInner(_ *analysis, seg *Segment, args []string) inner {
	in := inner{same: true}
	if len(args) > 0 {
		in.scriptFile(seg, args[0])
	}
	return in
}

func trapInner(_ *analysis, _ *Segment, args []string) inner {
	in := inner{}
	if len(args) > 0 && args[0] == "--" {
		args = args[1:]
	}
	if len(args) > 1 && args[0] != "-" && !strings.HasPrefix(args[0], "-") && !isDigits(args[0]) {
		in.sh(args[0])
	}
	return in
}

func watchInner(_ *analysis, _ *Segment, args []string) inner {
	n := skipOpts(args, set("-n", "--interval", "-q", "--equexit"))
	in := inner{only: true}
	in.sh(strings.Join(args[n:], " "))
	return in
}

// scriptInner: script(1) runs a command under a new terminal: -c names it, or on macOS the words after the file.
func scriptInner(_ *analysis, _ *Segment, args []string) inner {
	in := inner{}
	for _, c := range optValues(args, "EIOBTmot", "c", "--command") {
		in.sh(c)
	}
	in.only = len(in.lines) > 0
	if ops := commandWords(args, "EIOBTmotFcC"); !in.only && len(ops) > 0 {
		in.writes = ops[:1]
		if len(ops) > 1 {
			in.argvs = append(in.argvs, ops[1:])
		}
	}
	return in
}

// commandWords returns the words from the first that is neither an option nor an option's value on, as they are written:
// the command a program runs with the options of that command.
func commandWords(args []string, valued string, longs ...string) []string {
	value := set(longs...)
	for i := range len(valued) {
		value["-"+valued[i:i+1]] = true
	}
	return args[skipOpts(args, value):]
}

// placeholder replaces what xargs, find and parallel fill in: whole words stay as they are, except where the word
// decides what runs.
func placeholder(words []string, mark string) []string {
	if mark == "" {
		return words
	}
	out := append([]string{}, words...)
	shell := false
	for i, w := range out {
		if i == 0 {
			shell = innerOf[normProgram(w, POSIX)] != nil && (strings.HasSuffix(normProgram(w, POSIX), "sh") || normProgram(w, POSIX) == "eval")
		}
		if i < 2 || shell || strings.ContainsAny(w, " \t;|") {
			out[i] = strings.ReplaceAll(w, mark, computedText)
		}
	}
	return out
}

// findSensitive is the path that stands for what a find gives the commands after it, when it looks in a hidden folder
// or for a secret file's name; ok is false for every other find, whose files are the project's own.
func findSensitive(args []string) (found string, ok bool) {
	name := "*"
	for i := 0; i+1 < len(args); i++ {
		path := contains([]string{"-path", "-wholename", "-ipath", "-iwholename"}, args[i])
		if !path && !contains([]string{"-name", "-iname", "-g", "--glob"}, args[i]) ||
			i > 0 && (args[i-1] == "!" || args[i-1] == "-not") || path && contains(args, "-prune") {
			continue // another test, or files it leaves out
		}
		name = strings.TrimPrefix(args[i+1], "*/")
	}
	if isSecretName("/"+name) && !wildcardOnly(name) {
		return name, true
	}
	for _, w := range args {
		if strings.HasPrefix(w, "-") {
			break
		}
		for _, e := range strings.Split(strings.ReplaceAll(w, `\`, "/"), "/") {
			if len(e) > 1 && e[0] == '.' && e != ".." {
				if name == "*" {
					return strings.TrimSuffix(w, "/") + "/" + anyDepth, true
				}
				return strings.TrimSuffix(w, "/") + "/" + anyDepth + "/" + name, true
			}
		}
	}
	for _, n := range after(args, "-path", "-wholename") {
		if n = strings.TrimPrefix(n, "./"); strings.HasPrefix(n, ".") && !contains(args, "-prune") && !contains(args, "-not") && !contains(args, "!") {
			return n, true
		}
	}
	return "", false
}

func findInner(_ *analysis, _ *Segment, args []string) inner {
	in := inner{}
	files, _ := findFiles(args)
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "-exec", "-execdir", "-ok", "-okdir":
			end := i + 1
			for end < len(args) && args[end] != ";" && args[end] != "+" && args[end] != `\;` {
				end++
			}
			if words := args[i+1 : end]; len(files) > 0 {
				in.argvs = append(in.argvs, with(words, "{}", files)...)
			} else {
				in.argvs = append(in.argvs, placeholder(words, "{}"))
			}
			i = end
		case "-fprint", "-fprint0", "-fls", "-fprintf":
			if i+1 < len(args) {
				i++
				if !nullDevice(args[i]) {
					in.writes = append(in.writes, args[i])
				}
			}
		}
	}
	return in
}

func fdInner(_ *analysis, _ *Segment, args []string) inner {
	in := inner{}
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "-x", "-X", "--exec", "--exec-batch":
			end := i + 1
			for end < len(args) && args[end] != ";" && args[end] != `\;` {
				end++
			}
			words := args[i+1 : end]
			if len(words) == 1 && strings.Contains(words[0], " ") {
				in.sh(words[0])
			}
			in.argvs = append(in.argvs, placeholder(words, "{}"))
			i = end
		}
	}
	return in
}

// decisive are the programs whose first words decide what they do: fed from a pipe, they can do anything.
var decisive = set("git", engineName, "sudo", "env", "eval", "xargs", "command", "exec", "nohup", "timeout", "busybox", "docker", "npm", "npx", "gh")

func xargsInner(_ *analysis, seg *Segment, args []string) inner {
	in := inner{only: true, apart: true}
	n := skipCluster(args, set("-I", "-n", "-P", "-L", "-d", "-E", "-s", "-a", "-J", "-R", "-S", "--max-args", "--max-procs", "--delimiter",
		"--arg-file", "--max-chars", "--process-slot-var"), "iel")
	cmd := args[n:]
	if len(cmd) == 0 {
		in.only = false
		return in
	}
	mark := ""
	for _, v := range optValues(args[:n], "nPLdEsaRS", "IJ") {
		mark = v
	}
	for _, o := range args[:n] {
		if v, ok := strings.CutPrefix(o, "--replace="); ok {
			mark = v
		} else if o == "--replace" {
			mark = "{}"
		} else if len(o) > 1 && o[0] == '-' && o[1] != '-' {
			if j := strings.IndexAny(o, "nPLdEsaRSIJiel"); j > 0 && o[j] == 'i' {
				if mark = o[j+1:]; mark == "" {
					mark = "{}"
				}
			}
		}
	}
	prog := normProgram(cmd[0], seg.Dialect)
	if text, ok := fedText(seg); ok && len(optValues(args[:n], "nPLdEsIJRS", "a", "--arg-file")) == 0 {
		lines := strings.Split(strings.ReplaceAll(text, "\x00", "\n"), "\n")
		if mark == "" {
			in.argvs = append(in.argvs, append(append([]string{}, cmd...), strings.Fields(strings.Join(lines, " "))...))
			return in
		}
		for i, l := range lines {
			if l = strings.TrimSpace(l); l == "" || i > 20 {
				continue
			}
			w := make([]string, len(cmd))
			for j := range cmd {
				w[j] = strings.ReplaceAll(cmd[j], mark, l)
			}
			in.argvs = append(in.argvs, w)
		}
		return in
	}
	if mark == "" {
		plain := 0
		for _, w := range cmd[1:] {
			if !strings.HasPrefix(w, "-") {
				plain++
			}
		}
		in.hidden = decisive[prog] && plain == 0 || prog == "git" && plain == 1 && contains([]string{"push", "config", "branch", "tag", "reset"}, cmd[1])
	}
	argvs := [][]string{placeholder(cmd, mark)}
	if len(seg.items) > 0 {
		argvs = with(cmd, mark, seg.items)
	}
	if normProgram(cmd[0], seg.Dialect) == "git" && len(cmd) > 1 && mark != "" && strings.Contains(cmd[1], mark) {
		in.hidden = true
	}
	in.argvs = append(in.argvs, argvs...)
	return in
}

func parallelInner(_ *analysis, seg *Segment, args []string) inner {
	in := inner{only: true, apart: true}
	n := skipCluster(args, set("-j", "--jobs", "-P", "--max-procs", "-a", "--arg-file", "-C", "--colsep", "-d", "--delimiter", "-N", "-n", "-L",
		"-I", "-s", "-S", "--sshlogin", "--sshloginfile", "--slf", "--joblog", "--tmpdir", "--results", "--timeout", "--delay", "--retries",
		"--tagstring", "--wd", "--workdir", "--env", "--block", "--recstart", "--recend", "--halt", "--load", "--memfree", "--nice",
		"--basefile", "--return", "--transferfile", "--profile", "-J", "--rpl", "--id", "--semaphorename"), "il")
	var cmd, items []string
	fromPipe := true
	for i := n; i < len(args); i++ {
		if strings.HasPrefix(args[i], ":::") || args[i] == "--" && i > n {
			fromPipe = strings.HasPrefix(args[i], "::::")
			if fromPipe {
				break
			}
			for _, w := range args[i+1:] {
				if !strings.HasPrefix(w, ":::") {
					items = append(items, w)
				}
			}
			break
		}
		cmd = append(cmd, args[i])
	}
	if fromPipe {
		if text, ok := fedText(seg); ok {
			items = strings.Split(text, "\n")
		} else if len(cmd) == 0 || decisive[normProgram(cmd[0], POSIX)] && len(cmd) == 1 {
			in.hidden = true
		}
	}
	text := strings.Join(cmd, " ")
	if len(items) == 0 {
		in.sh(strings.ReplaceAll(text, "{}", computedText))
		return in
	}
	for i, item := range items {
		if i >= 20 {
			break
		}
		switch {
		case len(cmd) == 0:
			in.sh(item)
		case strings.Contains(text, "{}"):
			in.sh(strings.ReplaceAll(text, "{}", item))
		default:
			in.sh(text + " " + item)
		}
	}
	return in
}

func flockInner(_ *analysis, _ *Segment, args []string) inner {
	in := inner{}
	n := skipOpts(args, set("-w", "--timeout", "--wait", "-E", "--conflict-exit-code"))
	if n+1 >= len(args) {
		return in
	}
	in.only = true
	rest := args[n+1:]
	if rest[0] == "-c" || rest[0] == "--command" {
		in.sh(strings.Join(rest[1:], " "))
		return in
	}
	in.argvs = append(in.argvs, rest)
	return in
}

const tarValued = "fCTXIFLHbgKNV"

// tarInner reads the programs tar starts, the archive and the folder it writes, and --remove-files.
func tarInner(_ *analysis, _ *Segment, args []string) inner {
	in := inner{}
	if len(args) > 0 && args[0] != "" && args[0][0] != '-' {
		args = append([]string{"-" + args[0]}, args[1:]...) // the old style: tar czf x.tgz
		// Each letter's value follows in order.
		letters := args[0][1:]
		vals := args[1:]
		var rest []string
		for _, l := range letters {
			if strings.ContainsRune(tarValued, l) && len(vals) > 0 {
				rest = append(rest, "-"+string(l), vals[0])
				vals = vals[1:]
			} else {
				rest = append(rest, "-"+string(l))
			}
		}
		args = append(rest, vals...)
	}
	for _, c := range append(optValues(args, tarValued, "", "--to-command", "--rsh-command", "--info-script", "--new-volume-script", "--use-compress-program"),
		optValues(args, "fCTXLHbgKNV", "IF")...) {
		in.sh(c)
	}
	for _, c := range optValues(args, tarValued, "", "--checkpoint-action") {
		if cmd, ok := strings.CutPrefix(c, "exec="); ok {
			in.sh(cmd)
		}
	}
	creates, extracts := false, false
	for _, a := range args {
		switch {
		case a == "--create" || a == "--append" || a == "--update":
			creates = true
		case a == "--extract" || a == "--get":
			extracts = true
		case strings.HasPrefix(a, "--remove-f"):
			in.deletes = append(in.deletes, operands(args, tarValued)...)
			in.deletes = append(in.deletes, computedText)
		case len(a) > 1 && a[0] == '-' && a[1] != '-':
			cluster := a[1:]
			if j := strings.IndexAny(cluster, tarValued); j >= 0 {
				cluster = cluster[:j+1]
			}
			creates = creates || strings.ContainsAny(cluster, "cru")
			extracts = extracts || strings.Contains(cluster, "x")
		}
	}
	if creates {
		for _, f := range optValues(args, "CTXIFLHbgKNV", "f", "--file") {
			if f != "-" && !nullDevice(f) {
				in.writes = append(in.writes, f)
			}
		}
		files := operands(args, tarValued, "--file", "--directory", "--exclude", "--exclude-from", "--files-from")
		if dirs := optValues(args, "fTXIFLHbgKNV", "C", "--directory"); len(dirs) > 0 {
			files = append(files, members(files, dirs)...)
		}
		in.reads = append(in.reads, files...)
		in.deepen(files)
	}
	if extracts {
		dirs := optValues(args, "fTXIFLHbgKNV", "C", "--directory")
		in.writes = append(in.writes, dirs...)
		in.writes = append(in.writes, members(operands(args, tarValued, "--file", "--directory", "--exclude", "--exclude-from", "--files-from", "--transform",
			"--xform", "--strip-components", "--owner", "--group", "--mode", "--use-compress-program", "--suffix", "--one-top-level"), dirs)...)
	}
	return in
}

func zipInner(_ *analysis, _ *Segment, args []string) inner {
	in := inner{}
	ops := operands(args, "bntzPO", "--unzip-command", "--temp-path", "--suffixes")
	for i, a := range args {
		if (a == "-TT" || a == "--unzip-command") && i+1 < len(args) {
			in.sh(args[i+1])
		}
		if a == "-m" || a == "--move" || len(a) > 1 && a[0] == '-' && a[1] != '-' && strings.Contains(a, "m") {
			in.deletes = append(in.deletes, computedText) // the files go into the archive and off the disk
		}
	}
	if len(ops) > 0 {
		in.writes, in.reads = ops[:1], ops[1:]
		if hasLetter(args, "rR", "bntzPO") || contains(args, "--recurse-paths") {
			in.deepen(in.reads)
		}
	}
	return in
}

// deepen records that folders are read with everything below them.
func (in *inner) deepen(roots []string) {
	for _, r := range roots {
		in.deep = append(in.deep, deepRead{r, true})
	}
}

func unzipInner(_ *analysis, _ *Segment, args []string) inner {
	in := inner{}
	if hasLetter(args, "lptvzZ", "dxP") {
		return in // it lists, tests or prints
	}
	in.writes = optValues(args, "xP", "d")
	if ops := operands(args, "dxP"); len(ops) > 1 {
		in.writes = append(in.writes, members(ops[1:], in.writes)...)
	}
	return in
}

// members are the files an archive is told to write by name, in the folder it is given, if any.
func members(names, dirs []string) []string {
	out := make([]string, 0, len(names))
	for _, n := range names {
		if len(dirs) > 0 {
			n = strings.TrimSuffix(dirs[len(dirs)-1], "/") + "/" + n
		}
		out = append(out, n)
	}
	return out
}

func rsyncInner(_ *analysis, _ *Segment, args []string) inner {
	in := inner{}
	for _, c := range optValues(args, "fTBM@", "e", "--rsh", "--rsync-path") {
		in.sh(c)
	}
	return in
}

// sshInner reads the commands ssh, scp and sftp run on this machine: a proxy or local command, another ssh program.
// What runs on the other machine is a network matter, unless that machine is this one.
func sshInner(_ *analysis, seg *Segment, args []string) inner {
	in := inner{}
	prog := normProgram(seg.raw, seg.Dialect)
	valued := "BbcDEeFIiJLlmOPpQRSWw"
	if prog != "ssh" && prog != "autossh" {
		valued = "cDFiJloPSX"
		for _, c := range optValues(args, "cFiJloPX", "SD") {
			in.sh(c)
		}
	}
	for _, o := range optValues(args, valued, "o") {
		name, cmd, ok := strings.Cut(o, "=")
		if !ok {
			name, cmd, _ = strings.Cut(strings.TrimSpace(o), " ")
		}
		switch strings.ToLower(strings.TrimSpace(name)) {
		case "proxycommand", "localcommand", "knownhostscommand", "xauthlocation":
			if c := strings.TrimSpace(cmd); !strings.EqualFold(c, "none") {
				in.sh(c)
			}
		}
	}
	if prog == "ssh" || prog == "autossh" {
		if ops := commandWords(args, valued+"o"); len(ops) > 1 {
			host := ops[0][strings.LastIndexByte(ops[0], '@')+1:]
			if host == "localhost" || host == "127.0.0.1" || host == "::1" {
				in.sh(strings.Join(commandWords(ops[1:], valued+"o"), " "))
			}
		}
	} else if ops := operands(args, valued+"o"); len(ops) > 1 {
		in.reads = append(in.reads, ops[:len(ops)-1]...)
		if dst := ops[len(ops)-1]; !strings.Contains(dst, ":") || driveLetter(dst) {
			in.writes = append(in.writes, dst)
		}
	}
	return in
}

var fzfExec = newPattern(`(?:execute(?:-silent|-multi)?|become|reload(?:-sync)?|preview|transform)[(:\[{]([^)\]}]*)`)

func fzfInner(_ *analysis, _ *Segment, args []string) inner {
	in := inner{}
	for _, c := range optValues(args, "", "", "--preview") {
		in.sh(c)
	}
	for _, b := range optValues(args, "", "", "--bind") {
		for _, m := range fzfExec.FindAllStringSubmatch(b, -1) {
			in.sh(m[1])
		}
	}
	return in
}

// keyNames are the names tmux and screen give keys, in place of the characters they type.
var keyNames = map[string]string{"enter": "\n", "c-m": "\n", "c-j": "\n", "kpenter": "\n", "space": " ", "tab": " ", "c-c": "\n", "c-u": "\n", "escape": "\n"}

// typedText joins what "send-keys" types.
func typedText(keys []string) string {
	var b strings.Builder
	for _, k := range keys {
		if t, ok := keyNames[strings.ToLower(k)]; ok {
			b.WriteString(t)
		} else {
			b.WriteString(k)
		}
	}
	return b.String()
}

// tmuxInner reads the commands tmux runs in its windows, and the text it types into them.
func tmuxInner(_ *analysis, seg *Segment, args []string) inner {
	in := inner{}
	args = args[skipOpts(args, set("-L", "-S", "-f", "-c", "-T")):]
	for len(args) > 0 {
		end := 0
		for end < len(args) && args[end] != ";" && args[end] != `\;` {
			end++
		}
		cmd := args[:end]
		args = args[min(end+1, len(args)):]
		if len(cmd) == 0 {
			continue
		}
		sub, rest := cmd[0], cmd[1:]
		runs := func(valued string) {
			if ops := commandWords(rest, valued); len(ops) == 1 {
				in.sh(ops[0])
			} else if len(ops) > 1 {
				in.argvs = append(in.argvs, ops)
			}
		}
		window := strings.Join(optValues(rest, "bnNc", "t"), " ")
		switch sub {
		case "new-session", "new":
			runs("cefFnstxy")
		case "new-window", "neww", "split-window", "splitw", "respawn-pane", "respawnp", "respawn-window", "respawnw":
			runs("ceFntlp")
		case "run-shell", "run", "pipe-pane", "pipep":
			runs("cdt")
		case "display-popup", "popup":
			runs("bcdehsStTwxy")
		case "if-shell", "if":
			for _, c := range operands(rest, "t") {
				in.sh(c)
			}
		case "send-keys", "send":
			text := typedText(operands(rest, "tNc"))
			seg.Values = append(seg.Values, text)
			seg.types = seg.types || agentWindow(window)
			in.sh(text)
		case "set-buffer", "setb":
			seg.Values = append(seg.Values, strings.Join(operands(rest, "bnt"), " "))
		case "paste-buffer", "pasteb", "load-buffer", "loadb", "source-file", "source":
			seg.types = seg.types || agentWindow(window)
			in.hidden = true // types or runs text the guard does not see
		case "set-hook", "bind-key", "bind", "set-option", "set", "command-prompt", "confirm-before":
			if ops := operands(rest, "tTpI"); len(ops) > 1 {
				in.trials = append(in.trials, ops[1:])
				for _, w := range ops[1:] {
					if strings.Contains(w, " ") {
						in.sh(strings.TrimPrefix(strings.TrimPrefix(w, "run-shell "), "run "))
					}
				}
			}
		}
	}
	return in
}

func screenInner(_ *analysis, seg *Segment, args []string) inner {
	in := inner{}
	for i, a := range args {
		if a != "-X" {
			continue
		}
		cmd := args[i+1:]
		if len(cmd) > 0 && cmd[0] == "-p" {
			cmd = cmd[min(2, len(cmd)):]
		}
		if len(cmd) < 2 {
			return in
		}
		switch cmd[0] {
		case "stuff":
			seg.types = agentWindow(strings.Join(optValues(args[:i], "ceEhpsT", "St"), " "))
			text := ansiC([]rune(strings.NewReplacer("^M", "\n", "^J", "\n").Replace(strings.Join(cmd[1:], " "))))
			seg.Values = append(seg.Values, text)
			in.sh(text)
		case "exec", "screen":
			in.trials = append(in.trials, cmd[1:], operands(cmd[1:], "tTh"))
		case "paste", "readbuf", "source", "eval":
			in.hidden = true
		}
		return in
	}
	if ops := commandWords(args, "ceEhpsStT"); len(ops) > 0 {
		in.argvs = append(in.argvs, ops)
	}
	return in
}

// agentWindow reports whether the name of a terminal window, pane or session names an agent tool.
func agentWindow(name string) bool {
	for _, w := range strings.FieldsFunc(strings.ToLower(name), func(r rune) bool { return !nameRune(r, true) && r != '-' }) {
		if agentToolName(w) != "" {
			return true
		}
	}
	return false
}

// atInner reads the commands at and batch run later, from standard input.
func atInner(_ *analysis, seg *Segment, _ []string) inner {
	in := inner{}
	if text, ok := fedText(seg); ok {
		in.sh(text)
	}
	return in
}

func crontabInner(_ *analysis, seg *Segment, args []string) inner {
	in := inner{}
	text, ok := fedText(seg)
	if !ok || !contains(args, "-") && len(operands(args, "u")) > 0 {
		return in
	}
	for _, l := range strings.Split(text, "\n") {
		fs := strings.Fields(l)
		switch {
		case len(fs) == 0 || strings.HasPrefix(fs[0], "#"):
		case strings.HasPrefix(fs[0], "@"):
			in.sh(strings.Join(fs[1:], " "))
		case len(fs) > 5:
			in.sh(strings.Join(fs[5:], " "))
		}
	}
	return in
}

// debuggerInner reads the commands gdb and lldb are started with, and the program they start.
func debuggerInner(_ *analysis, _ *Segment, args []string) inner {
	in := inner{}
	cmds := append(after(args, "-ex", "--ex", "-iex", "--iex", "-eval-command", "--eval-command"), optValues(args, "", "oOQkK", "--one-line", "--one-line-before-file", "--eval-command")...)
	for _, c := range cmds {
		c = strings.TrimSpace(c)
		for _, p := range []string{"platform shell ", "shell ", "!", "pipe "} {
			if r, ok := strings.CutPrefix(c, p); ok {
				in.sh(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(r), "-h ")))
				break
			}
		}
		for _, p := range []string{"python ", "py ", "script ", "python-interactive "} {
			if r, ok := strings.CutPrefix(c, p); ok {
				in.merge(codeInner("python3", r))
				in.deletes = append(in.deletes, codeDeletes(r)...)
			}
		}
	}
	for i, a := range args {
		if (a == "--args" || a == "-args" || a == "--") && i+1 < len(args) {
			in.argvs = append(in.argvs, args[i+1:])
			break
		}
	}
	return in
}

var (
	sqlShell   = newPattern(`(?im)(?:^|;)\s*(?:\\!|\.(?:shell|system)\b|system\b)\s*(.+)$|\\!\s*(.+)$`)
	sqlPipe    = newPattern(`(?im)(?:\\(?:o|g|gx|w)|\.(?:output|once|import|read|excel)|\bpager)\s+['"]?\|?\s*([^'"\n]*)`)
	sqlFile    = newPattern(`(?im)(?:^|;|\s)(?:\\(?:o|w)|\.(?:output|once|save|backup|log|clone)|tee)\s+(?:main\s+)?['"]?([^|\s'";]+)`)
	sqlRead    = newPattern(`(?im)(?:\\i[r]?|\.read|\bsource|\breadfile\s*\()\s*['"]?([^|\s'";)]+)`)
	sqlWrite   = newPattern(`(?i)\bwritefile\s*\(\s*'([^']+)'`)
	sqlProgram = newPattern(`(?i)\bprogram\s+'([^']+)'`)
)

// sqlInner reads the shell commands and files of the database shells: sqlite3's .shell and .output, psql's \! and \o,
// mysql's system and tee.
func sqlInner(_ *analysis, seg *Segment, args []string) inner {
	in := inner{}
	var texts []string
	switch normProgram(seg.raw, seg.Dialect) {
	case "sqlite3":
		texts = append(texts, after(args, "-cmd", "--cmd")...)
		for i := 0; i < len(args); i++ { // sqlite3 [options] <file> [command…]
			if len(args[i]) > 1 && args[i][0] == '-' {
				if contains([]string{"cmd", "init", "separator", "nullvalue", "maxsize", "mmap", "vfs", "lookaside", "pagecache", "heap", "newline"}, strings.TrimLeft(args[i], "-")) {
					i++
				}
				continue
			}
			in.reads = append(in.reads, args[i])
			texts = append(texts, args[i+1:]...)
			break
		}
	case "psql":
		texts = optValues(args, "dfhpUvoPFRTL", "c", "--command")
		for _, o := range optValues(args, "dfhpUvPFRTLc", "oL", "--output", "--log-file") {
			if cmd, ok := strings.CutPrefix(o, "|"); ok {
				in.sh(cmd)
			} else {
				in.writes = append(in.writes, o)
			}
		}
	default:
		texts = optValues(args, "uhPDS", "e", "--execute", "--init-command")
		for _, c := range optValues(args, "", "", "--pager") {
			in.sh(c)
		}
		in.writes = append(in.writes, optValues(args, "", "", "--tee")...)
	}
	if text, ok := fedText(seg); ok {
		texts = append(texts, text)
	}
	for _, t := range texts {
		for _, m := range sqlShell.FindAllStringSubmatch(t, -1) {
			in.sh(m[1] + m[2])
		}
		for _, m := range sqlPipe.FindAllStringSubmatchIndex(t, -1) {
			if strings.Contains(t[m[0]:m[2]], "|") || strings.HasPrefix(strings.ToLower(strings.TrimSpace(t[m[0]:m[1]])), "pager") {
				in.sh(t[m[2]:m[3]])
			}
		}
		for _, m := range sqlProgram.FindAllStringSubmatch(t, -1) {
			in.sh(m[1])
		}
		for _, m := range append(sqlFile.FindAllStringSubmatch(t, -1), sqlWrite.FindAllStringSubmatch(t, -1)...) {
			if m[1] != "stdout" && m[1] != "off" {
				in.writes = append(in.writes, m[1])
			}
		}
		for _, m := range sqlRead.FindAllStringSubmatch(t, -1) {
			in.reads = append(in.reads, m[1])
		}
	}
	return in
}

var makeShell = newPattern(`\$[({]shell\s+([^)}]*)[)}]|!=\s*(.+)`)

// makeInner reads the shell and the makefile text given on make's command line, and a makefile on standard input.
func makeInner(_ *analysis, seg *Segment, args []string) inner {
	in := inner{}
	text := strings.Join(optValues(args, "CfIjloW", "E", "--eval"), "\n")
	in.recipes(text)
	for _, a := range args {
		if name, v, ok := strings.Cut(a, "="); ok && !strings.HasPrefix(a, "-") {
			if prog := normProgram(v, POSIX); (strings.TrimRight(name, ":+?") == "SHELL" || name == ".SHELLFLAGS") && !strings.HasSuffix(prog, "sh") {
				in.sh(v) // another shell is no more than that
			}
			text += "\n" + v
		}
	}
	for _, f := range optValues(args, "CIjloWE", "f", "--file", "--makefile") {
		if t, ok := fedText(seg); ok && (f == "-" || stdinFile(f)) {
			text += "\n" + t
			in.recipes(t)
		} else if f == computedText || f == "-" {
			in.hidden = true
		}
	}
	for _, m := range makeShell.FindAllStringSubmatch(text, -1) {
		in.sh(m[1] + m[2])
	}
	return in
}

// recipes judges the command lines of a makefile's rules.
func (in *inner) recipes(text string) {
	for _, l := range strings.Split(text, "\n") {
		if r, ok := strings.CutPrefix(l, "\t"); ok {
			in.sh(strings.ReplaceAll(strings.TrimLeft(r, "@-+ "), "$$", "$"))
		} else if _, r, ok := strings.Cut(l, ";"); ok && strings.Contains(l, ":") {
			in.sh(strings.ReplaceAll(strings.TrimLeft(r, "@-+ "), "$$", "$"))
		}
	}
}

// goInner reads the programs and files in the go command's own options.
func goInner(_ *analysis, _ *Segment, args []string) inner {
	in := inner{}
	if n := goRunPackage(args); n > 0 {
		args = args[:n] // what follows goes to the program
	}
	for i, a := range args {
		if a == "--" || a == "-args" || a == "--args" {
			break // what follows goes to the test program
		}
		name, v, has := strings.Cut(strings.Replace(a, "--", "-", 1), "=")
		if !has && i+1 < len(args) {
			v = args[i+1]
		}
		switch name {
		case "-exec", "-toolexec", "-vettool":
			in.sh(v)
		case "-o", "-coverprofile", "-cpuprofile", "-memprofile", "-blockprofile", "-mutexprofile", "-trace", "-outputdir", "-debug-trace":
			if !nullDevice(v) {
				in.writes = append(in.writes, v)
			}
		}
	}
	return in
}

// justInner reads the command of "just --command <command>".
func justInner(_ *analysis, _ *Segment, args []string) inner {
	in := inner{}
	for i, a := range args {
		if a == "--command" || len(a) > 1 && a[0] == '-' && a[1] != '-' && strings.HasSuffix(a, "c") {
			in.argvs = append(in.argvs, args[i+1:])
			break
		}
		if !strings.HasPrefix(a, "-") && (i == 0 || !strings.HasPrefix(args[i-1], "-")) {
			break // a recipe and its arguments
		}
	}
	return in
}

// mount is a folder of this machine that a container sees under another path.
type mount struct{ src, dst string }

// knownOptions are a program's options, in a form that tells whether the word after one is its value.
type knownOptions struct{ value, flags map[string]bool }

func options(value, flags string) knownOptions {
	return knownOptions{set(strings.Fields(value)...), set(strings.Fields(flags)...)}
}

// skipKnown is skipOpts for a program that takes no shortened option names; unsure is set when an option is not known,
// so that the word after it may be its value.
func skipKnown(args []string, o knownOptions) (n int, unsure bool) {
	for n < len(args) {
		a := args[n]
		if a == "--" {
			return n + 1, unsure
		}
		if len(a) < 2 || a[0] != '-' {
			return n, unsure
		}
		n++
		if a[1] == '-' {
			switch {
			case strings.Contains(a, "=") || o.flags[a]:
			case o.value[a]:
				n++
			default:
				unsure = true
			}
			continue
		}
		for k := 1; k < len(a) && a[k] != '='; k++ {
			if f := "-" + a[k:k+1]; o.value[f] {
				if k == len(a)-1 {
					n++
				}
				break
			} else if !o.flags[f] {
				unsure = true
				break
			}
		}
	}
	return min(n, len(args)), unsure
}

// The options of docker, podman and nerdctl, of their compose, and of run and exec in all of them.
var (
	dockerGlobals = options("-H --host -c --context -l --log-level --config --connection --url --tlscacert --tlscert --tlskey --root --runroot "+
		"--storage-driver --storage-opt --identity --cgroup-manager --log-opt --namespace -n --address -a --snapshotter --data-root --module --events-backend "+
		"--network-cmd-path --runtime --tmpdir --volumepath --conmon --ssh --out", "-D --debug --tls --tlsverify -v --version --help -h -r --remote --syslog --noout "+
		"--insecure-registry --experimental --transient-store")
	composeGlobals = options("-f --file -p --project-name --profile --env-file --project-directory --ansi --parallel --progress --workdir --podman-args --in-pod",
		"--all-resources --compatibility --dry-run --verbose -v --version --help -h --no-ansi")
	dockerRun = options("-a --attach --add-host --annotation --arch --authfile --blkio-weight --blkio-weight-device --cap-add --cap-drop --cgroup-conf "+
		"--cgroup-parent --cgroupns --cgroups --cidfile --conmon-pidfile -c --cpu-count --cpu-percent --cpu-period --cpu-quota --cpu-rt-period --cpu-rt-runtime "+
		"--cpu-shares --cpus --cpuset-cpus --cpuset-mems --creds --decryption-key --detach-keys --device --device-cgroup-rule --device-read-bps --device-read-iops "+
		"--device-write-bps --device-write-iops --dns --dns-opt --dns-option --dns-search --domainname --entrypoint -e --env --env-file --env-from-file --env-merge "+
		"--expose --gidmap --gpus --group-add --group-entry --health-cmd --health-interval --health-log-destination --health-max-log-count --health-max-log-size "+
		"--health-on-failure --health-retries --health-start-interval --health-start-period --health-startup-cmd --health-startup-interval --health-startup-retries "+
		"--health-startup-success --health-startup-timeout --health-timeout -h --hostname --hosts-file --hostuser --image-volume --index --init-path --io-maxbandwidth "+
		"--io-maxiops --ip --ip6 --ipc --ipfs-address --isolation --kernel-memory -l --label --label-file --link --link-local-ip --log-driver --log-opt --log-size-max "+
		"--mac-address -m --memory --memory-reservation --memory-swap --memory-swappiness --mount --name --namespace --net --net-alias --network --network-alias "+
		"--oom-score-adj --os --passwd-entry --personality --pid --pidfile --pids-limit --platform --pod --pod-id-file --preserve-fd --preserve-fds -p --publish "+
		"--pull --rdt-class --requires --restart --retry --retry-delay --runtime --sdnotify --seccomp-policy --secret --security-opt --shm-size --shm-size-systemd "+
		"--stop-signal --stop-timeout --storage-opt --subgidname --subuidname --sysctl --systemd --timeout --tmpfs --tz --uidmap --ulimit --umask --umount --unsetenv "+
		"-u --user --userns --uts --variant --verify -v --volume --volume-driver --volumes-from -w --workdir",
		"--build -d --detach --disable-content-trust --env-host --help --http-proxy --init --insecure-registry -i --interactive --no-TTY --no-deps --no-healthcheck "+
			"--no-hostname --no-hosts --no-tty --oom-kill-disable --passwd -P --privileged --publish-all -q --quiet --quiet-build --quiet-pull --read-only "+
			"--read-only-tmpfs --remove-orphans --replace --rm --rmi --rootfs --service-ports --sig-proxy -T --tls-verify -t --tty --unsetenv-all --use-aliases "+
			"--use-api-socket")
)

// containerInner reads what "docker run" and "docker exec" start in a container. A container that has none of the
// machine's folders deletes and writes only its own files, so only a command with a mounted folder, one in a container
// that runs already, or one of a compose service, whose folders a file names, is judged; paths that a mount on the line
// maps are judged as the machine's.
func containerInner(_ *analysis, seg *Segment, args []string) inner {
	in := inner{}
	n, unsure := skipKnown(args, dockerGlobals)
	if n < len(args) && args[n] == "container" {
		n++
	}
	compose := n < len(args) && args[n] == "compose"
	if compose {
		m, more := skipKnown(args[n+1:], composeGlobals)
		n, unsure = n+1+m, unsure || more
	}
	if n < len(args) && args[n] == "cp" {
		ops := operands(args[n+1:], "")
		for i, p := range ops[:min(2, len(ops))] {
			switch {
			case p == "-" || strings.Contains(p, ":") && !driveLetter(p): // standard input, or a file in a container
			case i == 0:
				in.reads = append(in.reads, p)
			default:
				in.writes = append(in.writes, p, strings.TrimSuffix(p, "/")+"/"+path.Base(strings.ReplaceAll(ops[0], ":", "/")))
			}
		}
		return in
	}
	if n < len(args) && (args[n] == "save" || args[n] == "export" || args[n] == "image") {
		in.writes = optValues(args[n+1:], "", "o", "--output")
		return in
	}
	if n >= len(args) || args[n] != "run" && args[n] != "exec" {
		in.hidden = unsure && (contains(args, "run") || contains(args, "exec"))
		return in
	}
	exec := args[n] == "exec"
	rest := args[n+1:]
	m, more := skipKnown(rest, dockerRun)
	if unsure = unsure || more; unsure {
		// Whether the word after an option the guard does not know is its value decides where the command starts.
		in.hidden = exec || compose || hasLetter(rest, "v", "aechlmpuw") || len(optValues(rest, "aechlmpuwv", "", "--volume", "--mount")) > 0
	}
	var mounts []mount
	for _, v := range optValues(rest[:m], "aechlmpuw", "v", "--volume") {
		if driveLetter(v) {
			src, dst, _ := strings.Cut(v[2:], ":")
			mounts = append(mounts, mount{v[:2] + src, strings.SplitN(dst, ":", 2)[0]})
			continue
		}
		if parts := strings.Split(v, ":"); len(parts) > 1 && strings.ContainsAny(parts[0], `/\.~$`) {
			mounts = append(mounts, mount{parts[0], parts[1]})
		}
	}
	for _, v := range optValues(rest[:m], "aechlmpuwv", "", "--mount") {
		var x mount
		for _, kv := range strings.Split(v, ",") {
			switch k, val, _ := strings.Cut(kv, "="); k {
			case "source", "src":
				x.src = val
			case "target", "dst", "destination":
				x.dst = val
			}
		}
		if strings.Contains(v, "type=bind") {
			mounts = append(mounts, x)
		}
	}
	for _, x := range mounts {
		in.reads = append(in.reads, x.src)
		in.deepen([]string{x.src})
	}
	if m >= len(rest) || !exec && !compose && len(mounts) == 0 {
		return in
	}
	words := append([]string{}, rest[m+1:]...)
	for _, e := range optValues(rest[:m], "aechlmpuwv", "", "--entrypoint") {
		words = append([]string{e}, words...)
	}
	if len(words) == 0 {
		return in
	}
	workdir := "/"
	for _, w := range optValues(rest[:m], "aechlmpuv", "w", "--workdir") {
		workdir = w
	}
	seg.box = &box{mounts: mounts, workdir: workdir}
	in.boxed = append(in.boxed, words)
	return in
}

func composeInner(a *analysis, seg *Segment, args []string) inner {
	return containerInner(a, seg, append([]string{"compose"}, args...))
}

// box is where a command in a container runs.
type box struct {
	mounts  []mount
	workdir string
}

// onHost returns the machine's path of a path in the container; ok is false when no mounted folder holds it.
func (b *box) onHost(p string) (string, bool) {
	p = strings.ReplaceAll(p, `\`, "/")
	if !strings.HasPrefix(p, "/") {
		p = path.Join(b.workdir, p)
	}
	p = path.Clean(p)
	for _, m := range b.mounts {
		dst := path.Clean(m.dst)
		if p == dst {
			return m.src, true
		}
		if rest, ok := strings.CutPrefix(p, strings.TrimSuffix(dst, "/")+"/"); ok {
			return strings.TrimSuffix(m.src, "/") + "/" + rest, true
		}
	}
	return "", false
}

func (b *box) paths(ps []string) []string {
	var out []string
	for _, p := range ps {
		if h, ok := b.onHost(p); ok {
			out = append(out, h)
		}
	}
	return out
}

var socatExec = newPattern(`(?i)\b(?:exec|system|shell):\s*["']?([^,]*)`)

func socatInner(_ *analysis, _ *Segment, args []string) inner {
	in := inner{}
	for _, a := range args {
		for _, m := range socatExec.FindAllStringSubmatch(a, -1) {
			in.sh(strings.Trim(m[1], `"'`))
		}
	}
	return in
}

func watchexecInner(_ *analysis, _ *Segment, args []string) inner {
	in := inner{}
	ops := commandWords(args, "weidsfoFE", "--watch", "--exts", "--ignore", "--filter", "--signal", "--delay-run", "--debounce", "--workdir", "--env", "--shell", "--on-busy-update", "--stop-signal", "--stop-timeout")
	if len(ops) == 1 {
		in.sh(ops[0])
	} else if len(ops) > 1 {
		in.argvs = append(in.argvs, ops)
	}
	return in
}

var diffPaths = newPattern(`(?m)^(?:\+\+\+|---|rename (?:from|to)|copy to) (?:[ab]/)?([^\t\n]+)`)

// diffFiles are the files a patch given on standard input changes, and those it deletes.
func diffFiles(seg *Segment) (writes, deletes []string) {
	text, ok := fedText(seg)
	if !ok {
		return nil, nil
	}
	for _, m := range diffPaths.FindAllStringSubmatch(text, -1) {
		if p := strings.TrimSpace(m[1]); p != "/dev/null" && !contains(writes, p) {
			writes = append(writes, p)
		}
	}
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		if strings.HasPrefix(l, "+++ /dev/null") && i > 0 {
			p := strings.TrimPrefix(strings.TrimPrefix(lines[i-1], "--- "), "a/")
			deletes = append(deletes, strings.TrimSpace(p))
		}
	}
	return writes, deletes
}

func patchInner(_ *analysis, seg *Segment, args []string) inner {
	in := inner{}
	in.writes, in.deletes = diffFiles(seg)
	in.writes = append(in.writes, optValues(args, "pFgBVYziDdr", "o", "--output")...)
	if ops := operands(args, "pFgBVYziDdro", "--input", "--directory", "--strip", "--output"); len(ops) > 0 {
		in.writes = append(in.writes, ops[0])
	}
	return in
}

func curlInner(_ *analysis, _ *Segment, args []string) inner {
	const valued = "AbCdDeEFhHKmPQrtTuUvwxXyYz"
	in := inner{writes: optValues(args, valued+"c", "o", "--output", "--output-dir")}
	in.writes = append(in.writes, optValues(args, strings.ReplaceAll(valued, "D", "")+"o", "Dc", "--dump-header", "--cookie-jar", "--trace", "--trace-ascii", "--stderr")...)
	for i, w := range in.writes {
		if w == "-" {
			in.writes[i] = "/dev/stdout"
		}
	}
	in.reads = optValues(args, strings.ReplaceAll(strings.ReplaceAll(valued, "T", ""), "K", "")+"oc", "TK", "--upload-file", "--config")
	for _, d := range optValues(args, strings.ReplaceAll(strings.ReplaceAll(valued, "d", ""), "F", "")+"oc", "dF", "--data", "--data-binary", "--data-raw", "--data-urlencode", "--data-ascii", "--form", "--json") {
		if _, f, ok := strings.Cut(d, "@"); ok {
			in.reads = append(in.reads, strings.SplitN(f, ";", 2)[0])
		}
	}
	return in
}

// gitInner reads the commands and files in git's own options, after its arguments were normalised.
func gitInner(an *analysis, seg *Segment) inner {
	in := inner{}
	pos := seg.Positional()
	sub := ""
	if len(pos) > 0 {
		sub = pos[0]
	}
	// An editor or pager given for one command is a command of its own: "-c core.editor=true" and
	// "-c core.pager=cat" pass, and a command there is judged like any other.
	for _, a := range seg.Args {
		kv, ok := strings.CutPrefix(a, "-c=")
		k, v, _ := strings.Cut(kv, "=")
		k = strings.ToLower(k)
		in.hidden = in.hidden || ok && strings.Contains(k, "$") && !seg.known // which setting it is is computed
		if ok && (k == "core.editor" || k == "sequence.editor" || k == "core.pager" || strings.HasPrefix(k, "pager.")) {
			in.sh(v)
		}
	}
	if sub == "" {
		return in
	}
	if strings.Contains(sub, "$") && !seg.known {
		in.hidden = true // git $x: the subcommand is computed
		return in
	}
	// raw are the arguments after the subcommand as they are written.
	raw := seg.argv
	for i, a := range raw {
		if a == sub {
			raw = raw[i+1:]
			break
		}
	}
	long := func(names ...string) []string { return optValues(raw, "", "", names...) }
	switch sub {
	case "for-each-repo":
		in.argvs = append(in.argvs, append([]string{"git"}, commandWords(raw, "", "--config")...))
	case "bisect":
		if len(pos) > 1 && pos[1] == "run" {
			for i, a := range raw {
				if a == "run" {
					in.argvs = append(in.argvs, raw[i+1:])
					break
				}
			}
		}
	case "submodule":
		for i, a := range raw {
			if a != "foreach" {
				continue
			}
			rest := raw[i+1:]
			for len(rest) > 0 && strings.HasPrefix(rest[0], "-") {
				rest = rest[1:]
			}
			in.sh(strings.Join(rest, " "))
			break
		}
	case "rebase":
		for _, c := range optValues(raw, "sXCO", "x", "--exec") {
			in.sh(c)
		}
	case "difftool", "mergetool":
		for _, c := range optValues(raw, "tO", "x", "--extcmd") {
			in.sh(c)
		}
	case "diff", "log", "whatchanged":
		// A diff prints the lines of the files it names; log does only with a patch.
		shown := sub != "log"
		for _, a := range raw {
			switch a {
			case "-p", "-u", "--patch", "--cc", "-c", "-m", "--patch-with-stat", "--patch-with-raw":
				shown = true
			case "--stat", "--shortstat", "--numstat", "--name-only", "--name-status", "--quiet", "--raw", "--summary", "-s", "--no-patch":
				if !contains(raw, "-p") && !contains(raw, "--patch") {
					shown = false
				}
			}
			if r, ok := strings.CutPrefix(a, "-L"); ok {
				if i := strings.LastIndexByte(r, ':'); i >= 0 {
					in.reads = append(in.reads, r[i+1:])
				}
			}
		}
		if shown {
			in.reads = append(in.reads, pos[1:]...)
		}
	case "grep":
		if len(pos) > 2 {
			in.reads = append(in.reads, pos[2:]...)
		}
		for _, a := range raw {
			for _, p := range []string{"--open-files-in-pager=", "-O"} {
				if c, ok := strings.CutPrefix(a, p); ok && c != "" {
					in.sh(c)
				}
			}
		}
	case "clone", "fetch", "pull", "ls-remote", "push", "fetch-pack", "send-pack":
		letters := ""
		if sub == "clone" {
			letters = "u"
		}
		for _, c := range append(long("--upload-pack", "--receive-pack", "--exec"), optValues(raw, "bcoj", letters)...) {
			in.sh(c)
		}
		if sub == "clone" {
			for _, kv := range optValues(raw, "buoj", "c", "--config") {
				seg.Args = append(seg.Args, "-c="+kv) // clone's own way to give a setting
			}
		}
		for _, p := range pos[1:] {
			if c, ok := strings.CutPrefix(p, "ext::"); ok {
				in.sh(strings.ReplaceAll(c, "% ", " "))
			}
		}
	case "show", "cat-file":
		for _, p := range pos[1:] {
			if _, f, ok := strings.Cut(p, ":"); ok {
				in.reads = append(in.reads, f)
			}
		}
	case "archive":
		in.writes = append(in.writes, optValues(raw, "", "o", "--output")...)
		for _, c := range long("--exec") {
			in.sh(c)
		}
	case "format-patch":
		in.writes = append(in.writes, optValues(raw, "nvN", "o", "--output-directory")...)
	case "bundle":
		if len(pos) > 2 && pos[1] == "create" {
			in.writes = append(in.writes, pos[2])
		}
	case "send-email":
		for _, c := range long("--smtp-server", "--to-cmd", "--cc-cmd", "--header-cmd", "--sendmail-cmd") {
			if strings.ContainsAny(c, "/ ") {
				in.sh(c)
			}
		}
	case "apply", "am":
		if len(pos) == 1 || contains(raw, "-") {
			in.writes, in.deletes = diffFiles(seg)
		}
	case "config":
		if n := len(pos); n > 2 && !contains(seg.Args, "--get") {
			in.writes = append(in.writes, optValues(raw, "", "f", "--file")...)
		}
	}
	if sub == "push" && !seg.known {
		for i, a := range pos[1:] {
			in.hidden = in.hidden || strings.Contains(a, "$") && (i == 0 || mayBeProtected(a, an.guarded)) // what is pushed, and where, is computed
		}
	}
	if sub == "clone" && len(pos) > 2 {
		in.writes = append(in.writes, pos[2])
	}
	for _, f := range long("--output") {
		if sub != "archive" && !nullDevice(f) {
			in.writes = append(in.writes, f) // log, diff and show write their output there
		}
	}
	return in
}

// refHoles are the parts of a ref that the shell fills in.
var refHoles = newPattern(`\$\(\)|\$\{[^}]*\}|\$\w+`)

// mayBeProtected reports whether a refspec that holds computed parts can name a protected branch: "v$V" cannot be
// main, "$X", "m$X" and "x:$Y" can.
func mayBeProtected(ref string, protected []string) bool {
	if refHoles.MatchString(strings.TrimLeft(ref, "+")[:min(1, len(strings.TrimLeft(ref, "+")))]) || strings.HasPrefix(strings.TrimLeft(ref, "+"), "$") {
		return true
	}
	if i := strings.LastIndexByte(ref, ':'); i >= 0 {
		ref = ref[i+1:]
	}
	shape := refHoles.ReplaceAllString(branchName(ref), "*")
	for _, b := range protected {
		if ok, err := path.Match(shape, b); ok || err != nil || strings.HasPrefix(shape, "*") {
			return true
		}
		if strings.Contains(shape, "*") && globsMeet(shape+"/**", b) {
			return true // the computed part may hold a slash
		}
	}
	return len(protected) == 0 && strings.HasPrefix(shape, "*")
}
