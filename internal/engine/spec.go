package engine

import (
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/items"
	"github.com/afterleads/agentready/internal/speccheck"
)

// specPlan returns the plan a specification command is about: the named one, the only one, or nil for the whole
// vault when the vault has several plans and none is named.
func (e *Engine) specPlan(s *items.Set, id string) (*items.Plan, error) {
	if id == "" && len(s.Plans) != 1 {
		return nil, nil
	}
	return e.findPlan(s, id)
}

func (e *Engine) specOptions(p *items.Plan) speccheck.Options {
	return speccheck.Options{Plan: p, Style: e.Cfg.Planning.RequirementStyle, Min: e.Cfg.Planning.MinCompleteness,
		Terms: e.Cfg.Planning.AmbiguousTerms}
}

// SpecScore computes the completeness score of a plan, or of the whole vault.
func (e *Engine) SpecScore(planID string) (*speccheck.Report, error) {
	s, err := e.LoadItems()
	if err != nil {
		return nil, err
	}
	p, err := e.specPlan(s, planID)
	if err != nil {
		return nil, err
	}
	return speccheck.Score(s, e.specOptions(p)), nil
}

// SpecCheck runs the specification checks of a plan, or of the whole vault: the requirement syntax lint in the
// configured style, the glossary rule and the consistency rules.
func (e *Engine) SpecCheck(planID string) (*items.Set, []items.Diag, error) {
	s, err := e.LoadItems()
	if err != nil {
		return nil, nil, err
	}
	p, err := e.specPlan(s, planID)
	if err != nil {
		return nil, nil, err
	}
	return s, specDiags(s, p, e.Cfg.Planning.RequirementStyle), nil
}

func specDiags(s *items.Set, p *items.Plan, style string) []items.Diag {
	sel := speccheck.Select(s, p)
	d := append(speccheck.Syntax(sel, style), speccheck.Glossary(s, sel)...)
	d = append(d, speccheck.Consistency(s, sel)...)
	sortDiags(d)
	return d
}

// specGate is the proposal's specification gate: the plan's completeness score must reach
// planning.min_completeness and the specification checks must find no error.
func (e *Engine) specGate(s *items.Set, p *items.Plan, res *Proposal) error {
	var errs int
	for _, d := range specDiags(s, p, e.Cfg.Planning.RequirementStyle) {
		if d.Severity == items.Error {
			errs++
			res.Diags = append(res.Diags, d)
		}
	}
	if errs > 0 {
		return core.M("AR-E0711", "{n}", itoa(errs))
	}
	rep := speccheck.Score(s, e.specOptions(p))
	res.Score = rep
	if !rep.Pass {
		res.Diags = append(res.Diags, rep.Problems()...)
		return core.M("AR-E0710", "{score}", speccheck.FormatScore(rep.Score), "{min}", itoa(rep.Min), "{plan}", p.ID, "{n}", itoa(rep.Defects))
	}
	return nil
}
