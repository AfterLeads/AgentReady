// Package agenthook is the agent-hook contract: one entry point, `agentready hook agent --tool T --event E`,
// reads a tool's hook payload, normalises it, lets the engine decide and answers in the tool's own format. The
// package only translates; the engine decides. A payload that cannot be read is answered with a denial for pre-tool
// and with nothing for the other events.
package agenthook

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/afterleads/agentready/internal/guard"
)

// Normalised events.
const (
	PreTool      = "pre-tool"
	UserPrompt   = "user-prompt"
	SessionStart = "session-start"
	PostTool     = "post-tool"
	Stop         = "stop"
	PreCompact   = "pre-compact"
	SessionEnd   = "session-end"
	// ConfigChange is a change to one of the tool's settings files during a session; the engine blocks it when it
	// removes protection AgentReady installed.
	ConfigChange = "config-change"
	// InstructionsLoaded is the tool loading an instruction file; the engine warns when AgentReady's part of it is
	// missing or changed.
	InstructionsLoaded = "instructions-loaded"
)

// Events lists every normalised event, in the order docs/adapters.md documents them.
var Events = []string{PreTool, UserPrompt, SessionStart, PostTool, Stop, PreCompact, SessionEnd, ConfigChange, InstructionsLoaded}

// KnownEvent reports whether e is a normalised event.
func KnownEvent(e string) bool {
	for _, x := range Events {
		if x == e {
			return true
		}
	}
	return false
}

// Event is a hook call in the normalised form.
type Event struct {
	Tool    string      `json:"tool"`
	Event   string      `json:"event"`
	Native  string      `json:"native,omitempty"` // the tool's own event name, when the payload carries it
	Session string      `json:"session,omitempty"`
	Agent   guard.Agent `json:"agent"`
	Cwd     string      `json:"cwd,omitempty"`
	Call    *guard.Call `json:"call,omitempty"`
	Prompt  *string     `json:"prompt"`
	// Command is true when the tool says that the person ran the prompt as one of the tool's own commands, rather than
	// sent it as text.
	Command bool `json:"command,omitempty"`
	// NotPerson says why a prompt may not come from a person: a subagent's prompt, a tool started without one, or a tool
	// that an agent started. Such a prompt decides nothing.
	NotPerson string `json:"not_person,omitempty"`
	Source    string `json:"source,omitempty"` // session-start: startup, resume, clear, compact; config-change: which settings
	// File is the file a config-change or instructions-loaded event names, as the tool gives it.
	File string `json:"file,omitempty"`
	// Exit is the exit code a post-tool event reports for a shell command, when the tool gives one.
	Exit *int `json:"exit,omitempty"`
	// Usage is the token usage a stop or session-end event reports, when the tool gives it.
	Usage *Usage `json:"usage,omitempty"`
}

// Usage is token usage as a tool reports it.
type Usage struct {
	InputTokens  int `json:"input_tokens"`
	OutputTokens int `json:"output_tokens"`
}

// usageOf reads a "usage" object with input_tokens and output_tokens; nil when the payload has none.
func usageOf(m map[string]any) *Usage {
	u := sub(m, "usage")
	if u == nil {
		return nil
	}
	in, out := intOf(u, "input_tokens"), intOf(u, "output_tokens")
	if (in == nil || *in < 0) && (out == nil || *out < 0) {
		return nil
	}
	r := &Usage{}
	if in != nil && *in > 0 {
		r.InputTokens = *in
	}
	if out != nil && *out > 0 {
		r.OutputTokens = *out
	}
	if r.InputTokens+r.OutputTokens == 0 {
		return nil
	}
	return r
}

// Output is what the engine answers.
type Output struct {
	Decision *guard.Decision // pre-tool, and config-change when the change is blocked
	Context  string          // text for the agent (orientation, a note on a recorded approval, a scope warning)
	// Answer is what AgentReady says to the person about a chat command (user-prompt). With Context the message goes on
	// to the agent, which carries on from the note; without it the command is settled and the agent is not asked.
	Answer string
	// Feedback is what a stop event sends back to the agent so that it carries on: the failures of the stop gates.
	// Empty lets the agent stop.
	Feedback string
	// Warning is a line for the person (instructions-loaded).
	Warning string
}

// Reply is what the hook process writes and how it exits.
type Reply struct {
	Stdout []byte
	Stderr string
	Exit   int
}

// Translator turns one tool's payloads into events and the engine's answers into the tool's format.
type Translator interface {
	// Parse reads a payload for a normalised event.
	Parse(event string, payload []byte) (*Event, error)
	// Render answers an event.
	Render(ev *Event, out Output) Reply
	// Fail answers an event the engine could not decide: deny for pre-tool, nothing for the others.
	Fail(event, reason string) Reply
}

var translators = map[string]Translator{}

func register(tool string, t Translator) { translators[tool] = t }

// Lookup returns the translator of a tool.
func Lookup(tool string) (Translator, bool) {
	t, ok := translators[tool]
	return t, ok
}

// Tools lists the tools with a translator, sorted.
func Tools() []string {
	out := make([]string, 0, len(translators))
	for t := range translators {
		out = append(out, t)
	}
	sort.Strings(out)
	return out
}

// Text is the one line an agent reads for a decision: the reason, the rule and the way forward.
func Text(d *guard.Decision) string {
	if d == nil {
		return ""
	}
	return "AgentReady: " + d.Text()
}

// failDecision is the denial a failed hook gives.
func failDecision(reason string) *guard.Decision {
	return &guard.Decision{Decision: guard.Deny, Rule: "GR-FAIL-HOOK", Category: "fail-closed",
		Reason:      "the hook could not decide (" + reason + "), so the call is denied",
		Alternative: "run 'agentready doctor'; a human can check the adapter with 'agentready adapter status'"}
}

// object decodes a payload into a map, keeping numbers as json.Number.
func object(payload []byte) (map[string]any, error) {
	dec := json.NewDecoder(strings.NewReader(string(payload)))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("the payload is not a JSON object: %w", err)
	}
	if m == nil {
		return nil, fmt.Errorf("the payload is empty")
	}
	return m, nil
}

func str(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	if s, ok := m[key].(string); ok {
		return s
	}
	return ""
}

func sub(m map[string]any, key string) map[string]any {
	if m == nil {
		return nil
	}
	switch v := m[key].(type) {
	case map[string]any:
		return v
	case string:
		// Some tools send nested input as a JSON string.
		if o, err := object([]byte(v)); err == nil {
			return o
		}
	}
	return nil
}

func intOf(m map[string]any, key string) *int {
	if m == nil {
		return nil
	}
	if n, ok := m[key].(json.Number); ok {
		if i, err := n.Int64(); err == nil {
			v := int(i)
			return &v
		}
	}
	return nil
}

func firstStr(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if s := str(m, k); s != "" {
			return s
		}
	}
	return ""
}

func mustJSON(v any) []byte {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false) // reasons name commands such as "<path>"; keep them readable
	if err := enc.Encode(v); err != nil {
		panic("agenthook: " + err.Error()) // invariant: only structs of strings and plain maps are marshalled here
	}
	return buf.Bytes()
}

func checkEvent(event string) error {
	if !KnownEvent(event) {
		return fmt.Errorf("unknown event %q (one of %s)", event, strings.Join(Events, ", "))
	}
	return nil
}
