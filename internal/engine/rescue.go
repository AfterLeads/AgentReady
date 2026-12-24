package engine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/afterleads/agentready/internal/eventlog"
	"github.com/afterleads/agentready/internal/platform"
)

// RescueAfter is how many runs of one Lazy mode step may change nothing before the run asks the person to help,
// across driver runs: the agent is stuck, and running it again would only spend time and money.
const RescueAfter = 3

// attemptsFile counts the runs of each step that changed nothing, outside the worklog: a run that changes nothing
// leaves no event, so the count cannot live there. It is in the vault's untracked cache, which only the engine
// writes, so that an agent cannot reset the count that hands its step to the person.
const attemptsFile = "state/cache/lazy-attempts.json"

// tailMax caps the end of the tool's output kept for the diagnosis.
const tailMax = 2000

// Attempt is what the runs of one step that changed nothing left behind.
type Attempt struct {
	Count    int    `json:"count"`
	Exit     int    `json:"exit"`
	TimedOut bool   `json:"timed_out,omitempty"`
	Tail     string `json:"tail,omitempty"` // the end of the tool's last output
	At       string `json:"at"`
}

// LazyKey names a step for counting and for the person's hint.
func LazyKey(st *LazyStep) string { return st.Who + " | " + st.What + " | " + st.Command }

func (e *Engine) lazyAttempts() map[string]*Attempt {
	m := map[string]*Attempt{}
	if b, err := os.ReadFile(e.V.Path(filepath.FromSlash(attemptsFile))); err == nil {
		_ = json.Unmarshal(b, &m)
	}
	return m
}

func (e *Engine) writeAttempts(m map[string]*Attempt) {
	if b, err := json.Marshal(m); err == nil {
		_ = platform.MkdirAll(filepath.Dir(e.V.Path(filepath.FromSlash(attemptsFile))))
		_ = platform.WriteFile(e.V.Path(filepath.FromSlash(attemptsFile)), b, 0o644)
	}
}

// RecordLazyAttempt records one run of a step by the driver. A run that moved the worklog clears the step's count;
// one that changed nothing adds to it, with the exit and the end of the output for the diagnosis.
func (e *Engine) RecordLazyAttempt(st *LazyStep, progressed bool, exit int, timedOut bool, output string) {
	m := e.lazyAttempts()
	k := LazyKey(st)
	if progressed {
		if _, ok := m[k]; !ok {
			return
		}
		delete(m, k)
		e.writeAttempts(m)
		return
	}
	a := m[k]
	if a == nil {
		a = &Attempt{}
		m[k] = a
	}
	a.Count++
	a.Exit, a.TimedOut, a.Tail, a.At = exit, timedOut, tail(output), e.Now().UTC().Format("2006-01-02T15:04:05Z")
	e.writeAttempts(m)
}

func tail(s string) string {
	s = strings.TrimSpace(s)
	if len(s) <= tailMax {
		return s
	}
	s = s[len(s)-tailMax:]
	for len(s) > 0 && !utf8.RuneStart(s[0]) {
		s = s[1:]
	}
	return "…" + s
}

// Rescue is the diagnosis of a step the agent could not get past: the step, what its runs left behind, what the
// evidence says is still missing, and the person's hint if they gave one.
type Rescue struct {
	Step    *LazyStep `json:"step"`
	Key     string    `json:"key"`
	Attempt *Attempt  `json:"attempt,omitempty"`
	Missing []string  `json:"missing"`
	Hint    string    `json:"hint,omitempty"`
}

// LazyRescue diagnoses the step the run is stuck on; nil when no step is stuck. It reads only.
func (e *Engine) LazyRescue(planID string) (*Rescue, error) {
	st, err := e.lazyNext(planID)
	if err != nil || !agentStep(st.Who) {
		return nil, err
	}
	k := LazyKey(st)
	a := e.lazyAttempts()[k]
	if a == nil || a.Count < RescueAfter {
		return nil, nil
	}
	r := &Rescue{Step: st, Key: k, Attempt: a, Missing: []string{}}
	if st.Feature != "" {
		if v, err := e.FeatureStatus(st.Feature); err == nil {
			for _, p := range v.Prerequisites {
				if !p.Pass {
					r.Missing = append(r.Missing, p.ID+" "+p.Text+": "+strings.Join(p.Detail, "; "))
				}
			}
			if l := v.Lazy; l != nil {
				r.Missing = append(r.Missing, l.Why...)
			}
		}
	}
	if h := e.State.LazyRescue; h != nil && h.Step == k {
		r.Hint = h.Hint
	}
	return r, nil
}

// LazyRescueHint records the person's hint for the stuck step and gives the agent fresh tries: the next prompt for
// that step carries the hint. The caller has proved the human channel.
func (e *Engine) LazyRescueHint(r *Rescue, hint, channel string) error {
	err := e.Mutate("lazy rescue", func(t *Tx) error {
		if err := t.Emit(eventlog.Event{Type: "lazy.rescued", Data: map[string]any{"step": r.Key, "hint": hint, "channel": channel}}); err != nil {
			return err
		}
		t.Commit("lazy rescue: a hint for " + r.Step.What)
		return nil
	})
	if err != nil {
		return err
	}
	m := e.lazyAttempts()
	delete(m, r.Key)
	e.writeAttempts(m)
	return nil
}
