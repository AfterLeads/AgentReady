package trace

import (
	"sort"
	"strconv"
	"strings"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/items"
	"github.com/afterleads/agentready/internal/state"
)

// Source is one tracked file outside the vault, read for the identifiers it cites.
type Source struct {
	Path string
	Data []byte
}

// citedKinds are the kinds of authored item a test or code may cite; the others name records, not plan items.
var citedKinds = map[core.Kind]bool{core.KindREQ: true, core.KindNFR: true, core.KindAC: true, core.KindSPEC: true,
	core.KindADR: true, core.KindFEAT: true, core.KindTASK: true}

// Drift reports three kinds of drift: (a) approved plan files that changed since their baseline,
// given per plan as baseline; (b) criteria verified by test whose features are all merged but that have no passing
// test at the protected head; (c) tracked files that cite an identifier the vault does not define, or one that is
// deprecated.
func Drift(s *items.Set, snap *state.Snapshot, baseline map[string][]string, sources []Source) []Gap {
	out := []Gap{}
	for _, p := range keys(baseline) {
		files := baseline[p]
		if len(files) == 0 {
			continue
		}
		out = append(out, Gap{"DRF-01", p, p + ": " + strconv.Itoa(len(files)) + " approved file(s) changed since the baseline: " +
			strings.Join(files, ", ")})
	}
	res := Build(s, snap)
	for _, row := range res.Rows {
		if row.Status != "implemented" || (row.Method != "" && row.Method != "test") {
			continue
		}
		out = append(out, Gap{"DRF-02", row.Criterion, row.Criterion + " (" + row.Requirement + ") belongs to merged " +
			list(row.Features) + " but has no passing test at the protected head"})
	}
	deprecated := map[string]string{}
	for id, r := range s.Requirements {
		if r.Status == "deprecated" {
			deprecated[id] = r.ID
			for _, a := range r.Acceptance {
				deprecated[a.ID] = r.ID
			}
		}
	}
	sort.Slice(sources, func(i, j int) bool { return sources[i].Path < sources[j].Path })
	for _, src := range sources {
		text := string(src.Data)
		for _, id := range core.IDsIn(text) {
			if !citedKinds[core.KindOf(id)] {
				continue
			}
			line := 1 + strings.Count(text[:strings.Index(text, id)], "\n")
			at := src.Path + ":" + strconv.Itoa(line)
			switch {
			case !s.Exists(id):
				out = append(out, Gap{"DRF-03", id, at + " cites " + id + ", which the vault does not define"})
			case deprecated[s.Resolve(id)] != "":
				out = append(out, Gap{"DRF-03", id, at + " cites " + id + ", which is deprecated (" + deprecated[s.Resolve(id)] + ")"})
			}
		}
	}
	return out
}
