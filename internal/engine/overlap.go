package engine

import (
	"sort"
	"strings"

	"github.com/afterleads/agentready/internal/gitx"
	"github.com/afterleads/agentready/internal/state"
)

// Overlap is a feature in flight that changes some of the same files as another one. The files may still merge
// cleanly; a conflict is reported separately by the trial merge.
type Overlap struct {
	With   string   `json:"with"`   // the other feature
	Branch string   `json:"branch"` // its branch
	Files  []string `json:"files"`
}

// OverlapReport lists, for each feature in flight, the other features that change the same files.
type OverlapReport struct {
	Features []FeatureOverlap `json:"features"`
}

// FeatureOverlap is one feature in flight with what it changes and what it shares with the others.
type FeatureOverlap struct {
	Feature  string    `json:"feature"`
	Branch   string    `json:"branch"`
	Changed  int       `json:"changed"`
	Overlaps []Overlap `json:"overlaps"`
}

// inFlight lists the started, unmerged features whose branch exists, with each branch's tip.
func (e *Engine) inFlight() (ids []string, tips map[string]string) {
	tips = map[string]string{}
	for _, id := range sortedKeys(e.State.Features) {
		fs := e.State.Features[id]
		if fs.Branch == "" || fs.StartedAt == "" || fs.Status == "integrated" {
			continue
		}
		tip, ok, err := e.Repo.RevParse("refs/heads/" + fs.Branch)
		if err != nil || !ok {
			continue
		}
		ids, tips[id] = append(ids, id), tip
	}
	return ids, tips
}

// changedSince lists the files a commit changes since it left the target: the three-dot diff.
func (e *Engine) changedSince(target, head string) ([]string, error) {
	// -z and core.quotePath=false name each file whole and as it is written, not in git's quoted octal form.
	out, err := e.Repo.RunBytes(nil, "-c", "core.quotePath=false", "diff", "--name-only", "-z", "--no-renames", "refs/heads/"+target+"..."+head, "--")
	if err != nil {
		return nil, gitx.Wrap(err)
	}
	var files []string
	for _, f := range strings.Split(string(out), "\x00") {
		if f != "" {
			files = append(files, f)
		}
	}
	return files, nil
}

// featureOverlaps lists the other features in flight that change some of the files fs changes.
func (e *Engine) featureOverlaps(fs *state.Feature, head string) []Overlap {
	out := []Overlap{}
	if fs == nil || head == "" || fs.Status == "integrated" {
		return out
	}
	mine, err := e.changedSince(e.targetOf(fs), head)
	if err != nil || len(mine) == 0 {
		return out
	}
	ids, tips := e.inFlight()
	for _, id := range ids {
		other := e.State.Features[id]
		if id == fs.ID || other.Branch == fs.Branch || tips[id] == head {
			continue
		}
		theirs, err := e.changedSince(e.targetOf(other), tips[id])
		if err != nil {
			continue
		}
		if both := intersect(mine, theirs); len(both) > 0 {
			out = append(out, Overlap{With: id, Branch: other.Branch, Files: both})
		}
	}
	return out
}

// Overlaps reports every feature in flight that shares changed files with another one.
func (e *Engine) Overlaps() (*OverlapReport, error) {
	r := &OverlapReport{Features: []FeatureOverlap{}}
	ids, tips := e.inFlight()
	for _, id := range ids {
		fs := e.State.Features[id]
		changed, err := e.changedSince(e.targetOf(fs), tips[id])
		if err != nil {
			return nil, err
		}
		r.Features = append(r.Features, FeatureOverlap{Feature: id, Branch: fs.Branch, Changed: len(changed), Overlaps: e.featureOverlaps(fs, tips[id])})
	}
	return r, nil
}

func intersect(a, b []string) []string {
	in := map[string]bool{}
	for _, x := range b {
		in[x] = true
	}
	var out []string
	for _, x := range a {
		if in[x] {
			out = append(out, x)
		}
	}
	sort.Strings(out)
	return out
}

func nonEmptyLines(s string) []string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}
