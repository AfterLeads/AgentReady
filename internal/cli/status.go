package cli

import (
	"fmt"
	"io"
	"strings"

	"github.com/AfterLeads/AgentReady/internal/brand"
	"github.com/AfterLeads/AgentReady/internal/session"
	"github.com/AfterLeads/AgentReady/internal/state"
)

// pendingHuman counts the items waiting on the human owner (04 §2). Until the approval, question,
// escalation and request features arrive, each count is zero.
type pendingHuman struct {
	Approvals   int `json:"approvals"`
	Questions   int `json:"questions"`
	Escalations int `json:"escalations"`
	Requests    int `json:"requests"`
}

// total is the sum of all pending human items.
func (p pendingHuman) total() int {
	return p.Approvals + p.Questions + p.Escalations + p.Requests
}

// statusData is what status reports (04 §2): the vault and its effective profile, the
// initialisation recorded in the worklog, the live session of this worktree when one is running,
// the worklog length, pending human items and what to do next.
type statusData struct {
	Vault        string         `json:"vault"`
	Profile      string         `json:"profile"`
	Mode         string         `json:"mode,omitempty"`
	Branch       string         `json:"branch,omitempty"`
	Initialised  bool           `json:"initialised"`
	Session      *state.Session `json:"session"` // nil when no session is live in this worktree
	Events       int64          `json:"events"`
	PendingHuman pendingHuman   `json:"pending_human"`
	Next         []string       `json:"next"`
}

// statusCommand is status (04 §2): a read-only summary of the project's state, effective profile
// and pending human items.
var statusCommand = &Command{
	Path:    []string{"status"},
	Purpose: "Show the current state, pending human items and effective profile.",
	Help:    "Reads the vault, its configuration and the worklog snapshot without changing anything. Shows the effective profile, the initialisation recorded, the live session in this worktree if any, pending human items and the next command to run.",
	Examples: []Example{
		{Args: "status", What: "the current state of the project"},
		{Args: "status --json", What: "the current state in the JSON envelope, for a script"},
	},
	Data: statusData{},
	Run:  showStatus,
}

// showStatus reads the vault and renders its current state without taking a lock or making a
// commit.
func showStatus(ctx *Context) error {
	if err := ctx.NoArguments(); err != nil {
		return err
	}
	v, err := ctx.open()
	if err != nil {
		return err
	}
	snap, err := session.Snapshot(v.sessions)
	if err != nil {
		return err
	}
	made := state.Initialised(snap)
	var live *state.Session
	if id := state.ActiveSession(snap, session.MainWorktree); id != "" {
		if s, ok := state.Sessions(snap)[id]; ok {
			live = &s
		}
	}
	var next []string
	switch {
	case !made.Done:
		next = []string{brand.Binary() + " init"}
	case live == nil:
		next = []string{brand.Binary() + " session start --tool <tool> --model <model> --role implementer"}
	default:
		next = []string{brand.Binary() + " session end"}
	}
	data := statusData{
		Vault:       v.dir,
		Profile:     v.cfg.Profile,
		Mode:        made.Mode,
		Branch:      made.DefaultBranch,
		Initialised: made.Done,
		Session:     live,
		Events:      snap.LastSeq,
		Next:        next,
	}
	return ctx.Output(data, renderStatus(data, ctx))
}

// renderStatus formats status for a person. Quiet prints one concise summary line.
func renderStatus(data statusData, ctx *Context) func(io.Writer) error {
	return func(w io.Writer) error {
		sessionLabel := "none"
		if data.Session != nil {
			sessionLabel = data.Session.ID
		}
		if ctx.Quiet {
			_, err := fmt.Fprintf(w, "profile %s · session %s · pending %d\n", data.Profile, sessionLabel, data.PendingHuman.total())
			return err
		}
		projectLine := "not initialised"
		if data.Initialised {
			projectLine = fmt.Sprintf("%s · default branch %s", data.Mode, data.Branch)
		}
		sessionLine := "none"
		if data.Session != nil {
			s := data.Session
			sessionLine = fmt.Sprintf("%s · %s · %s · %s · in %s · started %s", s.ID, s.Role, s.Tool, s.Model, s.Worktree, s.Started)
		}
		eventWord := "events"
		if data.Events == 1 {
			eventWord = "event"
		}
		pendingLine := fmt.Sprintf("none (%d approvals, %d questions, %d escalations, %d requests)",
			data.PendingHuman.Approvals, data.PendingHuman.Questions, data.PendingHuman.Escalations, data.PendingHuman.Requests)
		if total := data.PendingHuman.total(); total > 0 {
			pendingLine = fmt.Sprintf("%d (%d approvals, %d questions, %d escalations, %d requests)",
				total, data.PendingHuman.Approvals, data.PendingHuman.Questions, data.PendingHuman.Escalations, data.PendingHuman.Requests)
		}
		_, err := fmt.Fprintf(w, "%s · status\nProfile : %s\nVault   : %s\nProject : %s\nSession : %s\nWorklog : %d %s\nPending : %s\nNext    : %s\n",
			brand.DisplayName(), data.Profile, data.Vault, projectLine, sessionLine, data.Events, eventWord, pendingLine, strings.Join(data.Next, " · "))
		return err
	}
}
