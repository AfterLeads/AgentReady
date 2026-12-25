package guard

import (
	"path"
	"sort"
	"strconv"
	"strings"
)

// What inline code calls its modules, variables and arguments: the names are written out before the code is judged, so
// that "from os import remove as r; r('x')" reads as "os.remove('x')".

// codeModules are the modules whose functions run programs or change files, by the name the rules know.
var codeModules = map[string]string{"os": "os", "posix": "os", "nt": "os", "os.path": "os.path", "shutil": "shutil", "subprocess": "subprocess", "pathlib": "pathlib",
	"pty": "pty", "commands": "commands", "sys": "sys", "fileinput": "fileinput", "asyncio": "asyncio", "send2trash": "send2trash",
	"child_process": "child_process", "fs": "fs", "fs/promises": "fs", "fs-extra": "fs", "graceful-fs": "fs", "process": "process", "path": "path"}

// starNames are the functions that "from <module> import *" brings in.
var starNames = map[string]string{
	"os":         "remove unlink rmdir removedirs system popen rename renames replace chmod link symlink truncate execv execve execvp execl execlp spawnl spawnv spawnlp spawnvp startfile",
	"shutil":     "rmtree move copy copy2 copyfile copytree",
	"subprocess": "run call Popen check_output check_call getoutput getstatusoutput",
	"sys":        "argv",
}

var (
	pyImport  = newPattern(`\bimport\s+([\w.]+(?:\s+as\s+\w+)?(?:\s*,\s*[\w.]+(?:\s+as\s+\w+)?)*)`)
	pyFrom    = newPattern(`\bfrom\s+([\w.]+)\s+import\s+(\([^)]*\)|[^;\n]*)`)
	pyInline  = newPattern(`(?:__import__|\bimport_module|\bimportlib\.import_module)\s*\(\s*['"]([\w.]+)['"]\s*\)`)
	pyGetattr = newPattern(`\bgetattr\s*\(\s*([\w.]+)\s*,\s*['"](\w+)['"]\s*\)`)
	jsImport  = newPattern(`(?:\b(?:const|let|var)\s+)?(?:([\w$]+)|\{([^{}]*)\})\s*=\s*(?:await\s+)?(?:require|import)\s*\(\s*['"](?:node:)?([\w/-]+)['"]\s*\)(?:\.promises\b)?|` +
		`\bimport\s+(?:([\w$]+)\s*,?\s*)?(?:\*\s+as\s+([\w$]+)|\{([^{}]*)\})?\s*from\s*['"](?:node:)?([\w/-]+)['"]`)
	jsInline = newPattern(`\b(?:require|import)\s*\(\s*['"](?:node:)?(fs|path|child_process)(?:/promises)?['"]\s*\)`)
	rebound  = newPattern(`(?m)(?:^|[;\s])(?:const |let |var )?([A-Za-z_]\w*)\s*=\s*((?:os|shutil|subprocess|fs|child_process)\.\w+)\s*(?:$|[;\n])`)
)

// inPython and inNode tell the two families of names apart.
func inPython(prog string) bool {
	return prog == "python" || prog == "python3" || prog == "py" || prog == "pypy3" || prog == "ipython"
}

func inNode(prog string) bool {
	return prog == "node" || prog == "bun" || prog == "deno" || prog == "tsx" || prog == "ts-node"
}

// expandImports writes the module in front of every name that the code imported from it or gave it.
func expandImports(prog, code string) string {
	names := map[string]string{}
	var skip [][2]int // the import statements stay as they are
	add := func(name, full string) {
		if name != "" && name != full {
			names[name] = full
		}
	}
	list := func(module, items, as string) {
		for _, it := range strings.Split(strings.Trim(items, "() \t\n"), ",") {
			from, to, renamed := strings.Cut(it, as)
			from, to = strings.TrimSpace(from), strings.TrimSpace(to)
			if !isName(from) {
				continue
			}
			if !renamed || !isName(to) {
				to = from
			}
			if module == "pathlib" {
				add(to, from)
			} else {
				add(to, module+"."+from)
			}
		}
	}
	switch {
	case inPython(prog):
		code = pyInline.ReplaceAllString(code, "$1")
		code = pyGetattr.ReplaceAllString(code, "$1.$2")
		for _, m := range pyFrom.FindAllStringSubmatchIndex(code, -1) {
			skip = append(skip, [2]int{m[0], m[1]})
			module := codeModules[code[m[2]:m[3]]]
			if module == "" {
				continue
			}
			if items := strings.TrimSpace(code[m[4]:m[5]]); items == "*" {
				list(module, strings.ReplaceAll(starNames[module], " ", ","), " as ")
			} else {
				list(module, items, " as ")
			}
		}
		for _, m := range pyImport.FindAllStringSubmatchIndex(code, -1) {
			skip = append(skip, [2]int{m[0], m[1]})
			for _, it := range strings.Split(code[m[2]:m[3]], ",") {
				if from, to, ok := strings.Cut(it, " as "); ok {
					if module := codeModules[strings.TrimSpace(from)]; module != "" {
						add(strings.TrimSpace(to), module)
					}
				}
			}
		}
	case inNode(prog):
		if !strings.Contains(code, "require") && !strings.Contains(code, "import") {
			return code
		}
		group := func(m []int, i int) string {
			if m[2*i] < 0 {
				return ""
			}
			return code[m[2*i]:m[2*i+1]]
		}
		for _, m := range jsImport.FindAllStringSubmatchIndex(code, -1) {
			module := codeModules[group(m, 3)+group(m, 7)]
			if module == "" {
				continue
			}
			skip = append(skip, [2]int{m[0], m[1]})
			for _, i := range []int{1, 4, 5} {
				add(group(m, i), module)
			}
			list(module, group(m, 2), ":")
			list(module, group(m, 6), " as ")
		}
	default:
		return code
	}
	if len(names) > 0 {
		code = renameIn(code, names, skip)
	}
	if inNode(prog) {
		code = jsInline.ReplaceAllString(code, "$1") // require('fs').rmSync(…)
	}
	if !strings.Contains(code, "=") {
		return code
	}
	again := map[string]string{}
	for _, m := range rebound.FindAllStringSubmatch(code, -1) {
		again[m[1]] = m[2] // r = os.remove
	}
	if len(again) > 0 {
		code = renameIn(code, again, nil)
	}
	return code
}

// renameIn replaces names in code, but for those in strings, comments, after a dot, in front of a "=" and in the
// places to skip.
func renameIn(code string, names map[string]string, skip [][2]int) string {
	var b strings.Builder
	b.Grow(len(code) + 64)
	at := func(i int) bool {
		for len(skip) > 0 && skip[0][1] <= i {
			skip = skip[1:]
		}
		return len(skip) > 0 && skip[0][0] <= i
	}
	sort.Slice(skip, func(i, j int) bool { return skip[i][0] < skip[j][0] })
	for i := 0; i < len(code); {
		c := code[i]
		switch {
		case c == '\'' || c == '"' || c == '`':
			j := endOfString(code, i)
			b.WriteString(code[i:j])
			i = j
		case c == '#' || c == '/' && i+1 < len(code) && code[i+1] == '/':
			j := i
			for j < len(code) && code[j] != '\n' {
				j++
			}
			b.WriteString(code[i:j])
			i = j
		case nameRune(rune(c), false) || c == '$':
			j := i + 1
			for j < len(code) && (nameRune(rune(code[j]), true) || code[j] == '$') {
				j++
			}
			word := code[i:j]
			k := j
			for k < len(code) && code[k] == ' ' {
				k++
			}
			assigned := k < len(code) && code[k] == '=' && (k+1 >= len(code) || code[k+1] != '=')
			if full := names[word]; full != "" && !assigned && (i == 0 || code[i-1] != '.' && !nameRune(rune(code[i-1]), true)) && !at(i) {
				word = full
			}
			b.WriteString(word)
			i = j
		default:
			b.WriteByte(c)
			i++
		}
	}
	return b.String()
}

// endOfString returns the place after the string literal at i; one that does not end stops at the end of its line.
func endOfString(code string, i int) int {
	quote := code[i : i+1]
	if triple := strings.Repeat(quote, 3); quote != "`" && strings.HasPrefix(code[i:], triple) {
		if end := strings.Index(code[i+3:], triple); end >= 0 {
			return i + 3 + end + 3
		}
		return len(code)
	}
	for j := i + 1; j < len(code); j++ {
		switch {
		case code[j] == '\\':
			j++
		case code[j] == quote[0]:
			return j + 1
		case code[j] == '\n' && quote != "`":
			return j
		}
	}
	return len(code)
}

// scriptArguments are the words behind the code or the "-" of an interpreter's command line, which the code sees as its
// arguments.
func scriptArguments(prog string, spec codeSpec, args []string) []string {
	longs := strings.Fields(spec.longs)
	code := false
	for i := 0; i < len(args); i++ {
		w := args[i]
		switch {
		case w == "--", w == "-", stdinFile(w), w == computedText && !code:
			return args[i+1:]
		case len(w) < 2 || w[0] != '-':
			if code {
				return args[i:]
			}
			return nil
		case strings.HasPrefix(w, "--"):
			if name, _, has := strings.Cut(w, "="); contains(longs, name) {
				code = true
				if !has {
					i++
				}
			}
			continue
		}
		for k := 1; k < len(w); k++ {
			c := w[k]
			if strings.IndexByte(spec.attached, c) >= 0 && c != 'l' && c != '0' {
				break
			}
			named := strings.IndexByte(spec.letters, c) >= 0
			if !named && strings.IndexByte(spec.valued, c) < 0 {
				continue
			}
			if k == len(w)-1 {
				i++
			}
			if code = code || named; named && inPython(prog) {
				return args[min(i+1, len(args)):]
			}
			break
		}
	}
	return nil
}

// codeQuote writes a text as a string literal.
func codeQuote(s string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(s) + "'"
}

var argumentRef = newPattern(`\b(?:sys|process)\.argv\s*\[\s*(-?\d+)\s*(:?)\s*\]|\bprocess\.argv\.slice\(\s*(\d+)\s*\)|\$ARGV\s*\[\s*(\d+)\s*\]|\bARGV\s*\[\s*(\d+)\s*\]|\$argv\s*\[\s*(\d+)\s*\]|@ARGV\b|\bARGV\b`)

// expandArguments writes the arguments on the command line into the code that uses them: sys.argv[1] with ".env" behind
// the code reads as ".env".
func expandArguments(prog, code string, args []string) string {
	if len(args) == 0 || !strings.Contains(strings.ToLower(code), "argv") {
		return code
	}
	list := func(from int) string {
		out := make([]string, 0, len(args))
		for _, a := range args[min(max(from, 0), len(args)):] {
			out = append(out, codeQuote(a))
		}
		if prog == "perl" {
			return "(" + strings.Join(out, ", ") + ")"
		}
		return "[" + strings.Join(out, ", ") + "]"
	}
	budget := 1 << 15 // what the code may grow by
	return argumentRef.ReplaceAllStringFunc(code, func(m string) (with string) {
		if budget < 0 {
			return m
		}
		defer func() { budget -= len(with) }()
		g := argumentRef.FindStringSubmatch(m)
		number := func(s string) int { n, _ := strconv.Atoi(s); return n }
		one := func(i int) string {
			if i < 0 || i >= len(args) {
				return m
			}
			return codeQuote(args[i])
		}
		switch {
		case g[1] != "" && g[2] != "":
			return list(number(g[1]) - 1)
		case strings.HasPrefix(g[1], "-"):
			return one(len(args) + number(g[1]))
		case g[1] != "":
			return one(number(g[1]) - 1)
		case g[3] != "":
			return list(number(g[3]) - 1)
		case g[4] != "" || g[5] != "":
			return one(number(g[4] + g[5]))
		case g[6] != "":
			return one(number(g[6]) - 1)
		}
		return list(0)
	})
}

var usesArguments = newPattern(`(?i)\bargv\b|\bfileinput\b|<>|<ARGV>|\bshift\b|\bARGF\b|\bgets\b|\$<`)

// argumentFiles takes the arguments of code that reads its files by itself ("perl -ne print x", fileinput) for files it
// reads, and asks when it can change them.
func (in *inner) argumentFiles(prog string, spec codeSpec, code string, args []string) {
	files := scriptArguments(prog, spec, args)
	if len(files) == 0 {
		return
	}
	for _, f := range files {
		if !strings.Contains(f, "$") {
			continue
		}
		// A computed name that the code writes to: the guard cannot tell which file it is.
		if i := strings.Index(code, codeQuote(f)); i >= 0 {
			after := code[i+len(codeQuote(f))-1:]
			if writeAfter.MatchString(after[:min(60, len(after))]) || writeBefore.MatchString(code[max(0, i-120):i+1]) {
				in.writes = append(in.writes, f)
			}
		}
	}
	loops := (prog == "perl" || prog == "ruby") && hasLetter(args[:len(args)-len(files)], "np", "eEMmICr")
	if !loops && !usesArguments.MatchString(code) {
		return
	}
	writes := anyWrite.MatchString(code)
	for _, f := range files {
		if strings.HasPrefix(f, "-") || strings.ContainsAny(f, "*?[") && path.Ext(f) == ".json" {
			continue
		}
		in.reads = append(in.reads, f)
		if writes {
			in.touched = append(in.touched, f)
		}
	}
}

// codeIndex is what one pass over inline code finds out about its variables.
type codeIndex struct {
	values map[string][]int // where the values given to a name start
	open   map[string]bool  // names that can hold something else too: parameters, a loop's elements, values put together
}

var (
	paramLists = newPattern(`(?:\bdef\s+\w+|\bfunction\b[^(]*|\bsub\b[^(]*)\(([^)]*)|\blambda\b([^:]*)|\bfor\b([^:;)]*)`)
	grownNames = newPattern(`([A-Za-z_]\w*)\s*(?:\+|\.\.?)=|([A-Za-z_]\w*)\.(?:append|extend|insert|push|concat|unshift)\b`)
	codeName   = newPattern(`[A-Za-z_]\w*`)
)

// maxAssigned bounds the values followed for one name.
const maxAssigned = 8

func newCodeIndex(code string) *codeIndex {
	x := &codeIndex{values: map[string][]int{}, open: map[string]bool{}}
	names := func(s string) {
		for _, m := range codeName.FindAllStringSubmatch(s, -1) {
			x.open[m[0]] = true
		}
	}
	for _, m := range paramLists.FindAllStringSubmatch(code, -1) {
		names(m[1])
		names(m[2])
		names(m[3])
	}
	for _, m := range grownNames.FindAllStringSubmatch(code, -1) {
		x.open[m[1]+m[2]] = true
	}
	for i := 1; i < len(code); i++ {
		if code[i] != '=' {
			continue
		}
		next := byte(0)
		if i+1 < len(code) {
			next = code[i+1]
		}
		end := i
		for end > 0 && (code[end-1] == ' ' || code[end-1] == '\t') {
			end--
		}
		if next == '>' { // "(a, b) =>": the parameters of a function
			from := end
			if from > 0 && code[from-1] == ')' {
				from--
			}
			start := from
			for start > 0 && strings.IndexByte("()=;\n", code[start-1]) < 0 {
				start--
			}
			names(code[start:from])
			i++
			continue
		}
		if next == '=' || next == '~' {
			i++
			continue
		}
		start := end
		for start > 0 && nameRune(rune(code[start-1]), true) {
			start--
		}
		name := code[start:end]
		if !isName(name) || len(x.values[name]) >= maxAssigned {
			continue
		}
		if start > 0 && (code[start-1] == '$' || code[start-1] == '@') {
			start--
		}
		if start > 0 && strings.IndexByte("; \t\r\n(", code[start-1]) < 0 {
			continue
		}
		at := i + 1
		for at < len(code) && isSpace(rune(code[at])) || at < len(code) && code[at] == '\n' {
			at++
		}
		x.values[name] = append(x.values[name], at)
	}
	return x
}

// assigned returns a call's arguments once for each value the code gives the variable that stands first in them, or as
// they are when it gives none. all is false when the variable can also hold something else.
func (x *codeIndex) assigned(code, join string, args []codeValue) (values [][]codeValue, all bool) {
	if len(args) == 0 || args[0].ident == "" {
		return [][]codeValue{args}, true
	}
	name := strings.TrimLeft(args[0].ident, "$@")
	var out [][]codeValue
	for _, at := range x.values[name] {
		p := codeReader{s: code, i: at, join: join}
		v := p.expr()
		v.name = args[0].name
		out = append(out, append([]codeValue{v}, args[1:]...))
	}
	if len(out) == 0 {
		return [][]codeValue{args}, true
	}
	return out, !x.open[name]
}

// pathCalls are the calls that only build a path from the text in them.
const pathCalls = `(?:(?:pathlib\.)?(?:Pure|Posix|Windows)?Path|(?:os\.)?path\.(?:join|resolve|abspath|normalize|realpath|expanduser)|File\.join|Pathname\.new|str|String)`

var (
	pathCall = newPattern(pathCalls + `\(\s*(['"` + "`" + `])$`)
	// pathVar is what stands in front of a path given to a variable, "p = Path(" or "for p in [", with its name.
	pathVar = newPattern(`([A-Za-z_]\w*)\s*(?::\s*\w+\s*)?(?:=|\bin\b)\s*(?:` + pathCalls + `\(\s*)*[\[(]?(?:['"][^'"]*['"]\s*,\s*)*['"` + "`" + `]$`)
	// Where code changes the file a variable names: a method of a path, open(p, "w"), or a function that takes it.
	changedVar = newPattern(`([A-Za-z_]\w*)\s*\.\s*(?:write_text|write_bytes|unlink|touch|rename|chmod|symlink_to|hardlink_to|rmdir)\s*\(|` +
		`([A-Za-z_]\w*)\s*\.\s*open\(\s*(?:mode\s*=\s*)?['"](?:[wax]|r\+|rb\+)|` +
		`\bopen(?:Sync)?\(\s*([A-Za-z_]\w*)\s*,\s*(?:mode\s*=\s*)?['"](?:[wax]|r\+|rb\+)|` +
		`\b(?:writeFile\w*|appendFile\w*|createWriteStream|outputFile\w*|truncate\w*|file_put_contents|File\.write|IO\.write|binwrite|chmod\w*|os\.(?:rename|replace))\s*\(\s*\$?([A-Za-z_]\w*)\s*[,)]|` +
		`\b(?:copy\w*|move|rename\w*|os\.replace|symlink\w*|link\w*)\s*\([^()\n;]*,\s*\$?([A-Za-z_]\w*)\s*[,)]`)
)

// changedVars are the variables that name a file the code changes.
func changedVars(code string) map[string]bool {
	out := map[string]bool{}
	for _, m := range changedVar.FindAllStringSubmatch(code, -1) {
		for _, n := range m[1:] {
			if n != "" {
				out[n] = true
			}
		}
	}
	return out
}
