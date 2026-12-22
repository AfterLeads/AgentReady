package engine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/afterleads/agentready/internal/agenthook"
	"github.com/afterleads/agentready/internal/guard"
	"github.com/afterleads/agentready/internal/memory/secrets"
	"github.com/afterleads/agentready/internal/platform"
	"github.com/afterleads/agentready/internal/verify"
)

// stopRoundsFile keeps, per agent session, how many end-of-turn feedback rounds ran in a row and the last feedback
// (vault tmp/, not versioned).
const stopRoundsFile = "tmp/stop-rounds.json"

// stopLogLines and stopFeedbackLimit bound what one failing gate adds to the feedback.
const (
	stopLogLines      = 30
	stopFeedbackLimit = 6000
)

type stopRound struct {
	N    int    `json:"n"`
	Last string `json:"last"`
}

// stopKey names an agent session for the round count: the tool's own session, else the engine's.
func (e *Engine) stopKey(ev *agenthook.Event) string {
	if ev.Session != "" {
		return ev.Tool + ":" + ev.Session
	}
	if id := e.SessionID(); id != "" {
		return id
	}
	return ev.Tool
}

func (e *Engine) stopRounds() map[string]stopRound {
	m := map[string]stopRound{}
	if b, err := os.ReadFile(e.V.Path(filepath.FromSlash(stopRoundsFile))); err == nil {
		_ = json.Unmarshal(b, &m)
	}
	return m
}

func (e *Engine) saveStopRounds(m map[string]stopRound) {
	b, err := json.Marshal(m)
	if err != nil {
		return
	}
	_ = platform.MkdirAll(e.V.Path("tmp"))
	_ = platform.WriteFile(e.V.Path(filepath.FromSlash(stopRoundsFile)), b, 0o644)
}

// resetStopRounds starts the count again: the user wrote.
func (e *Engine) resetStopRounds(ev *agenthook.Event) {
	if e.DryRun || len(e.Cfg.GateProfiles.Stop) == 0 {
		return
	}
	m := e.stopRounds()
	if _, ok := m[e.stopKey(ev)]; ok {
		delete(m, e.stopKey(ev))
		e.saveStopRounds(m)
	}
}

// stopFeedback runs the stop gates when the agent ends its turn and answers what to send back to it: the failures,
// or "" when the gates pass, none are set, or the agent already had limits.stop_rounds rounds in a row or made no
// progress since the last one (the same failures again). It records no verification run: a stop gate gives
// feedback and decides nothing.
func (e *Engine) stopFeedback(ev *agenthook.Event) string {
	if e.DryRun || len(e.Cfg.GateProfiles.Stop) == 0 {
		return ""
	}
	text := e.runStopGates(e.Cfg.GateProfiles.Stop)
	m, key := e.stopRounds(), e.stopKey(ev)
	if text == "" {
		if _, ok := m[key]; ok {
			delete(m, key)
			e.saveStopRounds(m)
		}
		return ""
	}
	r := m[key]
	if r.N >= e.Cfg.Limits.StopRounds || r.Last == text {
		return "" // no progress, or enough rounds: the person takes it from here
	}
	m[key] = stopRound{N: r.N + 1, Last: text}
	e.saveStopRounds(m)
	return text
}

// runStopGates runs the named gates in the working tree as it is and describes the ones that fail.
func (e *Engine) runStopGates(ids []string) string {
	byID := map[string]int{}
	for i, g := range e.Cfg.Gates {
		byID[g.ID] = i
	}
	reportDir := e.V.Path("tmp", "stop-reports")
	_ = platform.MkdirAll(reportDir)
	rec := &VerifyRecord{ID: "stop", Dir: "tmp/stop-reports"}
	var fails []string
	for _, id := range ids {
		i, ok := byID[id]
		if !ok {
			continue
		}
		g := e.Cfg.Gates[i]
		g.Isolated = false // the point is the agent's uncommitted work
		res, out := e.runGate(g, rec, reportDir, e.criterionPattern())
		if res.Result == verify.Pass {
			continue
		}
		f := "- " + id + " (" + res.Command + "): " + res.Summary
		if tail := logTail(secrets.Redact(string(out)), stopLogLines); tail != "" {
			f += "\n" + tail
		}
		fails = append(fails, f)
	}
	if len(fails) == 0 {
		return ""
	}
	text := "AgentReady: these checks fail at the end of your turn. Fix them, then finish your turn:\n" + strings.Join(fails, "\n")
	if len(text) > stopFeedbackLimit {
		text = text[:stopFeedbackLimit] + "\n… (cut; run the gates with 'agentready verify' for the whole output)"
	}
	return text
}

// logTail keeps the last n non-empty lines of a log, indented.
func logTail(s string, n int) string {
	lines := strings.Split(strings.ReplaceAll(strings.TrimSpace(s), "\r\n", "\n"), "\n")
	var keep []string
	for i := len(lines) - 1; i >= 0 && len(keep) < n; i-- {
		if l := strings.TrimRight(lines[i], " \t"); l != "" {
			keep = append([]string{"    " + capText(l, 300)}, keep...)
		}
	}
	return strings.Join(keep, "\n")
}

// managedFile finds the adapter file a tool's event names: a path relative to the project or absolute.
func (e *Engine) managedFile(file string) (string, AdapterFile, bool) {
	if file == "" {
		return "", AdapterFile{}, false
	}
	rel := filepath.ToSlash(file)
	if filepath.IsAbs(file) {
		r, err := filepath.Rel(platform.Canonical(e.V.Root), platform.Canonical(file))
		if err != nil || strings.HasPrefix(r, "..") {
			return "", AdapterFile{}, false
		}
		rel = filepath.ToSlash(r)
	}
	rel = strings.TrimPrefix(rel, "./")
	m, err := e.adapterManifest()
	if err != nil {
		return "", AdapterFile{}, false
	}
	for _, tool := range sortedKeys(m.Tools) {
		for _, f := range m.Tools[tool].Files {
			if strings.EqualFold(f.Path, rel) {
				return tool, f, true
			}
		}
	}
	return "", AdapterFile{}, false
}

// configChange blocks a change to a tool's settings file during a session when it removes or alters what an
// adapter installed there (its hooks, permission rules or environment). Other changes pass.
func (e *Engine) configChange(ev *agenthook.Event) *guard.Decision {
	tool, f, ok := e.managedFile(ev.File)
	if !ok || e.fileState(f) == "ok" {
		return nil
	}
	return &guard.Decision{Decision: guard.Deny, Rule: "GR-ADAPTER-01", Category: "adapter-drift",
		Reason: "the change to " + f.Path + " removes or alters the hooks and rules AgentReady installed there",
		Alternative: "undo the change; 'agentready adapter update " + tool + "' restores them and 'agentready adapter remove " + tool +
			"' takes them out"}
}

// instructionsWarning is a line for the person when a tool loads an instruction file whose AgentReady part is
// missing or changed.
func (e *Engine) instructionsWarning(ev *agenthook.Event) string {
	tool, f, ok := e.managedFile(ev.File)
	if !ok {
		return ""
	}
	if st := e.fileState(f); st != "ok" {
		return "AgentReady: " + f.Path + " no longer holds the AgentReady instructions as installed (" + st +
			"); run 'agentready adapter update " + tool + "'"
	}
	return ""
}
