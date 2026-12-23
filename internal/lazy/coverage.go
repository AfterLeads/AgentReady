package lazy

import "sort"

// Area is one thing the kickoff interview must have settled, for the product or for a feature.
type Area string

// The project-wide areas: who uses it, what it handles, where it runs and what it must never do.
var ProjectAreas = []Area{
	"users-and-roles", "data-kept", "personal-data", "money", "integrations", "scale", "where-it-runs",
	"laws-and-regions", "languages", "look-and-feel", "budget", "must-never",
}

// The areas every feature must settle: the happy path, what can go wrong, its limits and who may use it.
var FeatureAreas = []Area{"happy-path", "errors", "limits", "permissions", "empty-and-first-use", "examples"}

// Coverage is what the interview has settled so far. An area is settled by an answer, a recorded assumption the
// person saw, or a decision that it does not apply.
type Coverage struct {
	Project  map[Area]bool
	Features map[string]map[Area]bool
	Rounds   []int // new questions the hunter found in each round, oldest first
}

// Gaps lists every area still open, project-wide first, then per feature in name order.
func (c Coverage) Gaps() []string {
	var out []string
	for _, a := range ProjectAreas {
		if !c.Project[a] {
			out = append(out, "project: "+string(a))
		}
	}
	names := make([]string, 0, len(c.Features))
	for f := range c.Features {
		names = append(names, f)
	}
	sort.Strings(names)
	for _, f := range names {
		for _, a := range FeatureAreas {
			if !c.Features[f][a] {
				out = append(out, f+": "+string(a))
			}
		}
	}
	return out
}

// Done reports whether the interview may end: no area is open and the hunter's last full round found nothing new.
// There is no cap on the number of questions; the interview ends when the product is understood, not when a count
// is reached.
func (c Coverage) Done() bool {
	if len(c.Gaps()) > 0 || len(c.Rounds) == 0 {
		return false
	}
	return c.Rounds[len(c.Rounds)-1] == 0
}
