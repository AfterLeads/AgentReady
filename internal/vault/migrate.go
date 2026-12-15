package vault

import (
	"strconv"
	"time"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/platform"
)

// Migration upgrades the vault from format From to From+1. Apply changes files below the vault directory only; the
// runner backs up, writes state/VERSION and commits.
type Migration struct {
	From  int
	Name  string
	Apply func(v *Vault) error
}

// Migrations are the steps from every older format to FormatVersion, in order. Format 1 is the first, so the list
// is empty; a future format adds its step here together with golden files for it.
var Migrations []Migration

// Step is one applied migration.
type Step struct {
	From int    `json:"from"`
	To   int    `json:"to"`
	Name string `json:"name"`
}

// MigrateTo brings the vault from its current format to target with steps. Before the first step it commits the
// vault as it is and tags that commit backup/format-<n>, so the old vault stays one 'git checkout' away; each step
// then writes state/VERSION and is committed on its own. A vault already at target is left alone; a newer one is
// refused (AR-E0103); a missing step stops before anything changes (AR-E0120).
func (v *Vault) MigrateTo(target int, steps []Migration, now time.Time) (backup string, done []Step, err error) {
	cur, err := v.Version()
	if err != nil {
		return "", nil, err
	}
	if cur == 0 {
		return "", nil, core.M("AR-E0102", "{missing}", "state/VERSION")
	}
	if cur > target {
		return "", nil, core.M("AR-E0103", "{found}", strconv.Itoa(cur), "{supported}", strconv.Itoa(target))
	}
	if cur == target {
		return "", nil, nil
	}
	plan := make([]Migration, 0, target-cur)
	for f := cur; f < target; f++ {
		found := false
		for _, m := range steps {
			if m.From == f {
				plan, found = append(plan, m), true
				break
			}
		}
		if !found {
			return "", nil, core.M("AR-E0120", "{from}", strconv.Itoa(f), "{to}", strconv.Itoa(f+1))
		}
	}
	if _, err := v.Commit("backup before migrating from format " + strconv.Itoa(cur)); err != nil {
		return "", nil, err
	}
	backup = "backup/format-" + strconv.Itoa(cur) + "-" + now.UTC().Format("20060102T150405Z")
	if err := v.Tag(backup, "the vault in format "+strconv.Itoa(cur)+" before migrating to "+strconv.Itoa(target)); err != nil {
		return "", nil, err
	}
	for _, m := range plan {
		if err := m.Apply(v); err != nil {
			return backup, done, core.M("AR-E0121", "{from}", strconv.Itoa(m.From), "{name}", m.Name, "{reason}", err.Error(), "{backup}", backup)
		}
		if err := platform.WriteText(v.Path("state", "VERSION"), []byte(strconv.Itoa(m.From+1))); err != nil {
			return backup, done, core.M("AR-E0106", "{path}", v.Path("state", "VERSION"), "{reason}", err.Error())
		}
		if _, err := v.Commit("migrate: format " + strconv.Itoa(m.From) + " to " + strconv.Itoa(m.From+1) + " (" + m.Name + ")"); err != nil {
			return backup, done, err
		}
		done = append(done, Step{From: m.From, To: m.From + 1, Name: m.Name})
	}
	return backup, done, nil
}
