package plan

import (
	"crypto/sha256"
	"encoding/hex"
	"path"
	"sort"
	"strings"

	"github.com/afterleads/agentready/internal/items"
)

// Plan lifecycle statuses.
const (
	StatusDraft      = "draft"
	StatusProposed   = "proposed"
	StatusApproved   = "approved"
	StatusActive     = "active"
	StatusPaused     = "paused"
	StatusCompleted  = "completed"
	StatusCancelled  = "cancelled"
	StatusSuperseded = "superseded"
)

// transitions lists the legal plan lifecycle moves. A denial returns a proposed plan to draft.
var transitions = map[string][]string{
	StatusDraft:     {StatusProposed, StatusCancelled, StatusSuperseded},
	StatusProposed:  {StatusApproved, StatusDraft, StatusProposed, StatusCancelled, StatusSuperseded},
	StatusApproved:  {StatusActive, StatusCancelled, StatusSuperseded},
	StatusActive:    {StatusPaused, StatusCompleted, StatusCancelled, StatusSuperseded},
	StatusPaused:    {StatusActive, StatusCancelled, StatusSuperseded},
	StatusCompleted: {},
}

// CanTransition reports whether a plan may move from one lifecycle status to another.
func CanTransition(from, to string) bool {
	if from == "" {
		from = StatusDraft
	}
	for _, t := range transitions[from] {
		if t == to {
			return true
		}
	}
	return false
}

// Allowed lists the statuses reachable from a status.
func Allowed(from string) []string {
	if from == "" {
		from = StatusDraft
	}
	return append([]string{}, transitions[from]...)
}

// Working reports whether tasks of a plan in this status may start: its baseline is approved.
func Working(status string) bool { return status == StatusApproved || status == StatusActive }

// Manifest is a plan revision: the hashes of every item file the plan rests on, at one vault commit.
type Manifest struct {
	Plan        string            `json:"plan"`
	Revision    int               `json:"revision"`
	Status      string            `json:"status"` // proposed, approved, rejected, withdrawn
	Reason      string            `json:"reason"`
	Created     string            `json:"created"`
	By          string            `json:"by"`
	Hash        string            `json:"hash"`
	Items       map[string]string `json:"items"`
	Diff        *Diff             `json:"diff,omitempty"`
	Tag         string            `json:"tag"`
	DecidedAt   string            `json:"decided_at,omitempty"`
	Previous    int               `json:"previous,omitempty"`
	Description string            `json:"description,omitempty"`
	Change      string            `json:"change_request,omitempty"` // the change request that proposed it
	Elaborates  string            `json:"elaborates,omitempty"`     // the phase whose tasks an automatic revision added
}

// Diff summarises the files that differ between two manifests.
type Diff struct {
	Added   []string `json:"added"`
	Removed []string `json:"removed"`
	Changed []string `json:"changed"`
}

// Empty reports whether nothing differs.
func (d Diff) Empty() bool { return len(d.Added)+len(d.Removed)+len(d.Changed) == 0 }

// Files lists every file that differs, sorted.
func (d Diff) Files() []string {
	out := append(append(append([]string{}, d.Added...), d.Removed...), d.Changed...)
	sort.Strings(out)
	return out
}

// ManifestItems returns the hashed files a plan rests on: the shared specifications (requirements, design,
// decisions, registers) and the plan's own folder.
func ManifestItems(s *items.Set, p *items.Plan) map[string]string {
	out := map[string]string{}
	for f, h := range s.Hashes {
		if strings.HasPrefix(f, "specs/") || strings.HasPrefix(f, p.Dir+"/") {
			out[f] = h
		}
	}
	return out
}

// HashOf is the digest of a manifest's item list: one "path hash" line per file, sorted.
func HashOf(m map[string]string) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	h := sha256.New()
	for _, k := range keys {
		h.Write([]byte(k + " " + m[k] + "\n"))
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

// Compare lists what changed from a to b.
func Compare(a, b map[string]string) Diff {
	d := Diff{Added: []string{}, Removed: []string{}, Changed: []string{}}
	for f, h := range b {
		if old, ok := a[f]; !ok {
			d.Added = append(d.Added, f)
		} else if old != h {
			d.Changed = append(d.Changed, f)
		}
	}
	for f := range a {
		if _, ok := b[f]; !ok {
			d.Removed = append(d.Removed, f)
		}
	}
	sort.Strings(d.Added)
	sort.Strings(d.Removed)
	sort.Strings(d.Changed)
	return d
}

// RevisionFile is the vault-relative path of revision n of a plan folder.
func RevisionFile(planDir string, n int) string {
	return path.Join(planDir, "revisions", "r"+pad4(n)+".json")
}

// RevisionTag is the vault-repository tag of revision n of a plan.
func RevisionTag(planID string, n int) string { return "plan/" + planID + "/r" + pad4(n) }

func pad4(n int) string {
	s := itoa(n)
	for len(s) < 4 {
		s = "0" + s
	}
	return s
}

// Affected lists the item files a unit of work rests on: the plan file, the feature, the task (when given) and the
// requirements its criteria belong to. Drift in one of them blocks the unit; drift elsewhere does not.
func Affected(s *items.Set, featureID, taskID string) []string {
	seen := map[string]bool{}
	add := func(f string) {
		if f != "" {
			seen[f] = true
		}
	}
	f := s.Features[featureID]
	if f == nil {
		return nil
	}
	if p := s.Plans[f.Plan]; p != nil {
		add(p.Dir + "/plan.yaml")
	}
	add(f.File)
	criteria := f.Acceptance
	reqs := append([]string{}, f.Requirements...)
	if t := s.Tasks[taskID]; t != nil {
		add(t.File)
		criteria = t.Acceptance
		reqs = append(reqs, t.Cites...)
	}
	for _, c := range criteria {
		if ref := s.Criteria[c]; ref != nil {
			reqs = append(reqs, ref.Requirement)
		}
	}
	for _, r := range reqs {
		if req := s.Requirements[s.Resolve(r)]; req != nil {
			add(req.File)
		}
	}
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Drifted returns the files among want whose current hash differs from the baseline (changed, removed, or added
// after the baseline).
func Drifted(baseline, current map[string]string, want []string) []string {
	var out []string
	for _, f := range want {
		b, inBase := baseline[f]
		c, inCur := current[f]
		if inBase != inCur || b != c {
			out = append(out, f)
		}
	}
	return out
}
