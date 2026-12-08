package cli

import (
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/AfterLeads/AgentReady/internal/brand"
	"github.com/AfterLeads/AgentReady/internal/core"
	"github.com/AfterLeads/AgentReady/internal/session"
	"github.com/AfterLeads/AgentReady/internal/state"
)

// orientation is what a session is told first (07 §5): where it is and what to read next.
type orientation struct {
	Profile string   `json:"profile"`
	Vault   string   `json:"vault"`
	Read    []string `json:"read"`
	Next    []string `json:"next"`
}

// startData is what session start reports: the session and its orientation.
type startData struct {
	Session     state.Session `json:"session"`
	Orientation orientation   `json:"orientation"`
}

// sessionData is what session end and session show report: one session.
type sessionData struct {
	Session state.Session `json:"session"`
}

// sessionsData is what session list reports.
type sessionsData struct {
	Sessions []state.Session `json:"sessions"`
}

// rolesText names the roles as a sentence, for a refusal.
func rolesText() string {
	return strings.Join(session.Roles[:len(session.Roles)-1], ", ") + " or " + session.Roles[len(session.Roles)-1]
}

// sessionCommands are the session lifecycle (04 §2, 04 §3.2): the group and its four commands.
var sessionCommands = []*Command{
	{
		Path:    []string{"session"},
		Purpose: "The sessions: who works in which worktree.",
		Help:    "A session is one agent at work in one worktree, with one tool. It starts before the work and ends after it, and everything the engine records in between names it. A worktree has one live session at a time.",
		Examples: []Example{
			{Args: "session start --tool opencode --model gpt-5 --role implementer", What: "start working in this worktree"},
			{Args: "session list", What: "every session of this project, the latest first"},
		},
	},
	{
		Path:          []string{"session", "start"},
		Purpose:       "Start a session in this worktree and say where things are.",
		Help:          "Name the tool, the model and the role you work with. The command prints where the records of this project lie and what to read first. It refuses with exit 7 while another session is live in this worktree.",
		StateChanging: true,
		Flags: func(s *FlagSet) {
			s.String("tool", "the agent tool at work, such as opencode")
			s.String("model", "the model at work")
			s.String("role", "implementer, reviewer or explorer")
		},
		Examples: []Example{
			{Args: "session start --tool opencode --model gpt-5 --role implementer", What: "an implementer starts"},
			{Args: "session start --tool claude --model sonnet --role reviewer --json", What: "a reviewer starts, and the answer is the JSON envelope"},
		},
		Data: startData{},
		Run:  startSession,
	},
	{
		Path:          []string{"session", "end"},
		Purpose:       "End the live session of this worktree.",
		Help:          "It ends the session that is live in this worktree, or the one named with --session, and records when and with what note. An agent runs it when its work is done.",
		StateChanging: true,
		Flags:         func(s *FlagSet) { s.String("note", "what the session accomplished, in one line") },
		Examples: []Example{
			{Args: `session end --note "the fix is committed"`, What: "end the session with a note"},
			{Args: "session end --session AR-SES-0007", What: "end one named session"},
		},
		Data: sessionData{},
		Run:  endSession,
	},
	{
		Path:    []string{"session", "list"},
		Purpose: "List the sessions of this project, the latest first.",
		Help:    "Every session the worklog of this project holds, with its role, its tool, its model, its worktree, and whether it is live or ended.",
		Examples: []Example{
			{Args: "session list", What: "every session on one line each"},
			{Args: "session list --json", What: "the same for a script"},
		},
		Data: sessionsData{},
		Run:  listSessions,
	},
	{
		Path:    []string{"session", "show"},
		Purpose: "Show one session.",
		Help:    "All the engine recorded of one session: with what it started, where, and how it ended.",
		Examples: []Example{
			{Args: "session show AR-SES-0007", What: "one session in full"},
			{Args: "session show AR-SES-0007 --json", What: "the same for a script"},
		},
		Data: sessionData{},
		Run:  showSession,
	},
}

// startSession is session start (04 §3.2): tool, model and role are required, and the session
// opens in the main worktree. The command opens a session of its own: an explicit --session flag
// is refused, while an ambient AGENTREADY_SESSION environment variable is ignored.
func startSession(ctx *Context) error {
	if ctx.sessionFlag {
		return core.Fail(core.ExitUsage, codeInvalidArgument, "start a session",
			"session start opens a session of its own, and --session names one", map[string]any{"help": ctx.call.usage + " --help"})
	}
	ctx.Session = ""
	if err := ctx.NoArguments(); err != nil {
		return err
	}
	given := map[string]string{}
	var missing []string
	for _, name := range []string{"tool", "model", "role"} {
		if value, ok := ctx.Str(name); ok && strings.TrimSpace(value) != "" {
			given[name] = strings.TrimSpace(value)
		} else {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return core.Fail(core.ExitUsage, codeMissingInput, "start a session",
			ctx.call.usage+" needs --"+strings.Join(missing, " and --"), map[string]any{"help": ctx.call.usage + " --help"})
	}
	if !session.ValidRole(given["role"]) {
		return core.Fail(core.ExitUsage, codeInvalidArgument, "start a session",
			"the role must be "+rolesText()+", not "+strconv.Quote(given["role"]), map[string]any{"help": ctx.call.usage + " --help"})
	}
	v, err := ctx.open()
	if err != nil {
		return err
	}
	s, err := session.Start(v.sessions, session.MainWorktree, given["tool"], given["model"], given["role"])
	if err != nil {
		return err
	}
	ctx.Changed(s.ID)
	data := startData{Session: s, Orientation: orientation{
		Profile: v.cfg.Profile, Vault: v.dir,
		Read: []string{brand.VaultDir() + "/AGENTREADY.md"}, Next: []string{brand.Binary() + " status"},
	}}
	return ctx.Output(data, func(w io.Writer) error {
		if ctx.Quiet {
			_, err := fmt.Fprintln(w, s.ID)
			return err
		}
		_, err := fmt.Fprintf(w, "%s · profile %s\nSession : %s · %s · %s · %s · in %s · started %s\nVault   : %s\nNext    : %s\nRead    : %s\n",
			brand.DisplayName(), data.Orientation.Profile, s.ID, s.Role, s.Tool, s.Model, s.Worktree, s.Started,
			v.dir, data.Orientation.Next[0], data.Orientation.Read[0])
		return err
	})
}

// endSession is session end: the live session of the worktree, or the one --session names.
func endSession(ctx *Context) error {
	if err := ctx.NoArguments(); err != nil {
		return err
	}
	note, _ := ctx.Str("note")
	v, err := ctx.open()
	if err != nil {
		return err
	}
	s, changed, err := session.End(v.sessions, session.MainWorktree, ctx.Session, note)
	if err != nil {
		return err
	}
	if changed {
		ctx.Changed(s.ID)
	}
	return ctx.Output(sessionData{Session: s}, func(w io.Writer) error {
		if ctx.Quiet {
			_, err := fmt.Fprintln(w, s.ID)
			return err
		}
		line := fmt.Sprintf("Session %s ended at %s (started %s)", s.ID, s.Ended, s.Started)
		if s.Note != "" {
			line += " · note: " + s.Note
		}
		_, err := fmt.Fprintln(w, line)
		return err
	})
}

// listSessions is session list.
func listSessions(ctx *Context) error {
	if err := ctx.NoArguments(); err != nil {
		return err
	}
	v, err := ctx.open()
	if err != nil {
		return err
	}
	all, err := session.List(v.sessions)
	if err != nil {
		return err
	}
	return ctx.Output(sessionsData{Sessions: all}, func(w io.Writer) error {
		for _, s := range all {
			if ctx.Quiet {
				if _, err := fmt.Fprintln(w, s.ID); err != nil {
					return err
				}
				continue
			}
			line := fmt.Sprintf("%s  live     %s · %s · %s · in %s · started %s", s.ID, s.Role, s.Tool, s.Model, s.Worktree, s.Started)
			if s.Ended != "" {
				line = fmt.Sprintf("%s  ended    %s · %s · %s · in %s · started %s · ended %s", s.ID, s.Role, s.Tool, s.Model, s.Worktree, s.Started, s.Ended)
			}
			if s.Note != "" {
				line += " · note: " + s.Note
			}
			if _, err := fmt.Fprintln(w, line); err != nil {
				return err
			}
		}
		return nil
	})
}

// showSession is session show.
func showSession(ctx *Context) error {
	id, err := ctx.OneArgument("session")
	if err != nil {
		return err
	}
	v, err := ctx.open()
	if err != nil {
		return err
	}
	s, err := session.Show(v.sessions, id)
	if err != nil {
		return err
	}
	return ctx.Output(sessionData{Session: s}, func(w io.Writer) error {
		if ctx.Quiet {
			_, err := fmt.Fprintln(w, s.ID)
			return err
		}
		ended := "live"
		if s.Ended != "" {
			ended = "ended at " + s.Ended
		}
		_, err := fmt.Fprintf(w, "session  : %s\ntool     : %s\nmodel    : %s\nrole     : %s\nhost     : %s\nworktree : %s\nstarted  : %s\nstate    : %s\n",
			s.ID, s.Tool, s.Model, s.Role, s.Host, s.Worktree, s.Started, ended)
		if err == nil && s.Note != "" {
			_, err = fmt.Fprintf(w, "note     : %s\n", s.Note)
		}
		return err
	})
}
