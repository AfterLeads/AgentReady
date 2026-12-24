package engine

import (
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/eventlog"
	"github.com/afterleads/agentready/internal/items"
	"github.com/afterleads/agentready/internal/lazy"
	"github.com/afterleads/agentready/internal/state"
)

// InterviewView is the coverage map of a plan's interview.
type InterviewView struct {
	Plan        string   `json:"plan"`
	Settled     int      `json:"settled"`
	Answered    int      `json:"answered"`
	Assumptions []string `json:"assumptions"`  // area: note, for the person to see on the plan card
	NotApplying []string `json:"not_applying"` // area: note, settled as n/a, for the person to see on the plan card
	// Carried lists the product areas this plan takes from an approved plan, where the person answered them or saw
	// the assumption: they describe the product, not one plan.
	Carried   []string          `json:"carried"`
	Gaps      []string          `json:"gaps"`
	Rounds    []int             `json:"rounds"`
	Questions []*state.Question `json:"questions"`
	Open      int               `json:"open_questions"`
	Done      bool              `json:"done"`
	Why       string            `json:"why,omitempty"` // why it is not done
}

// interviewFeatures are the features of a plan, the units the per-feature areas cover.
func interviewFeatures(s *items.Set, planID string) []string {
	var out []string
	for _, id := range sortedKeys(s.Features) {
		if s.Features[id].Plan == planID {
			out = append(out, id)
		}
	}
	return out
}

// Interview returns the coverage map of a plan's interview: every project area and every area of each feature,
// settled or open. There is no cap on questions: it is done when no area is open and the last full round of the
// question hunt, run after the last area was settled, found nothing new.
func (e *Engine) Interview(planID string) (*InterviewView, error) {
	s, err := e.LoadItems()
	if err != nil {
		return nil, err
	}
	p, err := e.findPlan(s, planID)
	if err != nil {
		return nil, err
	}
	return e.interviewOf(s, p.ID), nil
}

func (e *Engine) interviewOf(s *items.Set, planID string) *InterviewView {
	v := &InterviewView{Plan: planID, Assumptions: []string{}, NotApplying: []string{}, Carried: []string{}, Gaps: []string{}, Rounds: []int{},
		Questions: []*state.Question{}}
	iv := e.State.Interview[planID]
	c := lazy.Coverage{Project: map[lazy.Area]bool{}, Features: map[string]map[lazy.Area]bool{}}
	note := func(where string, a lazy.Area, by, n string) {
		v.Settled++
		switch by {
		case "answer":
			v.Answered++
		case "assumption":
			v.Assumptions = append(v.Assumptions, where+string(a)+": "+n)
		case "n/a":
			v.NotApplying = append(v.NotApplying, where+string(a)+": "+n)
		}
	}
	if iv != nil {
		v.Rounds = append(v.Rounds, iv.Rounds...)
		c.Rounds = iv.Rounds
	}
	for _, a := range lazy.ProjectAreas {
		if iv != nil && iv.Project[string(a)] != nil {
			c.Project[a] = true
			note("", a, iv.Project[string(a)].By, iv.Project[string(a)].Note)
		} else if from, st := e.carriedArea(planID, string(a)); st != nil {
			c.Project[a] = true
			v.Carried = append(v.Carried, string(a)+" (from "+from+")")
			v.Settled++ // the person saw it in that plan; the card lists it as carried, not as a new assumption
			if st.By == "answer" {
				v.Answered++
			}
		}
	}
	for _, f := range interviewFeatures(s, planID) {
		c.Features[f] = map[lazy.Area]bool{}
		for _, a := range lazy.FeatureAreas {
			if iv != nil && iv.Features[f] != nil && iv.Features[f][string(a)] != nil {
				c.Features[f][a] = true
				st := iv.Features[f][string(a)]
				note(f+" ", a, st.By, st.Note)
			}
		}
	}
	v.Gaps, v.Done = c.Gaps(), c.Done()
	if v.Gaps == nil {
		v.Gaps = []string{}
	}
	if iv != nil {
		v.Questions = append(v.Questions, iv.Questions...)
	}
	var open []string
	for _, q := range v.Questions {
		if q.Answer == "" {
			v.Open++
			open = append(open, "#"+strconv.Itoa(q.N)+" "+q.Text)
		}
	}
	stale := iv != nil && iv.SettledSinceRound
	if v.Open > 0 || stale {
		v.Done = false
	}
	switch {
	case v.Open > 0:
		v.Why = core.Count(v.Open, "question") + " wait for the person: " + strings.Join(firstN(open, 3), "; ")
	case len(v.Gaps) > 0:
		v.Why = core.Count(len(v.Gaps), "area") + " still open: " + strings.Join(firstN(v.Gaps, 6), "; ")
	case len(v.Rounds) == 0:
		v.Why = "no full round of the question hunt is recorded yet"
	case stale:
		v.Why = "areas were settled after the last round of the question hunt, which did not read them; run another round"
	case !v.Done:
		v.Why = "the last round found " + strconv.Itoa(v.Rounds[len(v.Rounds)-1]) + " new questions; ask them, then run another round"
	}
	return v
}

// carriedArea finds a product area that an approved plan settled by the person's answer or an assumption they saw:
// the areas of the product (who uses it, what data it keeps, where it runs) hold for every later plan of the same
// product, so a small plan does not ask them again. An area settled as not applying is not carried: it said so of
// that plan only. The newest approved plan wins.
func (e *Engine) carriedArea(planID, area string) (string, *state.Settled) {
	var ids []string
	for id, ps := range e.State.Plans {
		if id != planID && ps != nil && ps.Baseline > 0 {
			ids = append(ids, id)
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(ids)))
	for _, id := range ids {
		if iv := e.State.Interview[id]; iv != nil {
			if st := iv.Project[area]; st != nil && (st.By == "answer" || st.By == "assumption") {
				return id, st
			}
		}
	}
	return "", nil
}

func firstN(xs []string, n int) []string {
	if len(xs) > n {
		return append(append([]string{}, xs[:n]...), "…")
	}
	return xs
}

// InterviewSettle records how an area of the interview was settled. by is answer (the person answered), assumption
// (the person was shown the assumption and did not object) or n/a (the area does not apply); the note says what.
func (e *Engine) InterviewSettle(planID, feature, area, by, note string) (*InterviewView, error) {
	s, err := e.LoadItems()
	if err != nil {
		return nil, err
	}
	p, err := e.findPlan(s, planID)
	if err != nil {
		return nil, err
	}
	fid, err := e.interviewArea(s, p, feature, area, "<area>")
	if err != nil {
		return nil, err
	}
	subj := map[string]string{"plan": p.ID}
	if fid != "" {
		subj["feature"] = fid
	}
	if !slices.Contains([]string{"answer", "assumption", "n/a"}, by) {
		return nil, core.M("AR-E0005", "{value}", by, "{name}", "--by", "{reason}", "how the area was settled", "{allowed}", "answer, assumption, n/a")
	}
	if strings.TrimSpace(note) == "" {
		return nil, core.M("AR-E0002", "{arg}", "--note", "{cmd}", "interview settle")
	}
	err = e.Mutate("interview settle", func(t *Tx) error {
		if err := t.Emit(eventlog.Event{Type: "interview.settled", Subject: subj, Data: map[string]any{"area": area, "by": by, "note": note}}); err != nil {
			return err
		}
		t.Commit("interview " + p.ID + ": " + strings.TrimSpace(feature+" "+area) + " settled by " + by)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return e.Interview(p.ID)
}

// interviewArea checks that area is an area of the interview, of the feature when one is given, and returns the
// feature's identifier.
func (e *Engine) interviewArea(s *items.Set, p *items.Plan, feature, area, name string) (string, error) {
	areas := lazy.ProjectAreas
	id := ""
	if feature != "" {
		f := s.Features[s.Resolve(feature)]
		if f == nil || f.Plan != p.ID {
			return "", notFound(feature, "feature of "+p.ID, "run 'agentready plan show "+p.ID+"'")
		}
		id, areas = f.ID, lazy.FeatureAreas
	}
	names := make([]string, 0, len(areas))
	for _, a := range areas {
		names = append(names, string(a))
	}
	if !slices.Contains(names, area) {
		return "", core.M("AR-E0005", "{value}", area, "{name}", name, "{reason}", "not an area of the interview", "{allowed}", strings.Join(names, ", "))
	}
	return id, nil
}

// InterviewAsk records a question for the person, tagged with its area: one the question hunt found, or one an agent
// meets during the build and must not guess. Under Lazy mode the run waits for the answer.
func (e *Engine) InterviewAsk(planID, feature, topic, text string) (*state.Question, error) {
	s, err := e.LoadItems()
	if err != nil {
		return nil, err
	}
	p, err := e.findPlan(s, planID)
	if err != nil {
		return nil, err
	}
	fid, err := e.interviewArea(s, p, feature, topic, "--topic")
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(text) == "" {
		return nil, core.M("AR-E0002", "{arg}", "<question>", "{cmd}", "interview ask")
	}
	by := e.SessionID()
	if by == "" {
		by = "person"
	}
	subj := map[string]string{"plan": p.ID}
	if fid != "" {
		subj["feature"] = fid
	}
	err = e.Mutate("interview ask", func(t *Tx) error {
		if err := t.Emit(eventlog.Event{Type: "interview.asked", Subject: subj, Data: map[string]any{"topic": topic, "text": strings.TrimSpace(text), "asked_by": by}}); err != nil {
			return err
		}
		t.Commit("interview " + p.ID + ": a question about " + strings.TrimSpace(fid+" "+topic))
		return nil
	})
	if err != nil {
		return nil, err
	}
	qs := e.State.Interview[p.ID].Questions
	return qs[len(qs)-1], nil
}

// InterviewAnswer records the person's answer to question n; an area still open is settled by it. The caller has
// proved the human channel.
func (e *Engine) InterviewAnswer(planID string, n int, answer, channel string) (*state.Question, error) {
	s, err := e.LoadItems()
	if err != nil {
		return nil, err
	}
	p, err := e.findPlan(s, planID)
	if err != nil {
		return nil, err
	}
	q, err := e.interviewQuestion(p.ID, n)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(answer) == "" {
		return nil, core.M("AR-E0002", "{arg}", "<answer>", "{cmd}", "interview answer")
	}
	iv := e.State.Interview[p.ID]
	open := iv.Project[q.Topic] == nil
	if q.Feature != "" {
		open = iv.Features[q.Feature] == nil || iv.Features[q.Feature][q.Topic] == nil
	}
	err = e.Mutate("interview answer", func(t *Tx) error {
		if err := t.Emit(eventlog.Event{Type: "interview.answered", Subject: map[string]string{"plan": p.ID}, Data: map[string]any{"n": n, "answer": strings.TrimSpace(answer), "channel": channel}}); err != nil {
			return err
		}
		if open {
			subj := map[string]string{"plan": p.ID}
			if q.Feature != "" {
				subj["feature"] = q.Feature
			}
			if err := t.Emit(eventlog.Event{Type: "interview.settled", Subject: subj, Data: map[string]any{"area": q.Topic, "by": "answer", "note": strings.TrimSpace(answer)}}); err != nil {
				return err
			}
		}
		t.Commit("interview " + p.ID + ": question " + strconv.Itoa(n) + " answered")
		return nil
	})
	if err != nil {
		return nil, err
	}
	return e.State.Interview[p.ID].Questions[n-1], nil
}

// interviewQuestion returns open question n of a plan.
func (e *Engine) interviewQuestion(planID string, n int) (*state.Question, error) {
	iv := e.State.Interview[planID]
	if iv == nil || n < 1 || n > len(iv.Questions) {
		return nil, notFound("#"+strconv.Itoa(n), "question of "+planID, "run 'agentready interview status'")
	}
	q := iv.Questions[n-1]
	if q.Answer != "" {
		return nil, core.M("AR-E0005", "{value}", strconv.Itoa(n), "{name}", "<question>", "{reason}", "it is answered already: "+q.Answer, "{allowed}", "an open question")
	}
	return q, nil
}

// InterviewRound records the end of one full round of the question hunt and how many new questions it found.
func (e *Engine) InterviewRound(planID string, found int) (*InterviewView, error) {
	s, err := e.LoadItems()
	if err != nil {
		return nil, err
	}
	p, err := e.findPlan(s, planID)
	if err != nil {
		return nil, err
	}
	// The hunt is a fresh look: the session that ran the interview cannot judge what it missed.
	if err := e.RequireRole("interview round", "reviewer"); err != nil {
		return nil, err
	}
	if found < 0 {
		return nil, core.M("AR-E0005", "{value}", strconv.Itoa(found), "{name}", "--found", "{reason}", "a count of new questions", "{allowed}", "0 or more")
	}
	err = e.Mutate("interview round", func(t *Tx) error {
		if err := t.Emit(eventlog.Event{Type: "interview.round", Subject: map[string]string{"plan": p.ID}, Data: map[string]any{"found": found}}); err != nil {
			return err
		}
		t.Commit("interview " + p.ID + ": a round found " + strconv.Itoa(found) + " new questions")
		return nil
	})
	if err != nil {
		return nil, err
	}
	return e.Interview(p.ID)
}

// interviewGate refuses to propose a plan under Lazy mode before its interview is done: the mandate lets the engine
// decide much later, so what the person wants must be settled first.
func (e *Engine) interviewGate(s *items.Set, p *items.Plan) error {
	if !e.lazyOn() {
		return nil
	}
	if v := e.interviewOf(s, p.ID); !v.Done {
		return core.M("AR-E0713", "{plan}", p.ID, "{n}", v.Why, "{why}",
			"with profile lazy, the engine later approves work for the person, so every area of the product and of each feature is settled before the plan is proposed")
	}
	return nil
}
