package engine

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/afterleads/agentready/internal/brand"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/gitx"
	"github.com/afterleads/agentready/internal/platform"
	"github.com/afterleads/agentready/internal/state"
	"github.com/afterleads/agentready/internal/vault"
)

// Check is one doctor finding.
type Check struct {
	Name   string `json:"name"`
	Result string `json:"result"` // ok, warn, fail
	Detail string `json:"detail"`
	Do     string `json:"do,omitempty"`
	Fixed  bool   `json:"fixed,omitempty"`
}

// DoctorChecks lets later features add checks (hooks, adapters, key).
var DoctorChecks []func(e *Engine, fix bool) []Check

// Doctor runs every check; with fix it repairs what is safe to repair.
func (e *Engine) Doctor(fix bool) []Check {
	var out []Check
	add := func(c Check) { out = append(out, c) }
	if v, err := gitx.CheckVersion(); err != nil {
		add(Check{Name: "git", Result: "fail", Detail: err.Error(), Do: "install git " + gitx.MinVersion + " or newer"})
	} else {
		add(Check{Name: "git", Result: "ok", Detail: "git " + v})
	}
	if c, ok := searchPathCheck(); ok {
		add(c)
	}
	add(Check{Name: "vault", Result: "ok", Detail: e.V.Dir})
	if there, err := e.V.HasHistory(); err != nil {
		add(Check{Name: "vault history", Result: "fail", Detail: core.As(err).Why, Do: core.As(err).Do})
	} else if !there {
		add(Check{Name: "vault history", Result: "fail", Detail: e.V.Path(".git") + " is missing or damaged, so AgentReady can record no change", Do: "agentready init"})
	}
	if unknown := e.V.UnknownEntries(); len(unknown) > 0 {
		add(Check{Name: "vault layout", Result: "warn", Detail: "unexpected entries: " + strings.Join(unknown, ", "), Do: "move them out of " + brand.VaultDir + "/"})
	}
	// Layout: directories init creates. Recreating one deletes nothing.
	var missing []string
	for _, d := range vault.Dirs {
		if !platform.IsDir(e.V.Path(filepath.FromSlash(d))) {
			missing = append(missing, d)
		}
	}
	if len(missing) > 0 {
		c := Check{Name: "directories", Result: "warn", Detail: "missing: " + strings.Join(missing, ", "), Do: "agentready doctor --fix"}
		if fix {
			var made []string
			for _, d := range missing {
				if platform.MkdirAll(e.V.Path(filepath.FromSlash(d))) == nil {
					made = append(made, d)
				}
			}
			if len(made) == len(missing) {
				c = Check{Name: "directories", Result: "ok", Detail: "recreated " + strings.Join(made, ", "), Fixed: true}
			}
		}
		add(c)
	}
	add(Check{Name: "config", Result: "ok", Detail: fmt.Sprintf("profile %s, %d gates", e.Cfg.Profile, len(e.Cfg.Gates))})

	// Worklog: torn tail, then the chain. A chain that fails its check is not a record to rebuild the snapshot from.
	v, err := e.Log.Verify()
	chainBroken := err != nil || (len(v.Problems) > 1 || len(v.Problems) == 1 && !strings.Contains(v.Problems[0].Reason, "incomplete"))
	switch {
	case err != nil:
		add(Check{Name: "worklog", Result: "fail", Detail: err.Error()})
	case len(v.Problems) == 1 && strings.Contains(v.Problems[0].Reason, "incomplete"):
		c := Check{Name: "worklog", Result: "fail", Detail: v.Problems[0].Reason, Do: "agentready doctor --fix"}
		if fix {
			if _, rerr := e.repairTornTail(); rerr == nil {
				c = Check{Name: "worklog", Result: "ok", Detail: "removed an interrupted last line", Fixed: true}
			}
		}
		add(c)
	case len(v.Problems) > 0:
		add(Check{Name: "worklog", Result: "fail", Detail: fmt.Sprintf("%d integrity problems, first at event %d: %s", len(v.Problems), v.Problems[0].Seq, v.Problems[0].Reason),
			Do: "a human decides: the vault repository holds earlier copies (git -C " + brand.VaultDir + " log)"})
	default:
		add(Check{Name: "worklog", Result: "ok", Detail: fmt.Sprintf("%d events, chain intact", v.Events)})
	}

	// Snapshot against the log. While the chain is broken a rebuild would take in whatever was changed in the worklog,
	// so the snapshot is neither compared with one nor replaced by one: the worklog is restored first.
	disk := state.New()
	if chainBroken {
		add(Check{Name: "snapshot", Result: "warn", Detail: "not compared with a rebuild: the worklog fails its integrity check, so a rebuild from it is not trusted",
			Do: "restore the worklog first (see the worklog line), then run 'agentready doctor' again"})
	} else if ok, _ := e.V.ReadJSON("state/state.json", disk); !ok {
		c := Check{Name: "snapshot", Result: "warn", Detail: "state/state.json is missing or unreadable", Do: "agentready doctor --fix"}
		if fix {
			if s, err := state.Rebuild(e.Log); err == nil {
				e.State = s
				if e.SaveState() == nil {
					c = Check{Name: "snapshot", Result: "ok", Detail: "rebuilt from the worklog", Fixed: true}
				}
			}
		}
		add(c)
	} else {
		agrees := disk.LastSeq == e.State.LastSeq && disk.LastHash == e.State.LastHash
		detail := fmt.Sprintf("snapshot at event %d, worklog at %d", disk.LastSeq, e.State.LastSeq)
		if agrees && !e.snapshotMatchesLog(disk) {
			agrees, detail = false, fmt.Sprintf("the snapshot at event %d differs from a rebuild from the worklog (it was changed outside AgentReady)", disk.LastSeq)
		}
		if agrees {
			add(Check{Name: "snapshot", Result: "ok", Detail: fmt.Sprintf("at event %d, agrees with a rebuild", disk.LastSeq)})
		} else {
			c := Check{Name: "snapshot", Result: "warn", Detail: detail, Do: "agentready doctor --fix"}
			if fix {
				if s, err := state.Rebuild(e.Log); err == nil {
					e.State = s
					if e.SaveState() == nil {
						c = Check{Name: "snapshot", Result: "ok", Detail: "rebuilt from the worklog", Fixed: true}
					}
				}
			}
			add(c)
		}
	}

	if holder, held := e.V.ReadLock("lock"); held {
		res := "warn"
		do := "wait for the command to finish"
		if holder.Host == platform.Hostname() && !platform.ProcessAlive(holder.PID) {
			do = "the holder is gone; the next changing command takes the lock over"
		}
		add(Check{Name: "lock", Result: res, Detail: fmt.Sprintf("held by process %d (%s) since %s", holder.PID, holder.Command, holder.At), Do: do})
	}

	// Exclude entry keeps the vault out of the product repository.
	if common, err := e.Repo.CommonDir(); err == nil {
		b, _ := os.ReadFile(filepath.Join(common, "info", "exclude"))
		if strings.Contains(string(b), "/"+brand.VaultDir+"/") {
			add(Check{Name: "exclude", Result: "ok", Detail: "the vault is excluded from the product repository"})
		} else {
			c := Check{Name: "exclude", Result: "fail", Detail: "the vault is not excluded and could be committed to the product", Do: "agentready doctor --fix"}
			if fix && e.addExclude() == nil {
				c = Check{Name: "exclude", Result: "ok", Detail: "exclude entry restored", Fixed: true}
			}
			add(c)
		}
	}
	if tracked, err := e.Repo.Run("ls-files", "--", brand.VaultDir); err == nil && tracked != "" {
		add(Check{Name: "tracked vault", Result: "fail", Detail: "files of " + brand.VaultDir + "/ are tracked by the product repository",
			Do: "remove them from the index on a feature branch: git rm -r --cached " + brand.VaultDir})
	}
	if e.State.Stop != nil {
		add(Check{Name: "stop", Result: "warn", Detail: "work is stopped: " + e.State.Stop.Reason, Do: "a human clears it with agentready stop --clear"})
	}
	for _, f := range DoctorChecks {
		out = append(out, f(e, fix)...)
	}
	if fix {
		e.commitRepairs(out)
	}
	return out
}

// commitRepairs records what doctor --fix changed in the vault repository, so that the vault stays committed.
func (e *Engine) commitRepairs(checks []Check) {
	var fixed []string
	for _, c := range checks {
		if c.Fixed {
			fixed = append(fixed, c.Name)
		}
	}
	if len(fixed) == 0 {
		return
	}
	lock, err := e.V.Acquire("lock", "doctor --fix", time.Duration(e.Cfg.Limits.LockWaitSeconds)*time.Second)
	if err != nil {
		return
	}
	defer lock.Release()
	_, _ = e.V.Commit("doctor --fix: " + strings.Join(fixed, ", "))
}

func (e *Engine) repairTornTail() (int, error) {
	n := 0
	err := e.MutateDuringStop("doctor --fix", func(t *Tx) error {
		for _, ev := range t.Events() {
			if ev.Type == "log.repaired" {
				if b, ok := ev.Data["removed_bytes"].(int); ok {
					n = b
				} else {
					n = -1
				}
			}
		}
		return nil
	})
	return n, err
}

// RebuildState rebuilds the snapshot from the worklog and writes it. A worklog whose chain fails its check is refused:
// the rebuild would take in whatever was changed in it, and the snapshot it replaces may be the last good record.
func (e *Engine) RebuildState() (*state.Snapshot, error) {
	var s *state.Snapshot
	err := e.MutateDuringStop("state rebuild", func(t *Tx) error {
		v, err := e.Log.Verify()
		if err != nil {
			return err
		}
		if len(v.Problems) > 0 {
			p := v.Problems[0]
			return core.M("AR-E1001", "{seq}", fmt.Sprintf("%d (%s)", p.Seq, p.File), "{reason}", p.Reason+"; the snapshot is kept, since a rebuild would take in the change")
		}
		if s, err = state.Rebuild(e.Log); err != nil {
			return err
		}
		e.State = s
		return e.SaveState()
	})
	return s, err
}

// snapshotMatchesLog rebuilds the state from the worklog and compares it with a snapshot read from disk. The snapshot
// is a cache: a hand edit that keeps its sequence number and hash would otherwise go unnoticed.
func (e *Engine) snapshotMatchesLog(disk *state.Snapshot) bool {
	rebuilt, err := state.Rebuild(e.Log)
	if err != nil {
		return false
	}
	disk.Normalise()
	rebuilt.Normalise()
	a, errA := json.Marshal(disk)
	b, errB := json.Marshal(rebuilt)
	return errA == nil && errB == nil && bytes.Equal(a, b)
}

// searchPathCheck warns when the program a shell finds first under the product's name is not the one running, so
// that hooks and agents typing the name would run another version. It says nothing when the running program has
// another name (a test binary) or when the name is not on the search path at all.
func searchPathCheck() (Check, bool) {
	self, err := platform.Executable()
	if err != nil {
		return Check{}, false
	}
	if strings.TrimSuffix(strings.ToLower(filepath.Base(self)), ".exe") != brand.Binary {
		return Check{}, false
	}
	first, err := platform.LookPath(brand.Binary)
	if err != nil {
		return Check{}, false
	}
	if abs, err := platform.Abs(first); err == nil {
		first = abs
	}
	if platform.SameFile(first, self) {
		return Check{Name: "search path", Result: "ok", Detail: "this " + brand.Binary + " is the first on the search path"}, true
	}
	return Check{Name: "search path", Result: "warn", Detail: "another " + brand.Binary + " is first on the search path: " + first + " (this one is " + self + ")",
		Do: "remove or rename " + first + ", or put " + filepath.Dir(self) + " earlier in PATH"}, true
}
