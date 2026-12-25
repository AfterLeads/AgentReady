package cli

import (
	"bufio"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/afterleads/agentready/internal/adapter"
	"github.com/afterleads/agentready/internal/brand"
	"github.com/afterleads/agentready/internal/config"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/detect"
	"github.com/afterleads/agentready/internal/engine"
	"github.com/afterleads/agentready/internal/gitx"
	"github.com/afterleads/agentready/internal/platform"
	"github.com/afterleads/agentready/internal/state"
	"github.com/afterleads/agentready/internal/ui"
)

func init() {
	Register(&Command{Path: "ui", Summary: "Open the settings page in your browser",
		Help: "Starts a settings page on this computer only (127.0.0.1, a free port, an address with a one-time key) and opens " +
			"it in your browser. Every setting of config.yaml is on it with a plain explanation in English and Arabic: the " +
			"checks and when they run, approvals, the agent guard, limits, reviews, git and commit rules, repository checks, " +
			"docs, dependencies, planning, memory and the agent tools. Nothing is written until you save; the page checks " +
			"the settings first and writes .agentready/config.yaml in the project for you, and every save can be undone. " +
			"A change that loosens protection waits until you type the code this terminal shows, so keep it open; an agent " +
			"cannot start the page. In a project without AgentReady the page offers to set it up. Type q and Enter, or " +
			"press Close settings on the page, to stop it.",
		Examples: []string{"agentready ui", "agentready ui --lang ar", "agentready ui --port 8765 --no-open"},
		Who:      WhoHuman, Mutates: true,
		Flags: func(fs *flag.FlagSet, c *Ctx) {
			c.IntFlag(fs, "port", 0, "the port on 127.0.0.1 (0 picks a free one)")
			c.BoolFlag(fs, "no-open", "print the address without opening a browser")
			c.StrFlag(fs, "lang", "", "the language the page opens in: en or ar (the page has a switch too)")
		},
		Run: runUI})
}

// uiLines reads the terminal's lines for the settings page, one goroutine for the whole run.
func uiLines(r io.Reader) <-chan string {
	out := make(chan string)
	go func() {
		br := bufio.NewReader(r)
		for {
			line, err := platform.ReadLine(br)
			if err != nil {
				close(out)
				return
			}
			out <- line
		}
	}()
	return out
}

func runUI(c *Ctx) (any, error) {
	if c.agentMarker() != "" {
		return nil, core.M("AR-E0401", "{cmd}", "ui")
	}
	lang := c.String("lang")
	switch lang {
	case "", "en", "ar":
	default:
		return nil, core.M("AR-E0005", "{value}", lang, "{name}", "--lang", "{reason}", "the page speaks English and Arabic", "{allowed}", "en, ar")
	}
	env, err := c.EngineEnv()
	if err != nil {
		return nil, err
	}
	token, err := core.RandomHex(core.SystemRandom{}, 32)
	if err != nil {
		return nil, core.Internal(err)
	}
	b := &uiBackend{c: c, env: env}
	srv := ui.NewServer(b, token, lang, core.SystemRandom{})
	ls, err := platform.ServeLocal(c.Int("port"), srv.Handle)
	if err != nil {
		return nil, core.M("AR-E1203", "{reason}", err.Error())
	}
	defer func() { _ = ls.Close() }()
	srv.SetOrigin(ls.URL)
	url := ls.URL + "/?t=" + token
	b.say("AgentReady settings page: %s\n", url)
	// The browser opens for a person: at a terminal, or in Git Bash's window. A script, or a test, gets the address.
	person := c.IO.IsTTY != nil && c.IO.IsTTY() || c.getenv("MSYSTEM") != "" && c.getenv("TERM_PROGRAM") == "mintty"
	if c.Bool("no-open") || !person || platform.OpenBrowser(url) != nil {
		b.say("Open the address above in your browser.\n")
	} else {
		b.say("It is opening in your browser. If it does not, open the address above.\n")
	}
	if err := c.humanProblem("ui"); err != nil {
		e := core.As(err)
		b.say("Note: changes that loosen protection need a code typed here, and %s. %s.\n", e.What, strings.TrimSuffix(e.Do, "."))
	} else {
		b.say("Keep this window open: changes that loosen protection ask for a code here.\n")
	}
	b.say("Type q and press Enter to stop the page.\n")
	stops := uiLoop(c, b, srv)
	c.Printf("The settings page is closed (%s).\n", stops)
	return map[string]any{"url": ls.URL, "saves": b.applied, "stopped": stops}, nil
}

// uiLoop serves the terminal side of the page until the person stops it: it asks for the code of every change
// that loosens protection, and stops on q, at the end of the input (nobody could type q any more), or when the page
// is closed.
func uiLoop(c *Ctx, b *uiBackend, srv *ui.Server) string {
	lines := uiLines(c.IO.Stdin)
	for {
		select {
		case <-srv.Closed():
			return "closed from the page"
		case line, ok := <-lines:
			if !ok {
				return "the terminal input ended"
			}
			switch strings.ToLower(strings.TrimSpace(line)) {
			case "q", "quit", "exit", "stop":
				return "stopped in the terminal"
			case "":
			default:
				b.say("Nothing is waiting for a code. Type q and press Enter to stop the page.\n")
			}
		case p := <-srv.Confirmations():
			if lines = confirmPending(c, b, srv, p, lines); lines == nil {
				return "the terminal input ended"
			}
		}
	}
}

// confirmPending asks the person for the code of one change. It returns the lines channel, nil once it ended.
func confirmPending(c *Ctx, b *uiBackend, srv *ui.Server, p *ui.Pending, lines <-chan string) <-chan string {
	if err := c.humanProblem("ui"); err != nil {
		srv.Confirm(p, false, err)
		return lines
	}
	code, err := core.RandomCode(core.SystemRandom{}, CodeAlphabet, 4)
	if err != nil {
		srv.Confirm(p, false, core.Internal(err))
		return lines
	}
	var card strings.Builder
	fmt.Fprintf(&card, "\nThe settings page asks to %s. This loosens protection:\n", p.Summary)
	for _, w := range p.Weakens {
		fmt.Fprintf(&card, "  - %s\n", w)
	}
	card.WriteString("Press Enter alone to refuse.")
	b.say("%s\nType %s to confirm: ", card.String(), code)
	var typed string
	ok := lines != nil
	if ok {
		select {
		case typed, ok = <-lines:
		case <-srv.Closed():
			srv.Confirm(p, false, core.M("AR-E1204", "{why}", "the settings page was closed"))
			return lines
		}
	}
	typed = strings.TrimSpace(typed)
	switch {
	case typed == "":
		srv.Confirm(p, false, core.M("AR-E1204", "{why}", "nothing was typed in the terminal"))
		b.say("Not confirmed: nothing changed.\n")
	case !strings.EqualFold(typed, code):
		srv.Confirm(p, false, core.M("AR-E0403"))
		b.say("The code did not match: nothing changed.\n")
	default:
		srv.Confirm(p, true, nil)
	}
	if !ok {
		return nil
	}
	return lines
}

// uiBackend does the settings page's work with the engine, opening the project afresh for every request.
type uiBackend struct {
	c       *Ctx
	env     engine.Env
	out     sync.Mutex
	applied int
}

func (b *uiBackend) say(format string, a ...any) {
	b.out.Lock()
	defer b.out.Unlock()
	fmt.Fprintf(b.c.IO.Stderr, format, a...)
}

// open opens the project; found is false when the folder has no vault yet.
func (b *uiBackend) open() (*engine.Engine, bool, error) {
	e, err := engine.OpenSettings(b.env)
	if err != nil {
		if ce := core.As(err); ce.Code == "AR-E0101" {
			return nil, false, nil
		}
		return nil, false, err
	}
	return e, true, nil
}

func (b *uiBackend) openFound() (*engine.Engine, error) {
	e, found, err := b.open()
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, core.M("AR-E0101", "{vault}", brand.VaultDir, "{path}", b.env.Cwd)
	}
	return e, nil
}

type uiAdapter struct {
	Name      string     `json:"name"`
	Summary   ui.T       `json:"summary"`
	Chat      bool       `json:"chat"`       // the tool answers the chat commands as it is installed now
	ChatNeeds string     `json:"chat_needs"` // the optional part they wait for
	ChatHow   ui.T       `json:"chat_how"`   // how they are typed there, when that differs
	ChatGone  bool       `json:"chat_gone"`  // that part is turned on, but its file is not there
	Installed bool       `json:"installed"`
	With      []string   `json:"with"`
	Options   []uiOption `json:"options"`
}

type uiOption struct {
	Name    string `json:"name"`
	Summary ui.T   `json:"summary"`
}

type uiState struct {
	Version          string                    `json:"version"`
	Root             string                    `json:"root"`
	ConfigPath       string                    `json:"config_path"`
	Exists           bool                      `json:"exists"`
	Problem          any                       `json:"problem"`
	Config           config.Config             `json:"config"`
	SHA              string                    `json:"sha"`
	Defaults         config.Config             `json:"defaults"`
	Presets          map[string]map[string]any `json:"presets"`
	Detected         []config.Gate             `json:"detected"`
	DetectedProfiles config.GateProfiles       `json:"detected_profiles"`
	Adapters         []uiAdapter               `json:"adapters"`
	Saves            []engine.UndoEntry        `json:"saves"`
	CanConfirm       bool                      `json:"can_confirm"`
	ConfirmNote      any                       `json:"confirm_note"`
	Lazy             *uiLazy                   `json:"lazy,omitempty"`
	LazyGaps         []ui.T                    `json:"lazy_gaps"` // why profile lazy is only half on
	LazyHeld         bool                      `json:"lazy_held"` // somebody else than the person switched it off
	LazyKept         []string                  `json:"lazy_kept"` // the settings that stay stricter since then
	LazyOn           *config.Config            `json:"lazy_on"`   // the settings with Lazy mode switched on
	LazyOff          *config.Config            `json:"lazy_off"`  // the settings with Lazy mode switched off
	Stop             *state.Stop               `json:"stop"`      // the emergency stop, while it is set
	Remotes          []engine.RemoteView       `json:"remotes"`   // the git remotes no person trusts as they are now
}

// uiLazy is the Lazy mode cockpit on the overview: whether the mandate holds, what waits on the person, the merges
// approved since their last look and the trust each area has earned. The page shows it; the person acts in the
// terminal with the commands it names.
type uiLazy struct {
	Mandate string                     `json:"mandate"`
	Reason  string                     `json:"reason,omitempty"`
	Inbox   []*engine.InboxItem        `json:"inbox"`
	Merges  []*engine.LazyMerge        `json:"merges"`
	Max     int                        `json:"max_unseen_merges"`
	Areas   map[string]*state.LazyArea `json:"areas"`
}

// lazyCockpit fills the cockpit; nil outside profile lazy. A plan that is missing or not approved yet still shows
// the inbox, which names the step that comes next.
func lazyCockpit(e *engine.Engine) *uiLazy {
	if e.Cfg.Profile != "lazy" {
		return nil
	}
	l := &uiLazy{Mandate: "none", Inbox: []*engine.InboxItem{}, Merges: []*engine.LazyMerge{}, Areas: map[string]*state.LazyArea{}}
	if in, err := e.LazyInbox(""); err == nil {
		l.Inbox = in
	}
	if r, err := e.LazyReport(); err == nil {
		l.Merges, l.Max, l.Areas = r.Merges, r.Max, r.Areas
	}
	if st, err := e.LazyNext(""); err == nil && st.Plan != "" {
		if mv, err := e.Mandate(st.Plan); err == nil {
			l.Mandate, l.Reason = mv.Status, mv.Reason
		}
	}
	return l
}

// profilePresets are the settings each profile gives its own value, so that the page can apply them when the
// person picks a profile: the file holds every key, so a profile alone changes nothing.
func profilePresets() map[string]map[string]any {
	byProfile := map[string]config.Config{}
	keys := map[string]bool{}
	def := config.Defaults()
	for _, p := range config.Profiles {
		cfg, err := config.Parse([]byte("profile: " + p + "\n"))
		if err != nil {
			continue
		}
		byProfile[p] = cfg
		for _, k := range config.Keys() {
			a, _ := cfg.Get(k)
			d, _ := def.Get(k)
			if k != "profile" && !reflect.DeepEqual(a, d) {
				keys[k] = true
			}
		}
	}
	out := map[string]map[string]any{}
	for p, cfg := range byProfile {
		m := map[string]any{}
		for k := range keys {
			m[k], _ = cfg.Get(k)
		}
		out[p] = m
	}
	return out
}

func (b *uiBackend) State() (any, error) {
	e, found, err := b.open()
	if err != nil {
		return nil, err
	}
	st := &uiState{Version: brand.Version, Exists: found, Defaults: config.Defaults(), Presets: profilePresets(),
		Adapters: []uiAdapter{}, Saves: []engine.UndoEntry{}, LazyGaps: []ui.T{}, LazyKept: []string{}, Remotes: []engine.RemoteView{}}
	if err := b.c.humanProblem("ui"); err != nil {
		st.ConfirmNote = ui.ErrorBody(err)
	} else {
		st.CanConfirm = true
	}
	options := map[string][]string{}
	if found {
		st.Root, st.ConfigPath, st.Config, st.SHA = e.V.Root, e.ConfigPath(), e.Cfg, e.ConfigFileSHA()
		if e.ConfigProblem != nil {
			st.Problem = ui.ErrorBody(e.ConfigProblem)
		}
		if st.Saves, err = e.ConfigSaves(); err != nil {
			return nil, err
		}
		if options, err = e.AdapterOptions(); err != nil {
			return nil, err
		}
		st.Lazy, st.Stop = lazyCockpit(e), e.State.Stop
		st.LazyGaps, st.LazyHeld, st.LazyKept = ui.LazyGaps(e.Cfg), e.LazyHeldOff(), e.LazyKept()
		on, off := e.Cfg.WithLazy(), e.LazyOffConfig()
		st.LazyOn, st.LazyOff = &on, &off
		st.Remotes = append(st.Remotes, e.UntrustedRemotes()...)
	} else {
		root, gerr := gitx.TopLevel(b.env.Cwd)
		if gerr != nil || root == "" {
			root = b.env.Cwd
		}
		st.Root, st.Config = root, config.Defaults()
		st.ConfigPath = filepath.Join(root, brand.VaultDir, "config.yaml")
	}
	det := detect.Detect(st.Root)
	st.Detected, st.DetectedProfiles = det.Gates, detect.Profiles(det.Gates)
	for _, name := range adapter.ToolNames() {
		spec, _ := adapter.LookupTool(name)
		with, installed := options[name]
		a := uiAdapter{Name: name, Summary: ui.T{EN: spec.Summary, AR: ui.ToolText[name]}, Installed: installed, With: with, Options: []uiOption{}}
		if installed && spec.ChatRow() != "—" {
			a.ChatHow = ui.ChatHow[name]
			if a.Chat = spec.ChatOption == "" || slices.Contains(with, spec.ChatOption) && (name != adapter.ToolOpenCode || e.OpenCodePluginWritten()); !a.Chat {
				a.ChatNeeds, a.ChatGone = spec.ChatOption, slices.Contains(with, spec.ChatOption)
			}
		}
		if a.With == nil {
			a.With = []string{}
		}
		names := make([]string, 0, len(spec.Options))
		for o := range spec.Options {
			names = append(names, o)
		}
		sort.Strings(names)
		for _, o := range names {
			a.Options = append(a.Options, uiOption{Name: o, Summary: ui.T{EN: spec.Options[o], AR: ui.ToolText[name+":"+o]}})
		}
		st.Adapters = append(st.Adapters, a)
	}
	return st, nil
}

func (b *uiBackend) baseOK(e *engine.Engine, base string) error {
	if base != "" && base != e.ConfigFileSHA() {
		return core.M("AR-E1202")
	}
	return nil
}

func previewCheck(p *engine.ConfigPreview, what string) *ui.Check {
	return &ui.Check{Changes: p.Changes, Weakens: p.Weakens, Summary: what + " (" + core.Count(len(p.Changes), "setting") + ")"}
}

func knownTool(name string) error {
	if _, ok := adapter.LookupTool(name); !ok {
		return core.M("AR-E1205", "{what}", name, "{why}", "the agent tools are: "+strings.Join(adapter.ToolNames(), ", "))
	}
	return nil
}

func (b *uiBackend) Check(a ui.Action) (*ui.Check, error) {
	switch a.Kind {
	case ui.ActInit:
		return &ui.Check{Changes: []any{}, Weakens: []string{}, Summary: "set AgentReady up in this project"}, nil
	case ui.ActInstall:
		if err := knownTool(a.Tool); err != nil {
			return nil, err
		}
		c := &ui.Check{Changes: []any{}, Weakens: []string{}, Summary: "install the adapter of " + a.Tool}
		if e, found, err := b.open(); err != nil {
			return nil, err
		} else if found {
			dropped, err := e.AdapterOptionsDropped([]string{a.Tool}, uiWith(a.With))
			if err != nil {
				return nil, err
			}
			for _, d := range dropped {
				c.Weakens = append(c.Weakens, "the optional part "+d+" of the adapter is turned off: its files leave the project, and the tool stops getting the protections they gave it")
			}
		}
		return c, nil
	case ui.ActRemove:
		return &ui.Check{Changes: []any{}, Summary: "remove the adapter of " + a.Tool,
				Weakens: []string{"the adapter of " + a.Tool + " is removed: its files and marker blocks leave the project, and the tool stops getting the protections the adapter gave it"}},
			knownTool(a.Tool)
	}
	e, err := b.openFound()
	if err != nil {
		return nil, err
	}
	switch a.Kind {
	case ui.ActSave:
		if err := b.baseOK(e, a.BaseSHA); err != nil {
			return nil, err
		}
		p, err := e.PreviewConfig(*a.Config)
		if err != nil {
			return nil, err
		}
		return previewCheck(p, "save the settings"), nil
	case ui.ActUndo:
		p, err := e.PreviewConfigUndo(a.Seq)
		if err != nil {
			return nil, err
		}
		return previewCheck(p, "put back the settings from before entry "+fmt.Sprint(a.Seq)), nil
	}
	return nil, core.M("AR-E1205", "{what}", a.Kind, "{why}", "the page asks for save, undo, init, install or remove")
}

const uiReason = "changed in the settings page of 'agentready ui'"

func (b *uiBackend) Apply(a ui.Action, person bool) (any, error) {
	if a.Kind == ui.ActInit {
		rep, err := engine.Init(b.env, engine.InitOptions{})
		if err != nil {
			return nil, err
		}
		b.done("AgentReady is set up in %s\n", rep.Root)
		return rep, nil
	}
	e, err := b.openFound()
	if err != nil {
		return nil, err
	}
	if err := e.Stopped(); err != nil {
		return nil, err
	}
	switch a.Kind {
	case ui.ActSave:
		if err := b.baseOK(e, a.BaseSHA); err != nil {
			return nil, err
		}
		res, err := e.SaveConfig(*a.Config, person, uiReason)
		if err != nil {
			return res, err
		}
		if res.Saved {
			b.done("Saved %s: %s.\n", e.ConfigPath(), core.Count(len(res.Changes), "setting")+" changed")
		}
		return res, nil
	case ui.ActUndo:
		res, err := e.ConfigUndo(a.Seq, person, uiReason, "confirmed by a person at the terminal of agentready ui")
		if err != nil {
			return res, err
		}
		b.done("Put back the settings from before entry %d.\n", a.Seq)
		return res, nil
	case ui.ActInstall:
		if err := knownTool(a.Tool); err != nil {
			return nil, err
		}
		e.Human = person // turning off an optional part needs the code typed in the terminal (Check lists it)
		chs, err := e.AdapterInstall([]string{a.Tool}, uiWith(a.With))
		if err != nil {
			return nil, err
		}
		b.done("Installed the adapter of %s.\n", a.Tool)
		return adapterResult(chs), nil
	case ui.ActRemove:
		if err := knownTool(a.Tool); err != nil {
			return nil, err
		}
		if !person {
			return nil, core.M("AR-E1201", "{changes}", "the adapter of "+a.Tool+" is removed")
		}
		e.Human = true
		chs, err := e.AdapterRemove([]string{a.Tool})
		if err != nil {
			return nil, err
		}
		b.done("Removed the adapter of %s.\n", a.Tool)
		return adapterResult(chs), nil
	}
	return nil, core.M("AR-E1205", "{what}", a.Kind, "{why}", "the page asks for save, undo, init, install or remove")
}

// uiWith is the page's choice of optional parts: the page always sends the whole list, so none is an empty list.
func uiWith(with []string) []string {
	if with == nil {
		return []string{}
	}
	return with
}

func (b *uiBackend) done(format string, a ...any) {
	b.out.Lock()
	b.applied++
	b.out.Unlock()
	b.say(format, a...)
}
