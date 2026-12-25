package guard

import (
	"strings"
)

// windowsInner are the programs of PowerShell and cmd.exe that run a command their arguments give.
var windowsInner = map[string]func(*analysis, *Segment, []string) inner{
	"powershell": powershellInner, "pwsh": powershellInner, "powershell_ise": powershellInner,
	"cmd":                     cmdInner,
	"invoke-expression":       invokeExpressionInner,
	"start-process":           startProcessInner,
	"foreach-object":          forEachInner,
	"forfiles":                forfilesInner,
	"new-object":              newObjectInner,
	"wmic":                    wmicInner,
	"schtasks":                schtasksInner,
	"invoke-cimmethod":        psCommandLineInner,
	"invoke-wmimethod":        psCommandLineInner,
	"new-scheduledtaskaction": scheduledActionInner,
	"mshta":                   scriptURLInner,
	"certutil":                certutilInner,
	"invoke-webrequest":       psFileInner("outfile", "infile"),
	"invoke-restmethod":       psFileInner("outfile", "infile"),
	"export-csv":              psFileInner("path literalpath filepath", ""),
	"export-clixml":           psFileInner("path literalpath", ""),
	"start-transcript":        psFileInner("path literalpath outputdirectory", ""),
	"expand-archive":          psFileInner("destinationpath", "path"),
	"compress-archive":        psFileInner("destinationpath", "path"),
	"set-itemproperty":        psFileInner("path literalpath", ""),
	"clear-item":              psFileInner("path literalpath", ""),
	"set-item":                psFileInner("path literalpath", ""),
	"set-acl":                 psFileInner("path literalpath", ""),
	"import-module":           psFileInner("", "name"),
}

// cmdWords writes the words of a cmd.exe command as cmd.exe reads them: "@del x", "del/q x", "del,x", "cmd/c del x"
// and the quoted command of "for /f" all start with their program.
func cmdWords(w []string) []string {
	if len(w) == 0 {
		return w
	}
	first := strings.TrimLeft(w[0], "@,;=")
	if first != "" && strings.ContainsRune("'`", rune(first[0])) { // for /f %i in ('del x') do …
		w = append([]string{}, w...)
		first = first[1:]
		w[len(w)-1] = strings.TrimRight(w[len(w)-1], "'`")
		if len(w) == 1 {
			first = strings.TrimRight(first, "'`")
		}
	}
	if first == "" {
		return cmdWords(w[1:])
	}
	out := []string{first}
	if i := strings.IndexAny(first, "/,;="); i > 0 && cmdBuiltins[strings.ToLower(first[:i])] {
		out = []string{first[:i], strings.TrimLeft(first[i:], ",;=")}
		if out[1] == "" {
			out = out[:1]
		}
	}
	return append(out, w[1:]...)
}

// startTitle takes the window's title out of the words of cmd.exe's start: the first quoted word that is not the
// folder of /d.
func startTitle(vals []string, words []tok) []string {
	for at := range vals {
		if !strings.EqualFold(strings.TrimLeft(vals[at], "@,;="), "start") {
			continue
		}
		for i := at + 1; i < len(vals); i++ {
			switch {
			case strings.EqualFold(vals[i], "/d"):
				i++
			case strings.HasPrefix(vals[i], "/"):
			case words[i].quoted:
				vals[i] = ""
				return vals
			default:
				return vals
			}
		}
	}
	return vals
}

// psVerbs are the verbs in the names of PowerShell's own commands.
var psVerbs = set("add", "clear", "compare", "compress", "convert", "convertfrom", "convertto", "copy", "disable", "enable", "enter", "exit", "expand",
	"export", "find", "for", "foreach", "format", "get", "group", "import", "invoke", "join", "limit", "measure", "mount", "move", "new", "out", "pop",
	"publish", "push", "read", "receive", "register", "remove", "rename", "resolve", "restart", "restore", "resume", "save", "select", "send", "set", "show",
	"sort", "split", "start", "stop", "suspend", "tee", "test", "trace", "uninstall", "unregister", "update", "use", "wait", "where", "write")

// psLists writes the lists in a PowerShell command as the command gets them: a program gets each value as a word of
// its own ("git push,--force"), a command of PowerShell gets one value ("Remove-Item a,b").
func psLists(vals []string) []string {
	list := false
	for _, v := range vals {
		list = list || strings.Contains(v, listSep)
	}
	if !list {
		return vals
	}
	prog := normProgram(vals[0], PowerShell)
	verb, _, noun := strings.Cut(prog, "-")
	if noun && psVerbs[verb] || strings.ContainsAny(prog[:1], "[$") || strings.Contains(vals[0], listSep) {
		for i, v := range vals {
			vals[i] = strings.ReplaceAll(v, listSep, ",")
		}
		return vals
	}
	var out []string
	for _, v := range vals {
		if !strings.Contains(v, listSep) {
			out = append(out, v)
			continue
		}
		for _, w := range strings.Split(v, listSep) {
			if w != "" {
				out = append(out, w)
			}
		}
	}
	return out
}

// cmdBuiltins are the programs whose options or first argument cmd.exe takes without a blank before them.
var cmdBuiltins = set("del", "erase", "rd", "rmdir", "copy", "move", "ren", "rename", "type", "md", "mkdir", "dir", "echo", "start", "call",
	"cmd", "cd", "chdir", "pushd", "mklink", "format", "shutdown", "xcopy", "robocopy", "attrib", "powershell", "pwsh")

// cmdInner reads "cmd /c <command>", with "/c" also written "//c" (Git Bash), "/d/c" or "/cdel x".
func cmdInner(_ *analysis, seg *Segment, args []string) inner {
	in := inner{}
	for i, a := range args {
		la := strings.ToLower(a)
		if !strings.HasPrefix(la, "/") {
			break
		}
		at := -1
		for j := 0; j+1 < len(la); j++ {
			if la[j] == '/' && strings.IndexByte("ckr", la[j+1]) >= 0 {
				at = j + 2
				break
			}
		}
		if at < 0 {
			continue
		}
		words := append([]string{}, args[i+1:]...)
		if a[at:] != "" {
			words = append([]string{a[at:]}, words...)
		}
		if len(words) > 0 {
			in.lines = append(in.lines, line{text: strings.Join(words, " "), d: Cmd})
			in.only = true
		}
		return in
	}
	if text, ok := fedText(seg); ok {
		in.lines = append(in.lines, line{text: text, d: Cmd})
	} else if len(seg.FedBy) > 0 && len(args) == 0 {
		in.hidden = true
	}
	return in
}

// psKey is a parameter of powershell.exe without its dash, which may also be "/", "--" or a typographic dash.
func psKey(a string) (string, bool) {
	for _, d := range []string{"--", "-", "/", "–", "—", "―"} {
		if r, ok := strings.CutPrefix(a, d); ok && r != "" {
			return strings.ToLower(r), true
		}
	}
	return "", false
}

var valueFlagPS = set("executionpolicy", "ep", "ex", "exec", "workingdirectory", "wd", "wo", "configurationname", "custompipename", "inputformat",
	"if", "outputformat", "of", "o", "windowstyle", "w", "version", "v", "settingsfile", "psconsolefile", "configurationfile", "encodedarguments", "ea")

func powershellInner(_ *analysis, seg *Segment, args []string) inner {
	in := inner{}
	ps := func(text string) {
		in.lines = append(in.lines, line{text: text, d: PowerShell})
	}
	stdin := func() {
		if text, ok := fedText(seg); ok {
			ps(text)
		} else {
			in.hidden = len(seg.FedBy) > 0
		}
	}
	for i := 0; i < len(args); i++ {
		key, isKey := psKey(args[i])
		if args[i] == "-" {
			stdin()
			return in
		}
		if !isKey {
			// The first word that is no parameter starts the command text (pwsh takes a script file there).
			ps(strings.Join(args[i:], " "))
			in.only = true
			return in
		}
		switch {
		case key == "e" || key == "ec" || len(key) >= 2 && strings.HasPrefix("encodedcommand", key):
			seg.Args = append([]string{}, args...)
			seg.Args[i] = "-encodedcommand" // rule GR-RX-02 judges the segment itself
			return in
		case strings.HasPrefix("command", key) || key == "commandwithargs" || key == "cwa":
			if i+1 >= len(args) {
				return in
			}
			if text := strings.Join(args[i+1:], " "); text != "-" {
				ps(text)
				in.only = true
			} else {
				stdin()
			}
			return in
		case strings.HasPrefix("file", key):
			if i+1 < len(args) && args[i+1] == "-" {
				stdin()
			}
			return in // a script file: nothing to read
		case valueFlagPS[key]:
			i++
		default:
			for _, p := range []string{"executionpolicy", "workingdirectory", "windowstyle", "inputformat", "outputformat", "configurationname"} {
				if len(key) > 2 && strings.HasPrefix(p, key) {
					i++
					break
				}
			}
		}
	}
	if len(seg.FedBy) > 0 || seg.body != "" {
		stdin()
	}
	return in
}

func invokeExpressionInner(_ *analysis, seg *Segment, args []string) inner {
	in := inner{}
	var words []string
	for _, a := range args {
		if !strings.EqualFold(a, "-command") {
			words = append(words, a)
		}
	}
	if len(words) > 0 {
		in.lines = append(in.lines, line{text: strings.Join(words, " "), d: PowerShell})
	} else if text, ok := fedText(seg); ok {
		in.lines = append(in.lines, line{text: text, d: PowerShell})
	}
	return in
}

// psSwitches are the PowerShell parameters that take no value, across the commands the guard reads.
var psSwitches = set("force", "recurse", "nonewline", "append", "noclobber", "passthru", "whatif", "confirm", "wait", "nonewwindow", "verbose",
	"debug", "container", "asbytestream", "raw", "loaduserprofile", "usenewenvironment", "notypeinformation", "useculture", "update", "asjob",
	"usebasicparsing", "resume", "skipcertificatecheck", "hidden", "directory", "file", "name", "listenabled", "allmatches", "quiet", "simplematch",
	"casesensitive", "fo", "r", "s", "fromsession")

// psParam returns the values of the parameters named (lower case, without the dash), written in full, shortened, or
// as "-Name:value"; a value of several words joined by commas is returned whole.
func psParam(args []string, names string) []string {
	var out []string
	for i, a := range args {
		if len(a) < 2 || a[0] != '-' {
			continue
		}
		key, val, has := strings.Cut(strings.ToLower(a[1:]), ":")
		for _, n := range strings.Fields(names) {
			if key == "" || !strings.HasPrefix(n, key) || len(key) < 2 && key != "f" && n != key {
				continue
			}
			if has && val != "" {
				out = append(out, a[2+len(key):])
			} else if i+1 < len(args) {
				out = append(out, psList(args[i+1:]))
			}
			break
		}
	}
	return out
}

// psList joins the words of a comma-separated list: 'a', 'b' is one value.
func psList(args []string) string {
	v := ""
	for i, a := range args {
		if i > 0 && !strings.HasSuffix(v, ",") && !strings.HasPrefix(a, ",") {
			break
		}
		v += a
	}
	return v
}

// psOperands returns the words that are neither parameters nor their values. A word with a blank in it was quoted, so it
// is a value even when it starts with a dash.
func psOperands(args []string) []string {
	var out []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if len(a) > 1 && a[0] == '-' && !isDigits(a[1:]) && !strings.ContainsAny(a, " \t\n") {
			key, _, has := strings.Cut(strings.ToLower(a[1:]), ":")
			if !has && !psSwitches[key] && i+1 < len(args) && (!strings.HasPrefix(args[i+1], "-") || strings.ContainsAny(args[i+1], " \t\n")) {
				i++
				for strings.HasSuffix(args[i], ",") && i+1 < len(args) {
					i++
				}
			}
			continue
		}
		out = append(out, a)
	}
	return out
}

func startProcessInner(_ *analysis, seg *Segment, args []string) inner {
	in := inner{}
	if seg.Dialect != PowerShell {
		return in
	}
	ops := psOperands(args)
	file := ""
	if v := psParam(args, "filepath path"); len(v) > 0 {
		file = v[0]
	} else if len(ops) > 0 {
		file, ops = ops[0], ops[1:]
	}
	if file == "" {
		return in
	}
	lists := psParam(args, "argumentlist args")
	if len(lists) == 0 && len(ops) > 0 {
		lists = []string{psList(ops)}
	}
	argv := []string{file}
	for _, l := range lists {
		argv = append(argv, windowsArgs(l)...)
	}
	in.argvs = append(in.argvs, argv)
	for _, a := range args {
		if len(a) > 4 && strings.HasPrefix("-usenewenvironment", strings.ToLower(a)) {
			seg.Env = append(seg.Env, agentMarkers...) // a new environment is one without the agent markers
		}
	}
	in.writes = psParam(args, "redirectstandardoutput redirectstandarderror")
	in.reads = psParam(args, "redirectstandardinput")
	return in
}

// forEachInner reads the method that "ForEach-Object <name> <arguments>" calls on every object: a file's own Delete,
// MoveTo, CopyTo or Replace.
func forEachInner(_ *analysis, _ *Segment, args []string) inner {
	in := inner{}
	ops := append(psParam(args, "membername"), psOperands(args)...)
	if len(ops) == 0 {
		return in
	}
	switch strings.ToLower(ops[0]) {
	case "delete":
		in.deletes = []string{computedText}
	case "moveto", "copyto", "replace":
		in.writes = append(ops[1:len(ops):len(ops)], psParam(args, "argumentlist")...)
	}
	return in
}

// itemsOf are the files a PowerShell command takes from the pipeline because it is given none itself, and whether it
// changes them.
func itemsOf(s Segment) (files []string, written bool) {
	if len(s.items) == 0 || s.Dialect != PowerShell || len(psParam(s.Args, "path literalpath filepath")) > 0 {
		return nil, false
	}
	switch s.Program {
	case "get-content", "import-csv", "import-clixml", "format-hex", "get-filehash":
		if len(psOperands(s.Args)) == 0 {
			return s.items, false
		}
	case "select-string", "copy-item":
		if len(psOperands(s.Args)) < 2 {
			return s.items, false
		}
	case "set-content", "add-content", "clear-content", "clear-item", "move-item", "rename-item", "set-itemproperty", "set-acl":
		if len(psOperands(s.Args)) < 2 {
			return s.items, true
		}
	}
	return nil, false
}

// windowsArgs splits an argument list ("-c \"ri x\"", "push,--force") at its blanks and commas outside double quotes.
func windowsArgs(s string) []string {
	var out []string
	var b strings.Builder
	quoted, has := false, false
	for _, r := range s + " " {
		switch {
		case r == '"':
			quoted, has = !quoted, true
		case !quoted && (r == ' ' || r == '\t' || r == ','):
			if has {
				out = append(out, b.String())
			}
			b.Reset()
			has = false
		default:
			b.WriteRune(r)
			has = true
		}
	}
	if has { // a quote that nothing closes
		out = append(out, strings.TrimSpace(b.String()))
	}
	return out
}

func forfilesInner(_ *analysis, _ *Segment, args []string) inner {
	in := inner{}
	for i, a := range args {
		if strings.EqualFold(a, "/c") && i+1 < len(args) {
			in.lines = append(in.lines, line{text: strings.Trim(args[i+1], `"`), d: Cmd})
		}
	}
	return in
}

func wmicInner(_ *analysis, _ *Segment, args []string) inner {
	in := inner{}
	for i, a := range args {
		if strings.EqualFold(a, "create") && i+1 < len(args) {
			in.lines = append(in.lines, line{text: strings.Trim(strings.Join(args[i+1:], " "), `"'`), d: Cmd})
			break
		}
	}
	return in
}

func schtasksInner(_ *analysis, _ *Segment, args []string) inner {
	in := inner{}
	for i, a := range args {
		if strings.EqualFold(strings.TrimLeft(a, "/"), "tr") && i+1 < len(args) {
			in.lines = append(in.lines, line{text: strings.Trim(args[i+1], `"'`), d: Cmd})
		}
	}
	return in
}

var psCommandLine = newPattern(`(?i)commandline\s*=\s*["']([^"']*)["']`)

// psCommandLineInner reads the command line Win32_Process.Create starts.
func psCommandLineInner(_ *analysis, seg *Segment, args []string) inner {
	in := inner{}
	for _, m := range psCommandLine.FindAllStringSubmatch(seg.Text+" "+strings.Join(seg.blocks, " "), -1) {
		in.lines = append(in.lines, line{text: m[1], d: Cmd})
	}
	for _, v := range psParam(args, "argumentlist arguments") {
		if strings.Contains(v, "$") {
			in.hidden = in.hidden || len(in.lines) == 0
			continue
		}
		in.lines = append(in.lines, line{text: v, d: Cmd})
	}
	if strings.Contains(strings.ToLower(seg.Text), "win32_process") && len(in.lines) == 0 {
		in.hidden = true
	}
	return in
}

func scheduledActionInner(_ *analysis, _ *Segment, args []string) inner {
	in := inner{}
	if v := psParam(args, "execute"); len(v) > 0 {
		argv := []string{v[0]}
		for _, x := range psParam(args, "argument") {
			argv = append(argv, windowsArgs(x)...)
		}
		in.argvs = append(in.argvs, argv)
	}
	return in
}

func scriptURLInner(_ *analysis, _ *Segment, args []string) inner {
	for _, a := range args {
		if l := strings.ToLower(a); strings.HasPrefix(l, "vbscript:") || strings.HasPrefix(l, "javascript:") {
			return inner{hidden: true}
		}
	}
	return inner{}
}

func certutilInner(_ *analysis, _ *Segment, args []string) inner {
	in := inner{}
	var ops []string
	verb := ""
	for _, a := range args {
		if strings.HasPrefix(a, "-") || strings.HasPrefix(a, "/") && len(a) > 2 {
			verb += strings.ToLower(a[1:]) + " "
			continue
		}
		ops = append(ops, a)
	}
	if strings.Contains(verb, "urlcache") {
		in.argvs = append(in.argvs, append([]string{"curl"}, ops[:min(1, len(ops))]...))
	}
	if len(ops) > 1 {
		in.reads, in.writes = ops[:1], ops[1:2]
	}
	return in
}

// psFileInner is a PowerShell command whose parameters name the files it writes and reads; the first word that is no
// parameter is the first of them.
func psFileInner(writes, reads string) func(*analysis, *Segment, []string) inner {
	return func(_ *analysis, seg *Segment, args []string) inner {
		if seg.Dialect != PowerShell {
			return inner{}
		}
		in := inner{writes: psParam(args, writes), reads: psParam(args, reads)}
		if ops := psOperands(args); len(ops) > 0 && writes != "outfile" {
			switch {
			case strings.HasPrefix(writes, "destination"):
				in.reads = append(in.reads, ops[0])
				in.writes = append(in.writes, ops[1:]...)
			case writes != "" && len(in.writes) == 0:
				in.writes = append(in.writes, ops[0])
			}
		}
		return in
	}
}

// psCalls are method calls that run or change something without a command: a script block made from text, a process
// started through .NET or COM, and a file object's own methods. The guard sees the call's arguments as "$()".
var psCalls = newPattern(`(?i)(\[(?:system\.management\.automation\.)?scriptblock\]::create|\.invokescript|\.addscript|\.addcommand|\.newscriptblock|` +
	`\[(?:system\.)?diagnostics\.process\]::start|\.shellexecute|\.exec|\.run|\[wmiclass\][^:]*::?create|\.create|\.delete|\.moveto|\.copyto)\$\(\)`)

// ioCall is a .NET call that reads or writes a file: "[IO.File]::WriteAllText(…)", "[IO.StreamReader]::new(…)".
var ioCall = newPattern(`(?i)(?:\[(?:system\.)?io\.(file|directory|streamreader|streamwriter|filestream|fileinfo)\]::(\w+)|^(?:system\.)?io\.(streamreader|streamwriter|filestream))\$\(\)`)

// webCall is a .NET call that reaches the network.
var webCall = newPattern(`(?i)\.((?:download|upload)(?:string|data|file|values)(?:async|taskasync)?|getstringasync|getasync|postasync|sendasync)\$\(\)`)

// ioInner judges the files of a .NET call by their paths, as those of Get-Content, Set-Content and Copy-Item.
func (a *analysis) ioInner(w tok, in *inner, depth int) {
	m := ioCall.FindStringSubmatchIndex(w.val)
	if m == nil {
		return
	}
	class, method, end := "", "new", m[7]
	if m[2] >= 0 {
		class, method, end = strings.ToLower(w.val[m[2]:m[3]]), strings.ToLower(w.val[m[4]:m[5]]), m[5]
	} else {
		class = strings.ToLower(w.val[m[6]:m[7]]) // New-Object IO.StreamWriter("x")
	}
	if files := a.callArgs(w, end, depth); len(files) > 0 {
		reads := strings.HasPrefix(method, "read") || strings.HasPrefix(method, "open") || method == "copy" || method == "move" || method == "new"
		if reads && class != "streamwriter" && files[0] != computedText {
			in.reads = append(in.reads, files[0])
		}
		switch {
		case method == "copy":
			in.writes = append(in.writes, files[1:min(2, len(files))]...)
		case method == "move" || method == "replace":
			in.writes = append(in.writes, files[:min(3, len(files))]...)
		case strings.HasPrefix(method, "write") || strings.HasPrefix(method, "append") || strings.HasPrefix(method, "create") ||
			strings.HasPrefix(method, "set") || method == "open" || method == "openwrite" ||
			method == "new" && (class == "streamwriter" || class == "filestream" && len(files) > 1 && !strings.EqualFold(files[1], "open")):
			in.writes = append(in.writes, files[0])
		}
	}
}

// callArgs returns the arguments of the call whose "(" stands at the given place of a word, each as text where the
// line shows it.
func (a *analysis) callArgs(w tok, at, depth int) []string {
	var out []string
	for _, r := range w.refs {
		if r.at != at || r.sub < 0 {
			continue
		}
		for _, x := range splitOutsideQuotes(w.subs[r.sub], ',') {
			x = strings.TrimSpace(x)
			v, ok := a.output(x, PowerShell, depth+1)
			if !ok {
				v, ok = a.output("echo "+x, PowerShell, depth+1)
			}
			if !ok {
				if toks, err := lex(x, PowerShell); err == nil && len(toks) == 1 && len(toks[0].subs) == 0 {
					v, ok = toks[0].val, true // "$HOME\x": a path the checks can read
				}
			}
			if !ok || v == "" {
				v = computedText
			}
			out = append(out, v)
		}
	}
	return out
}

func splitOutsideQuotes(s string, sep rune) []string {
	var out []string
	from, quote := 0, rune(0)
	for i, r := range s {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			}
		case r == '"' || r == '\'':
			quote = r
		case r == sep:
			out = append(out, s[from:i])
			from = i + 1
		}
	}
	return append(out, s[from:])
}

// newObjectInner reads the file that "New-Object IO.StreamWriter <file>" opens.
func newObjectInner(_ *analysis, _ *Segment, args []string) inner {
	in := inner{}
	ops := psOperands(args)
	if v := psParam(args, "typename"); len(v) > 0 {
		ops = append([]string{v[0]}, ops...)
	}
	ops = append(ops, psParam(args, "argumentlist")...)
	if len(ops) < 2 {
		return in
	}
	file := strings.Trim(ops[1], "()\"'")
	if f, _, ok := strings.Cut(file, ","); ok {
		file = strings.Trim(f, "\"' ")
	}
	switch class := strings.TrimPrefix(strings.ToLower(ops[0]), "system."); class {
	case "io.streamreader":
		in.reads = []string{file}
	case "io.streamwriter":
		in.writes = []string{file}
	case "io.filestream":
		in.reads, in.writes = []string{file}, []string{file}
	}
	return in
}

// methodInner judges the method calls in the words of a PowerShell statement.
func (a *analysis) methodInner(words []tok, depth int) (in inner, found bool) {
	for _, w := range words {
		if n := len(in.reads) + len(in.writes); true {
			a.ioInner(w, &in, depth)
			found = found || len(in.reads)+len(in.writes) > n
		}
		if m := webCall.FindStringSubmatchIndex(w.val); m != nil {
			args := a.callArgs(w, m[3], depth)
			in.argvs = append(in.argvs, append([]string{"invoke-webrequest"}, args[:min(1, len(args))]...))
			if strings.HasPrefix(strings.ToLower(w.val[m[2]:]), "downloadfile") && len(args) > 1 {
				in.writes = append(in.writes, args[1])
			}
			found = true
		}
		m := psCalls.FindStringSubmatchIndex(w.val)
		if m == nil {
			continue
		}
		method := strings.ToLower(w.val[m[2]:m[3]])
		text, known := "", false
		for _, r := range w.refs {
			if r.at == m[3] && r.sub >= 0 {
				if s := w.subs[r.sub]; strings.Contains(s, ",") {
					var parts []string
					ok := true
					for _, x := range strings.Split(s, ",") {
						v, isText := a.output(strings.TrimSpace(x), PowerShell, depth+1)
						ok = ok && isText
						parts = append(parts, v)
					}
					text, known = strings.Join(parts, " "), ok
				} else {
					text, known = a.output(s, PowerShell, depth+1)
				}
			}
		}
		found = true
		lower := strings.ToLower(w.val)
		switch method {
		case ".delete":
			in.deletes = append(in.deletes, computedText)
		case ".moveto", ".copyto":
			if known {
				in.writes = append(in.writes, text)
			} else {
				in.writes = append(in.writes, computedText)
			}
		case ".run", ".exec", ".create", ".addcommand":
			// Common names: only a process object's, a shell object's or a PowerShell object's.
			joined := lower
			for _, x := range words {
				joined += strings.ToLower(strings.Join(x.subs, " "))
			}
			if !strings.Contains(joined, "wscript") && !strings.Contains(joined, "win32_process") && !strings.Contains(joined, "powershell") {
				found = false
				continue
			}
			fallthrough
		default:
			if !known {
				in.hidden = true
				continue
			}
			d := PowerShell
			if strings.Contains(method, "start") || strings.Contains(method, "shellexecute") || method == ".run" || method == ".exec" || method == ".create" || strings.Contains(method, "wmiclass") {
				d = Cmd
			}
			in.lines = append(in.lines, line{text: text, d: d})
		}
	}
	return in, found
}
