package engine

import (
	"strconv"
	"strings"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/eventlog"
	"github.com/afterleads/agentready/internal/lazy"
)

// ProductionAnswers are the six questions that pick the production bar, asked in plain words in the interview.
var ProductionAnswers = []string{"accounts", "personal_data", "payments", "public", "multi_tenant", "uploads"}

// BarRow is one item of the production bar and how it stands.
type BarRow struct {
	ID     string `json:"id"`
	Plain  string `json:"plain"`
	Check  string `json:"check"`
	Tier   string `json:"tier"`
	Status string `json:"status"` // open, met, waived
	Note   string `json:"note,omitempty"`
}

// ProductionView is the production bar of the project.
type ProductionView struct {
	Answered bool            `json:"answered"`
	Types    []string        `json:"types"`
	Data     map[string]bool `json:"data"`
	Items    []BarRow        `json:"items"`
	Open     int             `json:"open"`
}

// Production lists what a real product of this kind needs, whether or not the person asked for it: picked from the
// project's types and the interview's answers about what it handles. Each item is met by evidence, or waived by a
// person at their terminal.
func (e *Engine) Production() *ProductionView {
	v := &ProductionView{Types: []string{}, Data: map[string]bool{}, Items: []BarRow{}}
	seen := map[string]bool{}
	for _, p := range e.Cfg.Project.Projects {
		for _, t := range p.Types {
			if !seen[t] {
				seen[t] = true
				v.Types = append(v.Types, t)
			}
		}
	}
	pr := e.State.Production
	if pr != nil {
		v.Answered = pr.Answered
		for k, b := range pr.Data {
			v.Data[k] = b
		}
	}
	d := lazy.Data{Accounts: v.Data["accounts"], PersonalData: v.Data["personal_data"], Payments: v.Data["payments"],
		Public: v.Data["public"], MultiTenant: v.Data["multi_tenant"], Uploads: v.Data["uploads"]}
	for _, it := range lazy.ProductionBar(v.Types, d) {
		r := BarRow{ID: it.ID, Plain: it.Plain, Check: it.Check, Tier: it.Tier.String(), Status: "open"}
		if pr != nil {
			if w := pr.Waived[it.ID]; w != nil {
				r.Status, r.Note = "waived", w.Note
			} else if ev := pr.Evidence[it.ID]; ev != nil {
				r.Status, r.Note = "met", ev.Note
			}
		}
		if r.Status == "open" {
			v.Open++
		}
		v.Items = append(v.Items, r)
	}
	return v
}

func (e *Engine) barItem(id string) (*BarRow, error) {
	id = strings.ToUpper(strings.TrimSpace(id))
	v := e.Production()
	var ids []string
	for i := range v.Items {
		if v.Items[i].ID == id {
			return &v.Items[i], nil
		}
		ids = append(ids, v.Items[i].ID)
	}
	return nil, core.M("AR-E0005", "{value}", id, "{name}", "<item>", "{reason}", "not an item of this project's production bar",
		"{allowed}", strings.Join(ids, ", "))
}

// ProductionNarrowing lists the answers that turn an earlier yes into no. Each one takes items off the production
// bar, so only a person may give it: an agent could otherwise drop what a real product of this kind needs.
func (e *Engine) ProductionNarrowing(answers map[string]string) []string {
	pr := e.State.Production
	if pr == nil || !pr.Answered {
		return nil
	}
	var out []string
	for _, k := range ProductionAnswers {
		if pr.Data[k] && strings.EqualFold(answers[k], "no") {
			out = append(out, strings.ReplaceAll(k, "_", "-"))
		}
	}
	return out
}

// ProductionSetAnswers records what the product handles. Every answer is required, so that a missing one is never
// read as no.
func (e *Engine) ProductionSetAnswers(answers map[string]string) (*ProductionView, error) {
	data := map[string]any{}
	for _, k := range ProductionAnswers {
		switch strings.ToLower(answers[k]) {
		case "yes":
			data[k] = true
		case "no":
			data[k] = false
		default:
			return nil, core.M("AR-E0005", "{value}", answers[k], "{name}", "--"+strings.ReplaceAll(k, "_", "-"), "{reason}",
				"each answer is required, so that a missing one is never read as no", "{allowed}", "yes, no")
		}
	}
	err := e.Mutate("production answers", func(t *Tx) error {
		if err := t.Emit(eventlog.Event{Type: "production.answers", Data: data}); err != nil {
			return err
		}
		t.Commit("production answers recorded")
		return nil
	})
	if err != nil {
		return nil, err
	}
	return e.Production(), nil
}

// ProductionEvidence records what shows that an item of the bar is met. The note is shown to the person at the phase
// gate, beside the item, so a claim without a check behind it is visible.
func (e *Engine) ProductionEvidence(item, note string) (*ProductionView, error) {
	r, err := e.barItem(item)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(note) == "" {
		return nil, core.M("AR-E0002", "{arg}", "--note", "{cmd}", "production evidence")
	}
	if pre, err := e.matrixEvidence(r.ID); err != nil {
		return nil, err
	} else if pre != "" {
		note = pre + "; " + note
	}
	by := e.SessionID()
	if by == "" {
		by = "human"
	}
	err = e.Mutate("production evidence", func(t *Tx) error {
		if err := t.Emit(eventlog.Event{Type: "production.evidence", Data: map[string]any{"item": r.ID, "note": note, "by": by}}); err != nil {
			return err
		}
		t.Commit("production evidence for " + r.ID)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return e.Production(), nil
}

// ProductionWaive records a person's decision that an item does not apply. The caller has proved the human channel.
func (e *Engine) ProductionWaive(item, reason, channel string) (*ProductionView, error) {
	r, err := e.barItem(item)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(reason) == "" {
		return nil, core.M("AR-E0002", "{arg}", "--reason", "{cmd}", "production waive")
	}
	err = e.Mutate("production waive", func(t *Tx) error {
		if err := t.Emit(eventlog.Event{Type: "production.waived", Data: map[string]any{"item": r.ID, "reason": reason, "channel": channel}}); err != nil {
			return err
		}
		t.Commit("production bar: " + r.ID + " waived by a person")
		return nil
	})
	if err != nil {
		return nil, err
	}
	return e.Production(), nil
}

// productionLines are the lines the phase gate and the plan card show about the bar under Lazy mode.
func (e *Engine) productionLines() []string {
	v := e.Production()
	if !v.Answered {
		return []string{"production bar: the interview has not recorded what the product handles ('agentready production answers')"}
	}
	out := []string{"production bar: " + core.Count(len(v.Items), "item") + ", " + strconv.Itoa(v.Open) + " open" + " (agentready production bar)"}
	for _, r := range v.Items {
		line := r.ID + " " + r.Status + ": " + r.Plain
		if r.Note != "" {
			line += " (" + r.Note + ")"
		}
		out = append(out, line)
	}
	return out
}
