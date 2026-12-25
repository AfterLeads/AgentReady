package guard

import "strings"

// feed is what a command reads from the pipeline in front of it.
type feed struct {
	progs []string // the programs whose output it is
	pipe  bool     // there is a pipeline, and not only a substitution among the words
	text  *string  // the output, when the guard can read it from the line
	items []string // the files the output names, for xargs and for a PowerShell command that takes them as its own
}

// maxFeed bounds the names all pipelines of a line pass on, so that a pipeline of thousands of programs stays cheap.
const maxFeed = 1 << 19

// group is a list of commands that a pipeline treats as one: "( … )", "{ …; }", a loop, an if or a case. Each of its
// commands can read what is piped into the group, and all of them write what the group passes on.
type group struct {
	paren   bool // opened by "(", not by a word
	at      int  // the token that opens it
	in      feed
	progs   []string
	seen    map[string]bool
	text    strings.Builder
	unknown bool // part of what it writes is not on the line
	items   []string
}

// add records what one more command of the group writes.
func (g *group) add(o *output) {
	if o == nil {
		return
	}
	for _, p := range o.progs {
		if !g.seen[p] {
			if g.seen == nil {
				g.seen = map[string]bool{}
			}
			g.seen[p] = true
			g.progs = append(g.progs, p)
		}
	}
	g.items = append(g.items, o.items...)
	switch {
	case o.text != nil:
		g.text.WriteString(*o.text)
		g.text.WriteByte('\n')
	case !o.silent:
		g.unknown = true
	}
}

func (g *group) output() *output {
	o := &output{progs: g.progs, items: g.items, silent: g.text.Len() == 0 && !g.unknown}
	if g.text.Len() > 0 && !g.unknown {
		t := g.text.String()
		o.text = &t
	}
	return o
}

// output is what a command or a group writes to the next stage of a pipeline.
type output struct {
	progs  []string
	text   *string
	items  []string
	silent bool // it writes nothing
}

// silentPrograms write nothing to a pipeline.
var silentPrograms = set("cd", "set", ":", "true", "false", "export", "unset", "sleep", "shopt", "local", "declare", "readonly", "trap", "mkdir",
	"touch", "test", "[", "[[", "pushd", "popd", "chmod", "umask", "alias")

// outputOf is what the segments of one command write.
func outputOf(segs []Segment) *output {
	o := &output{silent: true}
	for _, s := range segs {
		if s.Program != "" {
			o.progs = append(o.progs, s.Program)
		}
		o.progs = append(o.progs, s.FedBy...)
		o.silent = o.silent && (s.Program == "" || silentPrograms[s.Program])
	}
	if len(segs) > 0 {
		last := segs[len(segs)-1]
		o.text, o.items = pipeText(last), pipeItems(last)
	}
	return o
}

// unknownStage stands for the program of a pipeline stage that the guard could not tell apart.
const unknownStage = "(…)"

// piped is what the next stage reads.
func (o *output) piped(in feed) feed {
	next := feed{text: o.text, items: o.items, pipe: true}
	seen := map[string]bool{}
	for _, ps := range [][]string{in.progs, o.progs} {
		for _, p := range ps {
			if !seen[p] {
				seen[p] = true
				next.progs = append(next.progs, p)
			}
		}
	}
	if len(next.progs) == 0 {
		next.progs = []string{unknownStage}
	}
	return next
}

// openers and closers are the reserved words of a POSIX shell that start and end a group of commands; neutral words
// stand in front of a command or a group.
var (
	openers = set("{", "if", "while", "until", "for", "case", "select")
	closers = set("}", "fi", "done", "esac")
	neutral = set("!", "then", "do", "else", "elif", "time", "coproc", "-p")
)

// groups follows the groups of commands that are open.
type groups struct {
	open   []*group
	in     feed    // what the next command reads
	closed *output // what the group that just ended writes, until another command starts
	from   int     // the tokens of the group that just ended
	to     int
}

func (g *groups) top() *group { return g.open[len(g.open)-1] }

func (g *groups) push(paren bool, at int) {
	g.open = append(g.open, &group{paren: paren, at: at, in: g.in})
}

// pop ends the innermost group of the kind given, and those left open inside it.
func (g *groups) pop(paren bool, token int) {
	g.from, g.to = 0, 0
	at := len(g.open) - 1
	for paren && at > 0 && !g.open[at].paren {
		at--
	}
	if at == 0 || g.open[at].paren != paren {
		g.closed = &output{} // nothing the guard knows of ended here
		return
	}
	for i := len(g.open) - 1; i > at; i-- {
		g.open[i-1].add(g.open[i].output())
	}
	g.closed, g.in = g.open[at].output(), g.open[at].in
	g.from, g.to = g.open[at].at, token+1
	g.open = g.open[:at]
}

// start follows the reserved words in front of a command, whose words stand at the places given, and reports whether
// anything else is left of it.
func (g *groups) start(words []tok, places []int) (more bool) {
	for i, w := range words {
		switch {
		case w.lit || len(w.refs) > 0:
			g.closed = nil
			return true
		case w.val == "function" && i+2 < len(words) && words[i+2].val == "{":
			g.push(false, places[i]) // function f { …
			g.closed = nil
			return true
		case openers[w.val]:
			g.push(false, places[i])
			g.closed = nil
			if compound[w.val] || w.val == "select" {
				return true
			}
		case closers[w.val]:
			g.pop(false, places[i])
		case !neutral[w.val]:
			g.closed = nil
			return true
		}
	}
	return false
}

// end passes on what a command wrote: to the next stage of a pipeline, or to the group it stands in.
func (g *groups) end(o *output, pipe bool) {
	if g.closed != nil {
		o, g.closed = g.closed, nil
	}
	if pipe {
		g.in = o.piped(g.in)
		return
	}
	g.top().add(o)
	g.in = g.top().in
}

// pipeText is the text a command writes to the next stage of a pipeline when the guard can read it from the command
// itself: the words of echo or printf, the here-document cat prints, or a PowerShell string.
func pipeText(s Segment) *string {
	if len(s.Writes) > 0 {
		return nil
	}
	if s.prints != nil {
		return s.prints
	}
	text := func(t string) *string { return &t }
	switch s.Program {
	case "echo", "printf", "write-output":
		if s.Dialect == POSIX {
			return text(printed(s.Program, s.Args))
		}
		return text(strings.Trim(strings.Join(s.Args, " "), `"`))
	case "cat", "tee":
		if t, ok := fedText(&s); ok && len(s.Positional()) == 0 {
			return text(t)
		}
	}
	return nil
}

// listSensitive is findSensitive for a program that lists the files it finds: "grep -rl x .agentready", "ls -d .ssh/*",
// "grep -rl --include=config.yaml x .".
func listSensitive(s Segment) []string {
	files := readsOf(s)
	if s.Program == "ls" {
		files = operands(s.Args, "ITw")
	} else if len(optValues(s.argv, "efmABCdDgtTjrMGp", "", "--files-with-matches", "--files-without-match")) == 0 && !hasLetter(s.argv, "lL", "efmABCdDgtTjMGp") {
		return nil
	}
	var out, names []string
	if strings.HasSuffix(s.Program, "grep") { // the names that a recursive search is limited to, as with find -name
		names = optValues(s.argv, "efmABCdD", "", "--include")
		roots := searchedFiles(s)
		if len(roots) == 0 {
			roots = []string{"."}
		}
		for _, name := range names {
			for _, r := range roots {
				out = append(out, strings.TrimSuffix(r, "/")+"/"+anyDepth+"/"+name)
			}
		}
	}
	for _, f := range files {
		if !hiddenFolder(f) || contains(names, f) {
			continue
		}
		f = strings.TrimSuffix(f, "/")
		if strings.ContainsAny(f, "*?[") {
			out = append(out, f)
		} else {
			out = append(out, f+"/"+anyDepth)
		}
	}
	return out
}

// hiddenOnly keeps the files in hidden folders: a filter between a search and xargs can take the others out.
func hiddenOnly(files []string) []string {
	var out []string
	for _, f := range files {
		if hiddenFolder(f) {
			out = append(out, f)
		}
	}
	return out
}

// hiddenFolder reports whether a path goes through a folder whose name starts with a dot.
func hiddenFolder(p string) bool {
	for _, e := range strings.Split(strings.ReplaceAll(p, `\`, "/"), "/") {
		if len(e) > 1 && e[0] == '.' && e != ".." {
			return true
		}
	}
	return false
}

// hasLetter reports whether a cluster of short options holds one of the letters; valued are the options whose value
// ends a cluster.
func hasLetter(args []string, letters, valued string) bool {
	for _, a := range args {
		if a == "--" {
			break
		}
		if len(a) < 2 || a[0] != '-' || a[1] == '-' {
			continue
		}
		for k := 1; k < len(a); k++ {
			if strings.IndexByte(letters, a[k]) >= 0 {
				return true
			}
			if strings.IndexByte(valued, a[k]) >= 0 {
				break
			}
		}
	}
	return false
}

// pipeItems are the files a command names for the next one: the paths find and "grep -l" print, for xargs, and the
// objects a PowerShell command passes on.
func pipeItems(s Segment) []string {
	if s.Dialect != PowerShell {
		switch s.Program {
		case "find":
			files, _ := findFiles(s.argv)
			return files
		case "fd", "fdfind":
			if f, ok := findSensitive(s.argv); ok {
				return []string{f}
			}
		case "grep", "egrep", "fgrep", "rg", "ag", "ls":
			if len(s.items) == 0 {
				return listSensitive(s)
			}
			return hiddenOnly(s.items)
		case "sed", "awk", "gawk", "perl":
			return hiddenOnly(s.items)
		case "cat", "head", "tail", "sort", "uniq", "tr", "tee", "shuf":
			return s.items
		}
		return nil
	}
	switch s.Program {
	case "get-childitem", "get-item", "resolve-path", "convert-path":
		var out []string
		for _, v := range append(psParam(s.Args, "path literalpath"), psOperands(s.Args)...) {
			out = append(out, strings.Split(v, ",")...)
		}
		return out
	case "where-object", "sort-object", "select-object", "foreach-object", "tee-object":
		return s.items
	}
	if s.prints != nil {
		return []string{*s.prints}
	}
	return nil
}
