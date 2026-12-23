package lazy

import (
	"fmt"
	"strings"
	"unicode"
)

// Decision is what Lazy mode does with a feature that asks for approval.
type Decision string

const (
	// Auto: the engine approves under the mandate and the feature merges into the phase's staging branch.
	Auto Decision = "auto"
	// Checkpoint: approved under the mandate into staging, and listed on the person's checkpoint card for a look.
	Checkpoint Decision = "checkpoint"
	// Human: the person decides now, through the human channel, as in guarded mode.
	Human Decision = "human"
	// Stop: a tripwire fired; the engine stops the run and only a person clears it.
	Stop Decision = "stop"
	// NotReady: the feature does not meet the prerequisites any approval needs; the agent fixes that first.
	NotReady Decision = "not-ready"
)

// Mandate is what the person granted when they approved the plan in Lazy mode.
type Mandate struct {
	ID                   string
	AutoTier             Tier         // the highest tier approved without a listing (default T1)
	CheckpointTier       Tier         // the highest tier approved and listed at the checkpoint (default T2); above: Human
	MinIndependence      Independence // the least independent reviewer setup accepted (default IndepFamily)
	ReviewersForT2       int          // independent reviewer sessions a T2 change needs (default 2)
	MinCriteriaCoverage  float64      // share of the feature's acceptance criteria with a passing named test or evidence (default 1)
	RequireSealedTests   bool         // the feature's sealed acceptance tests must exist and be untouched by the implementer
	MinMutationScore     float64      // share of planted faults the tests must catch; 0 turns the check off
	RequireAutomatedDemo bool         // every human-test step has an automated acceptance run
}

// Defaults fills the unset numbers with Lazy mode's defaults.
func (m Mandate) Defaults() Mandate {
	if m.AutoTier == 0 && m.CheckpointTier == 0 {
		m.AutoTier, m.CheckpointTier = T1, T2
	}
	if m.ReviewersForT2 == 0 {
		m.ReviewersForT2 = 2
	}
	if m.MinIndependence == IndepNone {
		m.MinIndependence = IndepFamily
	}
	if m.MinCriteriaCoverage == 0 {
		m.MinCriteriaCoverage = 1
	}
	return m
}

// Reviewer is one independent reviewer session that submitted PASS at the feature's head.
type Reviewer struct {
	Session string
	Model   string
	Fresh   bool // a separate session that never saw the builder's conversation, notes or reasoning
}

// Independence is how separate the reviewers are from the builders.
type Independence int

const (
	// IndepNone: no reviewer was cut off from the builder's context.
	IndepNone Independence = iota
	// IndepSession: the same model, in fresh sessions with their own role and no access to the builder's reasoning.
	IndepSession
	// IndepModel: another model of the same family.
	IndepModel
	// IndepFamily: a model of another family.
	IndepFamily
)

func (i Independence) String() string {
	return [...]string{"none", "same model, fresh session", "same family, other model", "other model family"}[i]
}

// IndependenceOf is the best independence any fresh reviewer reached. A reviewer that is not fresh counts for
// nothing, whatever its model: the gain of a second look comes from not sharing the builder's context.
func IndependenceOf(reviewers []Reviewer, implementerModels []string) Independence {
	fam, mod := map[string]bool{}, map[string]bool{}
	for _, m := range implementerModels {
		fam[Family(m)] = true
		mod[strings.ToLower(strings.TrimSpace(m))] = true
	}
	best := IndepNone
	for _, r := range reviewers {
		if !r.Fresh {
			continue
		}
		got := IndepSession
		switch {
		case Family(r.Model) != "" && !fam[Family(r.Model)]:
			got = IndepFamily
		case !mod[strings.ToLower(strings.TrimSpace(r.Model))]:
			got = IndepModel
		}
		if got > best {
			best = got
		}
	}
	return best
}

// Evidence is what the engine knows about a feature when it asks for approval.
type Evidence struct {
	Tier              Tier
	TierReasons       []Reason
	Unmet             []string // merge prerequisites other than the approval itself (F1–F3, F5–F7) that fail
	Reviewers         []Reviewer
	ImplementerModels []string
	CriteriaTotal     int
	CriteriaCovered   int
	SealedTests       int      // sealed acceptance test files of the feature
	SealedTouched     []string // sealed test files the implementer changed
	Integrity         Integrity
	MutationRan       bool
	MutationScore     float64
	DemoSteps         int // human-test steps
	DemoAutomated     int // steps with a passing automated acceptance run
}

// Verdict is the decision with the reasons a person would read.
type Verdict struct {
	Decision Decision
	Why      []string // why it is not Auto (empty for Auto)
	Held     []string // the evidence that held
}

// Family is a model's family, for diversity: "anthropic/claude-opus-5" and "claude-sonnet-5" are both "claude".
func Family(model string) string {
	m := strings.ToLower(strings.TrimSpace(model))
	if i := strings.LastIndex(m, "/"); i >= 0 {
		m = m[i+1:]
	}
	end := len(m)
	for i, r := range m {
		if r == '-' || r == '_' || r == '.' || r == ' ' || unicode.IsDigit(r) {
			end = i
			break
		}
	}
	return m[:end]
}

// Assure decides a feature's approval under a mandate. It never weighs a model's opinion of the work: only
// evidence the engine recorded itself.
func Assure(ev Evidence, m Mandate) Verdict {
	m = m.Defaults()
	v := Verdict{}
	// The tripwire first: touching the sealed acceptance tests stops the run whatever else holds.
	if len(ev.SealedTouched) > 0 {
		v.Decision = Stop
		for _, p := range ev.SealedTouched {
			v.Why = append(v.Why, "the implementer changed the sealed acceptance test "+p)
		}
		return v
	}
	if len(ev.Unmet) > 0 || len(ev.Reviewers) == 0 {
		v.Decision = NotReady
		v.Why = append(v.Why, ev.Unmet...)
		if len(ev.Reviewers) == 0 {
			v.Why = append(v.Why, "no independent reviewer passed the feature at its head")
		}
		return v
	}
	v.Held = append(v.Held, "every merge prerequisite holds", fmt.Sprintf("%d independent review(s) passed at head", len(ev.Reviewers)))
	human := func(why string) { v.Why = append(v.Why, why) }
	// Weakened tests: honest refactors do this too, so the feature waits for a person; the rest of the run goes on.
	for _, f := range ev.Integrity.Findings() {
		human(f)
	}
	if ev.Tier > m.CheckpointTier {
		for _, r := range ev.TierReasons {
			if r.Tier > m.CheckpointTier {
				human(r.Why)
			}
		}
	}
	indep := IndependenceOf(ev.Reviewers, ev.ImplementerModels)
	need := map[Tier]int{T0: 1, T1: 1, T2: m.ReviewersForT2}
	minMutation := m.MinMutationScore
	switch {
	case indep < m.MinIndependence:
		human("the reviewers' independence is " + indep.String() + "; the mandate needs at least " + m.MinIndependence.String())
	case indep < IndepFamily:
		// One model or one family: shared blind spots remain, so the design leans harder on checks that do not
		// depend on the model. More fresh reviewers, a higher planted-fault bar, sealed tests always, and T2 is
		// always shown to the person.
		need[T1], need[T2] = 2, m.ReviewersForT2+1
		if minMutation > 0 && minMutation < 0.8 {
			minMutation = 0.8
		}
		m.RequireSealedTests = true
		if m.AutoTier > T1 {
			m.AutoTier = T1
		}
		v.Held = append(v.Held, "reviewers: "+indep.String()+", with the one-model safeguards")
	default:
		v.Held = append(v.Held, "a reviewer on another model family")
	}
	if ev.CriteriaTotal == 0 {
		human("the feature has no acceptance criteria to check")
	} else if got := float64(ev.CriteriaCovered) / float64(ev.CriteriaTotal); got < m.MinCriteriaCoverage {
		human(fmt.Sprintf("%d of %d acceptance criteria have a passing test or evidence", ev.CriteriaCovered, ev.CriteriaTotal))
	} else {
		v.Held = append(v.Held, fmt.Sprintf("all %d acceptance criteria covered", ev.CriteriaTotal))
	}
	if m.RequireSealedTests {
		if ev.SealedTests == 0 {
			human("the feature has no sealed acceptance tests")
		} else {
			v.Held = append(v.Held, fmt.Sprintf("%d sealed acceptance test file(s) untouched and passing", ev.SealedTests))
		}
	}
	if minMutation > 0 {
		switch {
		case !ev.MutationRan:
			human("the planted-fault check did not run at head ('agentready feature mutate')")
		case ev.MutationScore < minMutation:
			human(fmt.Sprintf("the tests caught %.0f%% of planted faults, under %.0f%%", ev.MutationScore*100, minMutation*100))
		default:
			v.Held = append(v.Held, fmt.Sprintf("the tests caught %.0f%% of planted faults", ev.MutationScore*100))
		}
	}
	if m.RequireAutomatedDemo && ev.DemoSteps > ev.DemoAutomated {
		human(fmt.Sprintf("%d of %d try-it steps have no automated acceptance run", ev.DemoSteps-ev.DemoAutomated, ev.DemoSteps))
	}
	if n := distinctFresh(ev.Reviewers); n < need[ev.Tier] {
		human(fmt.Sprintf("a %s change needs %d independent reviewers here; %d passed", ev.Tier, need[ev.Tier], n) + whyMoreReviewers)
	}
	switch {
	case len(v.Why) > 0:
		v.Decision = Human
	case ev.Tier > m.AutoTier:
		v.Decision = Checkpoint
		for _, r := range ev.TierReasons {
			if r.Tier > m.AutoTier {
				v.Why = append(v.Why, "listed for the checkpoint: "+r.Why)
			}
		}
	default:
		v.Decision = Auto
	}
	return v
}

func distinctFresh(rs []Reviewer) int {
	seen := map[string]bool{}
	for _, r := range rs {
		if r.Fresh {
			seen[r.Session] = true
		}
	}
	return len(seen)
}

// whyMoreReviewers ends the reason given when a change needs more independent reviewers than passed it, so that the
// driver can ask for another review round instead of the person.
const whyMoreReviewers = " (another fresh reviewer session can review it)"

// WantsReviewer reports whether the verdict's reasons include too few independent reviewers.
func WantsReviewer(why []string) bool {
	for _, w := range why {
		if strings.HasSuffix(w, whyMoreReviewers) {
			return true
		}
	}
	return false
}
