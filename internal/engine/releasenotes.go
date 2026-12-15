package engine

import (
	"sort"
	"strings"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/gitx"
)

// ReleaseNotes lists the features merged between two tags, grouped by kind. Like commit messages and
// pull-request bodies they name identifiers only, and titles only with privacy.public_titles.
type ReleaseNotes struct {
	From       string         `json:"from"`
	To         string         `json:"to"`
	FromCommit string         `json:"from_commit"`
	ToCommit   string         `json:"to_commit"`
	Groups     []ReleaseGroup `json:"groups"`
	Count      int            `json:"count"`
	Markdown   string         `json:"markdown"`
}

// ReleaseGroup is the features of one kind.
type ReleaseGroup struct {
	Kind     string           `json:"kind"`
	Heading  string           `json:"heading"`
	Features []ReleaseFeature `json:"features"`
}

// ReleaseFeature is one merged feature.
type ReleaseFeature struct {
	ID           string   `json:"id"`
	Title        string   `json:"title,omitempty"`
	Commit       string   `json:"commit"`
	Requirements []string `json:"requirements"`
	PR           int      `json:"pr,omitempty"`
}

// releaseKinds orders the groups; any other kind follows them in alphabetical order.
var releaseKinds = []struct{ kind, heading string }{
	{"feat", "Features"}, {"fix", "Fixes"}, {"perf", "Performance"}, {"refactor", "Refactoring"},
	{"docs", "Documentation"}, {"test", "Tests"}, {"build", "Build"}, {"ci", "Continuous integration"}, {"chore", "Maintenance"},
}

// ReleaseNotesBetween builds the notes for the features whose merge commit is reachable from to and not from from.
// from must be a tag; to is a tag or any revision and defaults to the default branch.
func (e *Engine) ReleaseNotesBetween(from, to string) (*ReleaseNotes, error) {
	from = strings.TrimPrefix(strings.TrimSpace(from), "refs/tags/")
	if from == "" {
		return nil, core.M("AR-E0002", "{arg}", "--from <tag>", "{cmd}", "report release-notes")
	}
	fromOid, ok, err := e.Work.RevParse("refs/tags/" + from + "^{commit}")
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, notFound(from, "tag", "run 'git tag --list' to see the tags")
	}
	if strings.TrimSpace(to) == "" {
		to = e.State.DefaultBranch
		if to == "" {
			to = "HEAD"
		}
	}
	toOid, ok, err := e.Work.RevParse(to + "^{commit}")
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, notFound(to, "tag or revision", "run 'git tag --list' to see the tags")
	}
	n := &ReleaseNotes{From: from, To: strings.TrimPrefix(to, "refs/tags/"), FromCommit: fromOid, ToCommit: toOid, Groups: []ReleaseGroup{}}
	order := map[string]int{}
	if out, err := e.Work.Run("rev-list", "--reverse", fromOid+".."+toOid); err == nil {
		for i, oid := range strings.Fields(out) {
			order[oid] = i
		}
	} else {
		return nil, err
	}
	s, err := e.LoadItems()
	if err != nil {
		return nil, err
	}
	public := e.Cfg.Privacy.PublicTitles
	var merged []releaseEntry
	for id, fs := range e.State.Features {
		i, in := order[fs.MergeCommit]
		if fs.MergeCommit == "" || !in {
			continue
		}
		en := releaseEntry{kind: "feat", pos: i, f: ReleaseFeature{ID: id, Commit: fs.MergeCommit, Requirements: []string{}, PR: fs.PR}}
		if f := s.Features[id]; f != nil {
			if f.Kind != "" {
				en.kind = f.Kind
			}
			en.f.Requirements = append(en.f.Requirements, f.Requirements...)
			if public {
				en.f.Title = f.Title
			}
		}
		merged = append(merged, en)
	}
	n.Groups, n.Count = groupRelease(merged), len(merged)
	n.Markdown = n.render()
	return n, nil
}

// releaseEntry is one merged feature with its kind and its position in the range, oldest first.
type releaseEntry struct {
	kind string
	pos  int
	f    ReleaseFeature
}

// groupRelease groups the features by kind, the known kinds first in releaseKinds order and any other kind after them
// alphabetically, and orders each group by merge position.
func groupRelease(list []releaseEntry) []ReleaseGroup {
	byKind := map[string][]releaseEntry{}
	for _, en := range list {
		byKind[en.kind] = append(byKind[en.kind], en)
	}
	var kinds []string
	known := map[string]bool{}
	for _, k := range releaseKinds {
		known[k.kind] = true
		if len(byKind[k.kind]) > 0 {
			kinds = append(kinds, k.kind)
		}
	}
	var other []string
	for k := range byKind {
		if !known[k] {
			other = append(other, k)
		}
	}
	sort.Strings(other)
	groups := []ReleaseGroup{}
	for _, k := range append(kinds, other...) {
		es := byKind[k]
		sort.Slice(es, func(a, b int) bool { return es[a].pos < es[b].pos })
		g := ReleaseGroup{Kind: k, Heading: releaseHeading(k), Features: make([]ReleaseFeature, 0, len(es))}
		for _, en := range es {
			g.Features = append(g.Features, en.f)
		}
		groups = append(groups, g)
	}
	return groups
}

func releaseHeading(kind string) string {
	for _, k := range releaseKinds {
		if k.kind == kind {
			return k.heading
		}
	}
	return strings.ToUpper(kind[:1]) + kind[1:]
}

func (n *ReleaseNotes) render() string {
	var b strings.Builder
	b.WriteString("# Release notes: " + n.From + " to " + n.To + "\n\n")
	if n.Count == 0 {
		b.WriteString("No feature was merged between " + n.From + " (" + gitx.ShortOid(n.FromCommit) + ") and " + n.To + " (" + gitx.ShortOid(n.ToCommit) + ").\n")
		return b.String()
	}
	b.WriteString(plural(n.Count, "feature") + " merged between " + n.From + " (" + gitx.ShortOid(n.FromCommit) + ") and " + n.To + " (" + gitx.ShortOid(n.ToCommit) + ").\n")
	for _, g := range n.Groups {
		b.WriteString("\n## " + g.Heading + "\n\n")
		for _, f := range g.Features {
			line := "- " + f.ID
			if f.Title != "" {
				line += " " + f.Title
			}
			var parts []string
			if f.PR > 0 {
				parts = append(parts, "pull request #"+itoa(f.PR))
			}
			parts = append(parts, "merge "+gitx.ShortOid(f.Commit))
			if len(f.Requirements) > 0 {
				parts = append(parts, strings.Join(f.Requirements, ", "))
			}
			b.WriteString(line + " (" + strings.Join(parts, "; ") + ")\n")
		}
	}
	return b.String()
}
