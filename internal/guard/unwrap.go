package guard

import (
	"path"
	"strings"
)

// prefixTool is a program that runs the command written after its own options, as "nice -n 5 make" runs make.
type prefixTool struct {
	sub    string // the word that must come first ("run", "exec|x"); "": none
	value  string // options that take the next word as their value
	joined string // short options whose value, if any, is attached to them: they end a cluster
	writes string // options that name a file the program writes
	dir    string // options that name the folder the command runs in
	skip   int    // words between the options and the command: a duration, a processor mask, a folder
	keep   bool   // the program is judged beside the command it runs (a package manager's "run")
}

var prefixTools = map[string]prefixTool{
	"nohup": {}, "builtin": {}, "chronic": {}, "unbuffer": {}, "setsid": {}, "eatmydata": {}, "catchsegv": {}, "shx": {},
	"noglob": {}, "nocorrect": {}, "linux32": {}, "linux64": {}, "winpty": {}, "valgrind": {}, "firejail": {}, "cross-env": {}, "systemd-inhibit": {value: "--what --who --why --mode"},
	"exec":       {value: "-a"},
	"command":    {},
	"nice":       {value: "-n --adjustment"},
	"ionice":     {value: "-c -n -p -P -u --class --classdata --pid --pgid --uid"},
	"stdbuf":     {value: "-i -o -e --input --output --error"},
	"caffeinate": {value: "-t -w"},
	"timeout":    {value: "-s --signal -k --kill-after", skip: 1},
	"gtimeout":   {value: "-s --signal -k --kill-after", skip: 1},
	"time":       {value: "-f --format -o --output", writes: "-o --output"},
	"gtime":      {value: "-f --format -o --output", writes: "-o --output"},
	"taskset":    {skip: 1},
	"chrt":       {value: "-T -P -D --sched-runtime --sched-period --sched-deadline", skip: 1},
	"cpulimit":   {value: "-l -p -e -c --limit --pid --exe --cpu"},
	"numactl":    {value: "-i -N -C -m -p --interleave --cpunodebind --physcpubind --membind --preferred"},
	"prlimit":    {value: "-p --pid -o --output"},
	"strace":     {value: "-e -o -p -s -u -E -a -P -I -b -S -O -X -U --trace --output --attach --string-limit --user", writes: "-o --output"},
	"ltrace":     {value: "-e -o -p -s -u -a -l -x -n -F -A -D", writes: "-o --output"},
	"perf":       {sub: "stat|record|trace|mem|c2c|kvm", value: "-e -o -F -p -C -r -c -t -u -G --event --output", writes: "-o --output"},
	"rr":         {sub: "record"},
	"fakeroot":   {value: "-l -s -i -b --lib --faked --fd-base"},
	"unshare":    {value: "-S -G -R -w --setuid --setgid --root --wd", dir: "-w --wd"},
	"nsenter":    {value: "-t -S -G --target --setuid --setgid", joined: "muinpCUTrw"},
	"chroot":     {skip: 1},
	"gosu":       {skip: 1},
	"su-exec":    {skip: 1},
	"setpriv": {value: "--reuid --regid --groups --securebits --pdeathsig --inh-caps --ambient-caps --bounding-set " +
		"--selinux-label --apparmor-profile"},
	"direnv": {sub: "exec", skip: 1},
	"asdf":   {sub: "exec"}, "rbenv": {sub: "exec"}, "pyenv": {sub: "exec"}, "nodenv": {sub: "exec"},
	"goenv": {sub: "exec"}, "jenv": {sub: "exec"}, "lerna": {sub: "exec", value: "--scope --ignore --concurrency"},
	"poetry": {sub: "run", value: "-C --directory -P --project", dir: "-C --directory", keep: true}, "pipenv": {sub: "run", keep: true},
	"pdm": {sub: "run", value: "-p --project", keep: true}, "rye": {sub: "run", keep: true},
	"hatch": {sub: "run", value: "-e --env", keep: true}, "devbox": {sub: "run", value: "-c --config", keep: true},
	"bundle": {sub: "exec", keep: true}, "dotenvx": {sub: "run", value: "-f --env-file"},
	"uv": {sub: "run", keep: true, dir: "--directory", value: "--with --with-requirements --with-editable --python -p --env-file --project " +
		"--directory --extra --group --no-group --only-group --package --index-url --index --default-index"},
	"uvx":              {value: "--from --with --with-requirements --python -p --index-url --index --env-file"},
	"pipx":             {sub: "run", value: "--spec --python --pip-args --index-url", keep: true},
	"conda":            {sub: "run", value: "-n --name -p --prefix --cwd", dir: "--cwd", keep: true},
	"mamba":            {sub: "run", value: "-n --name -p --prefix --cwd", dir: "--cwd", keep: true},
	"micromamba":       {sub: "run", value: "-n --name -p --prefix --cwd", dir: "--cwd", keep: true},
	"ssh-agent":        {value: "-a -t -P -E"},
	"dbus-run-session": {value: "--config-file --dbus-daemon"},
	"xvfb-run": {value: "-n -s -w -e -f -p --server-num --server-args --wait --error-file --auth-file --xauth-protocol",
		writes: "-e -f --error-file --auth-file"},
	"dtach":     {value: "-n -c -A -N -e -r"},
	"abduco":    {value: "-n -c -A -e"},
	"dumb-init": {value: "-r --rewrite"},
	"tini":      {value: "-p -e"},
	"entr":      {},
	"runuser":   {value: "-u --user -g --group -G --supp-group -s --shell -w -c --command"},
	"systemd-run": {keep: true, dir: "--working-directory", value: "-p -u -M -H -E --unit --property --description --slice --setenv --working-directory --uid " +
		"--gid --nice --service-type --machine --host --on-active --on-boot --on-startup --on-unit-active " +
		"--on-unit-inactive --on-calendar --timer-property --path-property --socket-property"},
}

// looseTools run a command too, but where it starts depends on options the guard does not know one by one: every word
// that could start it is judged as if it did.
var looseTools = set("bwrap", "proot", "env-cmd", "dotenv", "dotenv-cli", "faketime", "setarch", "mise", "doppler", "op", "infisical",
	"chamber", "aws-vault", "teller", "sops", "xterm", "konsole", "alacritty", "urxvt", "gnome-terminal", "kitty", "foot", "tilix",
	"wezterm", "terminator", "mintty", "xfce4-terminal", "wt", "ghostty", "zellij", "systemd-nspawn", "ld.so", "retry", "nix", "nix-shell",
	"guix", "start-stop-daemon", "daemonize", "ts-node-dev", "tsnd", "capsh", "pm2", "forever", "supervise", "chpst", "softlimit",
	"corepack", "proxychains", "proxychains4", "torsocks", "torify", "trickle")

// rest returns where the command a prefix tool runs starts in its arguments; ok is false when it runs none.
func (t prefixTool) rest(args []string) (n int, ok bool) {
	value := set(strings.Fields(t.value)...)
	n = skipCluster(args, value, t.joined)
	if t.sub != "" {
		if n >= len(args) || !contains(strings.Split(t.sub, "|"), args[n]) {
			return 0, false
		}
		n++
		n += skipCluster(args[n:], value, t.joined)
	}
	n = min(n+t.skip, len(args))
	if t.skip > 0 && n < len(args) && args[n] == "--" {
		n++
	}
	return n, true
}

// given returns the values of the named options among the prefix tool's own.
func (t prefixTool) given(args []string, names string) []string {
	letters, valued := "", ""
	var longs []string
	for _, o := range strings.Fields(names) {
		if len(o) == 2 {
			letters += o[1:]
		} else {
			longs = append(longs, o)
		}
	}
	for _, o := range strings.Fields(t.value) {
		if len(o) == 2 && !strings.Contains(letters, o[1:]) {
			valued += o[1:]
		}
	}
	return optValues(args, valued+t.joined, letters, longs...)
}

// inner is what a program's arguments tell it to run, write, read and delete.
type inner struct {
	lines   []line     // command lines it hands to a shell
	argvs   [][]string // commands given as words
	trials  [][]string // words that may be a command
	boxed   [][]string // commands run in a container (the segment's box)
	writes  []string
	reads   []string
	deletes []string
	touched []string // files named beside a call that may change them
	hidden  bool     // it runs something the guard cannot read
	only    bool     // the program does nothing beside: only what it runs is judged
	deep    []deepRead
	same    bool   // what it runs changes the shell that runs it, as eval does
	apart   bool   // what it runs does not read the program's standard input
	dir     string // the folder it runs the commands in; "": its own
	by      string // the language whose code starts the commands, with an input the guard may not see
}

type line struct {
	text string
	d    Dialect
	in   *feed // what is piped into it, when it is not the program's own input
}

func (in *inner) sh(text string) {
	if strings.TrimSpace(text) != "" {
		in.lines = append(in.lines, line{text: text, d: POSIX})
	}
}

// computedText stands for a part of a command that is put together when it runs.
const computedText = "$()"

// partly adds a command line that is not wholly readable: what is readable is judged, and the rest is asked about.
func (in *inner) partly(text string, whole bool) {
	in.hidden = in.hidden || !whole
	if strings.TrimSpace(strings.ReplaceAll(text, computedText, "")) != "" {
		in.sh(text)
	}
}

// run judges what a program's arguments tell it to run.
func (a *analysis) run(seg *Segment, in inner, depth int) ([]Segment, error) {
	var out []Segment
	add := func(segs []Segment, err error, wrapper bool) error {
		for i := range segs {
			segs[i].Wrapper = segs[i].Wrapper || wrapper
		}
		out = append(out, segs...)
		return err
	}
	fed := seg.feed()
	if in.apart {
		fed.text = nil
	}
	if in.by != "" {
		fed = feed{progs: append(fed.progs[:len(fed.progs):len(fed.progs)], in.by), pipe: true}
	}
	defer a.within(seg, in.same)()
	for _, l := range in.lines {
		input := fed
		if l.in != nil {
			input = *l.in
		}
		segs, err := a.analyze(l.text, l.d, input, depth+1)
		if err != nil && strings.Contains(l.text, computedText) {
			in.hidden = true // a command line with a gap in it need not be whole
			continue
		}
		if err := add(segs, err, false); err != nil {
			return nil, err
		}
	}
	for i, ws := range [][][]string{in.argvs, in.trials} {
		for _, w := range ws {
			segs, err := a.unwrap(Segment{Dialect: seg.Dialect, FedBy: fed.progs, stdin: fed.text, pipe: fed.pipe}, w, depth+1)
			if err := add(segs, err, i == 1); err != nil {
				return nil, err
			}
		}
	}
	for _, w := range in.boxed {
		segs, err := a.unwrap(Segment{Dialect: POSIX, FedBy: seg.FedBy, stdin: seg.stdin, body: seg.body, pipe: seg.pipe}, w, depth+1)
		for i := range segs {
			s := &segs[i]
			s.Writes, s.Reads, s.touched = seg.box.paths(s.Writes), seg.box.paths(s.Reads), seg.box.paths(s.touched)
			s.into, s.moved, s.boxed = seg.box.paths(s.into), seg.box.paths(s.moved), true
		}
		if err := add(segs, err, true); err != nil {
			return nil, err
		}
	}
	if len(in.deletes) > 0 {
		out = append(out, Segment{Dialect: seg.Dialect, Program: "rm", Args: in.deletes, Text: seg.Text, Wrapper: true})
	}
	seg.Writes = append(seg.Writes, in.writes...)
	seg.Reads = append(seg.Reads, in.reads...)
	seg.touched = append(seg.touched, in.touched...)
	seg.deep = append(seg.deep, in.deep...)
	seg.Hidden = seg.Hidden || in.hidden
	return inFolder(in.dir, seg.Dialect, out), nil
}

// inFolder puts the segments of commands that run in a folder between a move into it and one back.
func inFolder(dir string, d Dialect, segs []Segment) []Segment {
	if dir == "" || len(segs) == 0 {
		return segs
	}
	out := append([]Segment{{Dialect: d, Program: "pushd", Args: []string{dir}, Text: "cd " + dir, Wrapper: true}}, segs...)
	return append(out, Segment{Dialect: d, Program: "popd", Text: "cd -", Wrapper: true})
}

// feed is what the commands a segment runs read on their standard input.
func (s *Segment) feed() feed {
	f := feed{progs: s.FedBy, pipe: s.pipe}
	if text, ok := fedText(s); ok {
		f.text = &text
	}
	return f
}

// within gives the commands a segment runs the variables set for it, until the function it returns is called. What
// they export ends with them, unless they run in the same shell.
func (a *analysis) within(seg *Segment, same bool) func() {
	outer, lasting := len(a.outer), len(a.lasting)
	a.outer = a.add(a.outer, seg.Env)
	return func() {
		a.outer = a.outer[:outer]
		if !same {
			a.lasting = a.lasting[:lasting]
		}
	}
}

// gitVariables are the starts of the variables that change what git, its hooks or the engine do.
var gitVariables = newPattern(`^(?:HOME|USERPROFILE|XDG_CONFIG_HOME|APPDATA|LOCALAPPDATA|SHELLOPTS|CLAUDECODE|SKIP|GIT_|HUSKY|PRE_COMMIT|AGENTREADY_|BASH_FUNC_)`)

// add adds the variables that matter to a list, each once.
func (a *analysis) add(list, names []string) []string {
	for _, n := range names {
		if gitVariables.MatchString(n) && !contains(list, n) {
			list = append(list, n)
		}
	}
	if len(list) > 256 {
		a.steps = maxSteps // nobody sets so many: the rest of the line is not read
	}
	return list
}

// keep records variables that hold for the commands after this one.
func (a *analysis) keep(names []string) { a.lasting = a.add(a.lasting, names) }

// inside judges a command line that a segment's program runs.
func (a *analysis) inside(seg *Segment, text string, d Dialect, depth int) ([]Segment, error) {
	defer a.within(seg, false)()
	return a.analyze(text, d, seg.feed(), depth+1)
}

// unwrap peels wrappers (sudo, env, sh -c, cmd /c, powershell -Command, xargs, find -exec, npx …) off the words and
// returns the resulting segments, together with those of the commands a program's arguments tell it to run.
func (a *analysis) unwrap(seg Segment, w []string, depth int) ([]Segment, error) {
	if depth > maxDepth {
		return nil, errUnparsable
	}
	var out []Segment
	wrapper := func(prog string, args []string, text string) {
		s := seg
		s.Program, s.Args, s.Wrapper, s.Text = prog, args, true, text
		s.Writes, s.Reads = nil, nil
		out = append(out, a.variables(s))
	}
	// leave ends a command of which only what it runs is judged. Its redirections and variables are its own.
	leave := func(segs []Segment, err error) ([]Segment, error) {
		if err != nil {
			return nil, err
		}
		if len(seg.Writes)+len(seg.Reads)+len(seg.Env) > 0 {
			s := Segment{Dialect: seg.Dialect, Text: seg.Text, Wrapper: true, Env: seg.Env, Writes: seg.Writes, Reads: seg.Reads}
			out = append(out, s)
		}
		return append(out, segs...), nil
	}
	for {
		// Leading environment assignments.
		for len(w) > 0 && seg.Dialect != Cmd && isAssign(w[0]) {
			in, err := a.assignment(&seg, w[0], depth)
			if err != nil {
				return nil, err
			}
			out, w = append(out, in...), w[1:]
		}
		if len(w) == 0 {
			if len(seg.Env) > 0 || len(seg.Writes) > 0 {
				a.keep(seg.Env) // "HOME=/x" alone sets it for the commands after it
				seg.Text = strings.Join(seg.Env, " ")
				out = append(out, seg)
			} else if len(seg.Reads) > 0 { // "done < file"
				seg.Wrapper, seg.Text = true, strings.Join(seg.Reads, " ")
				out = append(out, seg)
			}
			return out, nil
		}
		prog := normProgram(w[0], seg.Dialect)
		if seg.Dialect == POSIX && keywords[prog] {
			w = w[1:]
			continue
		}
		if seg.Dialect == POSIX && prog == "function" && len(w) > 1 {
			// "function f { …; }": the body's first command follows the name (and an optional "()").
			w = w[2:]
			if len(w) > 0 && w[0] == "()" {
				w = w[1:]
			}
			continue
		}
		if seg.Dialect == POSIX && compound[prog] || prog == "foreach-object" && len(w) == 1 {
			if (prog == "for" || prog == "select") && len(w) > 1 {
				a.keep(w[1:2])
			}
			return out, nil
		}
		if seg.Dialect == PowerShell && prog == "." && len(w) > 1 {
			seg.call = true
			w = w[1:] // ". <command>" runs the command in the current scope
			continue
		}
		if seg.Dialect == Cmd {
			if n := cmdPrefix(w); n > 0 {
				w = cmdWords(w[n:]) // "if exist x del x", "do @del %f", "else …", "call …": the command after them
				continue
			}
		}
		if seg.Dialect == PowerShell && strings.HasPrefix(prog, "$env:") && strings.Contains(prog, "=") {
			seg.Env = append(seg.Env, strings.ToUpper(strings.TrimPrefix(prog, "$env:")))
			a.keep(seg.Env)
			seg.Program, seg.Text = "$env", strings.Join(w, " ")
			return append(out, seg), nil
		}
		raw, args := w[0], w[1:]
		seg.Text = strings.Join(w, " ")
		if prog != engineName && (a.engine != nil && a.engine(raw) || engineShape(prog, raw, args)) {
			prog = engineName
		}
		if sub, ok := strings.CutPrefix(prog, "git-"); ok && sub != "" && prog != "git-bash" && prog != "git-cmd" {
			prog, args = "git", append([]string{sub}, args...) // git's own programs: /usr/lib/git-core/git-reset
		}
		if strings.HasPrefix(prog, "ld-linux") || strings.HasPrefix(prog, "ld-musl") {
			prog = "ld.so"
		}
		if prog == "exec" {
			for _, x := range args { // "exec -c" runs the command without any variable, the agent markers among them
				if !strings.HasPrefix(x, "-") {
					break
				}
				if strings.Contains(x, "c") {
					seg.Env = append(seg.Env, agentMarkers...)
				}
			}
		}
		looksUp := prog == "command" && len(args) > 0 && (args[0] == "-v" || args[0] == "-V")
		if t, ok := prefixTools[prog]; ok && !looksUp {
			n, ok := t.rest(args)
			dir := ""
			if ok && t.dir != "" {
				if v := t.given(args[:n], t.dir); len(v) > 0 {
					dir = v[len(v)-1]
				}
			}
			switch {
			case ok && !t.keep && dir == "":
				if prog == "runuser" {
					for _, c := range optValues(args, "ugGsw", "c", "--command") {
						segs, err := a.inside(&seg, c, POSIX, depth)
						if err != nil {
							return nil, err
						}
						out = append(out, segs...)
					}
				}
				if t.writes != "" {
					seg.Writes = append(seg.Writes, t.given(args[:n], t.writes)...)
				}
				w = args[n:]
				continue
			case ok && n < len(args):
				segs, err := a.run(&seg, inner{trials: [][]string{args[n:]}, dir: dir}, depth)
				if err != nil {
					return nil, err
				}
				if out = append(out, segs...); !t.keep {
					return leave(nil, nil)
				}
			}
		}
		switch prog {
		case "sudo", "doas", "pkexec", "gsudo", "runas", "su":
			wrapper(prog, args, seg.Text)
			if prog == "su" {
				for _, c := range optValues(args, "gGsw", "c", "--command", "--session-command") {
					segs, err := a.inside(&seg, c, POSIX, depth)
					if err != nil {
						return nil, err
					}
					out = append(out, segs...)
				}
				return leave(nil, nil)
			}
			n := skipOpts(args, set("-u", "-g", "-p", "-C", "-D", "-h", "-r", "-t", "-U", "-T", "--user", "/user"))
			if prog == "runas" && n < len(args) {
				return leave(nil, nil)
			}
			w = args[n:]
			continue
		case "env":
			n, text, dir, err := a.envWords(&seg, args, &out, depth)
			if err != nil {
				return nil, err
			}
			if text != "" {
				in := inner{dir: dir}
				in.sh(text)
				return leave(a.run(&seg, in, depth))
			}
			if dir != "" && n < len(args) {
				return leave(a.run(&seg, inner{argvs: [][]string{args[n:]}, dir: dir}, depth))
			}
			w = args[n:]
			continue
		case "go":
			// "go run <package> …" of the engine's own command is the engine.
			if n := goRunPackage(args); n > 0 {
				if pkg := strings.ReplaceAll(args[n], `\`, "/"); enginePackage(pkg) || engineShape("go", "./"+path.Base(pkg), args[n+1:]) {
					w = append([]string{engineName}, args[n+1:]...)
					continue
				}
			}
		case "start":
			// cmd's start [/b] [/wait] ["title"] <command>
			if seg.Dialect == Cmd {
				n, dir := 0, ""
				for ; n < len(args) && (strings.HasPrefix(args[n], "/") || args[n] == ""); n++ {
					if low := strings.ToLower(args[n]); low == "/d" || low == "/node" || low == "/affinity" {
						if n++; low == "/d" && n < len(args) {
							dir = args[n]
						}
					} else if len(low) > 2 && strings.HasPrefix(low, "/d") {
						dir = args[n][2:]
					}
				}
				if n < len(args) {
					wrapper(prog, args, seg.Text)
					// The first word can be a title whose quotes an outer shell took.
					in := inner{argvs: [][]string{args[n:]}, dir: dir}
					if n+1 < len(args) {
						in.trials = [][]string{args[n+1:]}
					}
					return leave(a.run(&seg, in, depth))
				}
			}
		case engineName:
			args = engineArgs(args)
			// "agentready run [--task T] [--] <command…>" runs the command itself, without a shell: it is judged as
			// that command (the run's record is the engine's own).
			global := set("--vault", "--session", "--task")
			if n := skipOpts(args, global); n < len(args) && args[n] == "run" {
				m := n + 1 + skipOpts(args[n+1:], global)
				if m < len(args) {
					// "agentready run" itself is judged too: not every role may record a run.
					wrapper(prog, args[:m], strings.Join(append([]string{raw}, args[:m]...), " "))
					w = args[m:]
					continue
				}
			}
		case "wsl":
			n := skipOpts(args, set("-d", "--distribution", "-u", "--user", "--cd", "--shell-type"))
			if n < len(args) && (args[n] == "-e" || args[n] == "--exec" || args[n] == "--" || args[n] == "~") {
				n++
			}
			n = min(n, len(args))
			seg.Dialect = POSIX
			if len(args)-n == 1 && strings.ContainsAny(args[n], " \t;|&") {
				return leave(a.inside(&seg, args[n], POSIX, depth)) // the words go through the distribution's shell
			}
			w = args[n:]
			continue
		case "npx", "bunx", "pnpx":
			n := skipOpts(args, set("-p", "--package", "-c", "--call", "-w", "--workspace"))
			for _, c := range optValues(args[:n], "pw", "c", "--call") {
				segs, err := a.inside(&seg, c, POSIX, depth)
				if err != nil {
					return nil, err
				}
				out = append(out, segs...)
			}
			if n < len(args) {
				w = append([]string{packageProgram(args[n])}, args[n+1:]...)
				continue
			}
		case "npm", "pnpm", "yarn", "bun":
			if n, text := packageExec(prog, args); text != "" {
				segs, err := a.inside(&seg, text, POSIX, depth)
				if err != nil {
					return nil, err
				}
				out = append(out, segs...)
			} else if n >= 0 {
				w = append([]string{packageProgram(args[n])}, args[n+1:]...)
				continue
			}
		case "python", "python3", "py", "pypy3":
			if m := moduleWords(args); m != nil {
				w = m
				continue
			}
		case "busybox", "toybox", "coreutils":
			if len(args) > 0 {
				if tool, ok := strings.CutPrefix(args[0], "--coreutils-prog="); ok {
					w = append([]string{tool}, args[1:]...)
					continue
				}
				if !strings.HasPrefix(args[0], "-") {
					w = args
					continue
				}
			}
		case "deno":
			if n := skipOpts(args, set("--config", "--import-map", "--lock", "-c")); n < len(args) && args[n] == "run" {
				m := n + 1 + skipOpts(args[n+1:], set("--config", "--import-map", "--lock", "-c"))
				if m < len(args) && (strings.HasPrefix(args[m], "npm:") || strings.HasPrefix(args[m], "jsr:")) {
					w = append([]string{packageProgram(args[m][4:])}, args[m+1:]...)
					continue
				}
			}
		case "unset":
			for _, x := range args {
				seg.Hidden = seg.Hidden || strings.Contains(x, "$") && !seg.known
				if !strings.HasPrefix(x, "-") {
					seg.Env = append(seg.Env, x)
				}
			}
			a.keep(seg.Env)
		case "read", "mapfile", "readarray", "getopts", "printf":
			// They set variables, which reach the commands after them when they are exported already, as HOME is.
			if names := namesSet(prog, args); seg.Dialect == POSIX {
				a.keep(names)
			}
		case "set", "export", "setx", "declare", "typeset", "readonly", "local":
			exports := prog == "export" || (prog == "declare" || prog == "typeset") && hasLetter(args, "x", "")
			for _, x := range args {
				if exports && seg.Dialect == POSIX && isName(x) {
					seg.Env = append(seg.Env, strings.ToUpper(x)) // "export NAME" passes on what the line gave it before
				}
				if name, _, _ := strings.Cut(x, "="); prog == "export" && strings.Contains(name, "$") && !seg.known {
					seg.Hidden = true // which variable it sets is computed
				}
				if !isAssign(x) {
					continue
				}
				in, err := a.assignment(&seg, x, depth)
				if err != nil {
					return nil, err
				}
				out = append(out, in...)
				seg.Env[len(seg.Env)-1] = strings.ToUpper(seg.Env[len(seg.Env)-1])
			}
			if prog == "setx" && len(args) > 0 {
				seg.Env = append(seg.Env, strings.ToUpper(args[0]))
			}
			a.keep(seg.Env)
		case "set-item", "clear-item", "new-item", "remove-item", "set-content", "clear-content", "rename-item":
			for _, x := range args { // PowerShell's Env: drive
				if name, ok := cutPrefixFold(x, "env:"); ok {
					seg.Env = append(seg.Env, strings.ToUpper(strings.TrimLeft(name, `/\`)))
				}
			}
			a.keep(seg.Env)
		case "cmake":
			if len(args) > 1 && args[0] == "-E" { // CMake's portable commands
				names := map[string]string{"remove": "rm", "remove_directory": "rm", "rename": "mv", "copy": "cp",
					"copy_directory": "cp", "copy_if_different": "cp", "create_symlink": "ln", "make_directory": "mkdir"}
				tool := args[1]
				if n := names[tool]; n != "" {
					tool = n
				}
				w = append([]string{tool}, args[2:]...)
				continue
			}
		}
		seg.raw, seg.argv = raw, args
		var in inner
		if looseTools[prog] {
			in = looseInner(args)
		} else if f := innerOf[prog]; f != nil {
			in = f(a, &seg, args)
		}
		segs, err := a.run(&seg, in, depth)
		if err != nil {
			return nil, err
		}
		out = append(out, segs...)
		if in.only {
			if !seg.Hidden {
				return leave(nil, nil)
			}
			seg.Program, seg.Args, seg.Wrapper = prog, args, true
			return append(out, a.variables(seg)), nil
		}
		seg.Program = prog
		if seg.Args == nil {
			seg.Args = args
		}
		return a.finish(out, seg, depth)
	}
}

// variables adds the variables that are set around a command to those set for it, where a rule looks for them: a
// folder or a setting that changes what git or the engine does.
func (a *analysis) variables(s Segment) Segment {
	if s.Program == "git" || s.Program == engineName {
		s.Env = append(append(s.Env[:len(s.Env):len(s.Env)], a.outer...), a.lasting...)
	}
	return s
}

// finish normalises the arguments of a command nothing more is to be peeled off, and collects the files it writes,
// moves and reads.
func (a *analysis) finish(out []Segment, seg Segment, depth int) ([]Segment, error) {
	if seg.Program == "git" {
		normaliseGit(&seg)
		segs, err := a.run(&seg, gitInner(a, &seg), depth)
		if err != nil {
			return nil, err
		}
		out = append(out, segs...)
	} else {
		stripValues(&seg)
	}
	if seg.Program == "yarn" && len(seg.Positional()) == 0 && !contains(seg.Args, "--version") && !contains(seg.Args, "-v") && !contains(seg.Args, "--help") && !contains(seg.Args, "-h") {
		seg.Args = append([]string{"install"}, seg.Args...) // yarn alone installs
	}
	seg.Writes = append(seg.Writes, writesOf(seg)...)
	seg.into = intoOf(seg)
	seg.moved, seg.fills = movedOf(seg), fillsOf(seg)
	seg.Reads = append(seg.Reads, readsOf(seg)...)
	if files, written := itemsOf(seg); written {
		seg.Writes, seg.moved = append(seg.Writes, files...), append(seg.moved, files...)
	} else {
		seg.Reads = append(seg.Reads, files...)
	}
	seg.deep = append(seg.deep, deepOf(seg)...)
	return append(out, a.variables(seg)), nil
}

// envWords reads env's options and assignments: the index of the command env runs, or the command line of -S, and the
// folder env runs it in.
func (a *analysis) envWords(seg *Segment, args []string, out *[]Segment, depth int) (n int, text, dir string, err error) {
	next := func(rest string) string {
		if rest != "" {
			return rest
		}
		if n++; n < len(args) {
			return args[n]
		}
		return ""
	}
	for ; n < len(args); n++ {
		w := args[n]
		switch {
		case w == "--":
			return n + 1, "", dir, nil
		case w == "-":
			seg.Env = append(seg.Env, agentMarkers...)
		case strings.HasPrefix(w, "--"):
			name, val, has := strings.Cut(w, "=")
			value := func() string {
				if has {
					return val
				}
				return next("")
			}
			switch {
			case len(name) < 4:
			case strings.HasPrefix("--unset", name):
				seg.Env = append(seg.Env, value())
			case strings.HasPrefix("--ignore-environment", name):
				// Clearing the environment takes away the agent markers with everything else.
				seg.Env = append(seg.Env, agentMarkers...)
			case strings.HasPrefix("--chdir", name):
				dir = value()
			case strings.HasPrefix("--argv0", name):
				value()
			case strings.HasPrefix("--split-string", name):
				text := value()
				return n, strings.Join(append([]string{text}, args[min(n+1, len(args)):]...), " "), dir, nil
			}
		case strings.HasPrefix(w, "-"):
			for k := 1; k < len(w); k++ {
				switch w[k] {
				case 'i':
					seg.Env = append(seg.Env, agentMarkers...)
					continue
				case 'u':
					seg.Env = append(seg.Env, next(w[k+1:]))
				case 'C':
					dir = next(w[k+1:])
				case 'P', 'a':
					next(w[k+1:])
				case 'S':
					text := next(w[k+1:])
					return n, strings.Join(append([]string{text}, args[min(n+1, len(args)):]...), " "), dir, nil
				default:
					continue
				}
				break
			}
		case isAssign(w):
			in, err := a.assignment(seg, w, depth)
			if err != nil {
				return 0, "", "", err
			}
			*out = append(*out, in...)
		case strings.IndexByte(w, '=') > 0: // env sets any name, such as bash's BASH_FUNC_x%%, which no shell assignment can
			name, _, _ := strings.Cut(w, "=")
			seg.Env = append(seg.Env, name)
		default:
			return n, "", dir, nil
		}
	}
	return len(args), "", dir, nil
}

// namesSet are the variables a builtin sets that names them as words.
func namesSet(prog string, args []string) []string {
	switch prog {
	case "printf":
		return optValues(args[:min(2, len(args))], "", "v")
	case "getopts":
		return args[min(1, len(args)):min(2, len(args))]
	}
	var out []string
	valued := "dnOsuCc"
	if prog == "read" {
		valued = "adinNptu"
	}
	for _, x := range operands(args, valued) {
		if isName(x) {
			out = append(out, x)
		}
	}
	if prog == "read" {
		out = append(out, optValues(args, "dinNptu", "a")...)
	}
	return out
}

// looseInner tries every word that can start a command, and the last word as a whole command line.
func looseInner(args []string) inner {
	var in inner
	for i, w := range args {
		if strings.HasPrefix(w, "-") || w == "" {
			continue
		}
		if len(in.trials) < 12 {
			in.trials = append(in.trials, args[i:])
		}
		if strings.ContainsAny(w, " \t") {
			in.sh(w)
		}
	}
	return in
}

// packageExec finds the command an npm, pnpm, yarn or bun line runs from a package: where its words start (-1: none),
// or its text for -c.
func packageExec(prog string, args []string) (int, string) {
	value := set("-p", "--package", "-c", "--call", "-w", "--workspace", "-C", "--dir", "--filter", "-F", "--prefix", "--cwd")
	n := skipOpts(args, value)
	if n >= len(args) {
		return -1, ""
	}
	switch sub := args[n]; {
	case sub == "dlx", sub == "exec", sub == "x" && prog != "yarn", sub == "explore" && prog == "npm":
		m := n + 1 + skipOpts(args[n+1:], value)
		if text := optValues(args[n+1:m], "pwCF", "c", "--call"); len(text) > 0 {
			return -1, text[0]
		}
		if sub == "explore" {
			m++
			if m < len(args) && args[m] == "--" {
				m++
			}
		}
		if m < len(args) {
			return m, ""
		}
	case prog != "npm" && deleteTools[sub]:
		return n, "" // yarn, pnpm and bun run a package's program by its bare name
	case prog != "npm" && sub == "run":
		if m := n + 1 + skipOpts(args[n+1:], value); m < len(args) && deleteTools[args[m]] {
			return m, "" // and by "run"
		}
	}
	return -1, ""
}

// deleteTools are the npm programs that delete files.
var deleteTools = set("rimraf", "del", "del-cli", "trash", "trash-cli", "shx")

// packageProgram is the program a package given to npx, dlx or deno starts, without its version.
func packageProgram(p string) string {
	if i := strings.LastIndexByte(p, '@'); i > 0 {
		p = p[:i]
	}
	return p
}

// moduleWords returns the module "python -m" runs and its arguments, or nil.
func moduleWords(args []string) []string {
	for i := 0; i < len(args); i++ {
		w := args[i]
		if len(w) < 2 || w[0] != '-' || w[1] == '-' {
			return nil
		}
		for k := 1; k < len(w); k++ {
			switch w[k] {
			case 'm':
				if k < len(w)-1 {
					return append([]string{w[k+1:]}, args[i+1:]...) // python -mpip
				}
				if i+1 < len(args) {
					return args[i+1:]
				}
				return nil
			case 'c':
				return nil
			case 'W', 'X':
				if k == len(w)-1 {
					i++
				}
				k = len(w)
			}
		}
	}
	return nil
}

// optValues returns the values of the options named, in the forms getopt reads: "-x v", "-xv", a cluster that ends in
// x, "--long v", "--long=v" and a prefix of the long name. valued are the other short options that take a value,
// which end a cluster.
func optValues(args []string, valued, letters string, longs ...string) []string {
	var out []string
	for i := 0; i < len(args); i++ {
		w := args[i]
		if w == "--" {
			break
		}
		if strings.HasPrefix(w, "--") {
			name, val, has := strings.Cut(w, "=")
			for _, l := range longs {
				if name == l || len(name) >= 5 && strings.HasPrefix(l, name) {
					if has {
						out = append(out, val)
					} else if i+1 < len(args) {
						i++
						out = append(out, args[i])
					}
					break
				}
			}
			continue
		}
		if len(w) < 2 || w[0] != '-' {
			continue
		}
		for k := 1; k < len(w); k++ {
			named, other := strings.IndexByte(letters, w[k]) >= 0, strings.IndexByte(valued, w[k]) >= 0
			if !named && !other {
				continue
			}
			v := strings.TrimPrefix(w[k+1:], "=")
			if v == "" && i+1 < len(args) {
				i++
				v = args[i]
			}
			if named {
				out = append(out, v)
			}
			break
		}
	}
	return out
}

// operands returns the arguments that are neither options nor their values. valued are the short options that take a
// value, longs the long ones that take the next word.
func operands(args []string, valued string, longs ...string) []string {
	var out []string
	for i := 0; i < len(args); i++ {
		w := args[i]
		switch {
		case w == "--":
			return append(out, args[i+1:]...)
		case strings.HasPrefix(w, "--"):
			if contains(longs, w) {
				i++
			}
		case len(w) > 1 && w[0] == '-':
			for k := 1; k < len(w); k++ {
				if strings.IndexByte(valued, w[k]) >= 0 {
					if k == len(w)-1 {
						i++
					}
					break
				}
			}
		default:
			out = append(out, w)
		}
	}
	return out
}
