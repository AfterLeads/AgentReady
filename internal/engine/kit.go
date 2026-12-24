package engine

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"

	"github.com/afterleads/agentready/assets"
	"github.com/afterleads/agentready/internal/adapter"
	"github.com/afterleads/agentready/internal/brand"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/platform"
)

// CommandTree lists the engine's commands for the kit's command check and index; set by the command layer.
var CommandTree func() []adapter.Command

func commandTree() []adapter.Command {
	if CommandTree == nil {
		return nil
	}
	return CommandTree()
}

func init() {
	KitInstaller = func(t *Tx) error {
		_, err := t.e.writeKit()
		return err
	}
	DoctorChecks = append(DoctorChecks, func(e *Engine, fix bool) []Check {
		want, err := e.kitFiles()
		if err != nil {
			return []Check{{Name: "kit", Result: "fail", Detail: err.Error()}}
		}
		drift, err := e.kitDrift(want)
		if err != nil {
			return []Check{{Name: "kit", Result: "fail", Detail: err.Error()}}
		}
		if len(drift) == 0 {
			return []Check{{Name: "kit", Result: "ok", Detail: strconv.Itoa(len(want)) + " skill and role files match this engine"}}
		}
		c := Check{Name: "kit", Result: "warn", Detail: strconv.Itoa(len(drift)) + " files differ from this engine's kit", Do: "agentready kit export"}
		if fix {
			if _, err := e.writeKit(); err == nil {
				c = Check{Name: "kit", Result: "ok", Detail: "restored " + strconv.Itoa(len(drift)) + " kit files", Fixed: true}
			}
		}
		return []Check{c}
	})
}

// KitDrift is one difference between the vault's kit/ and the embedded kit.
type KitDrift struct {
	Path  string `json:"path"`
	State string `json:"state"` // missing, changed, extra
}

// KitReport is the result of kit export.
type KitReport struct {
	Written []string   `json:"written"`
	Removed []string   `json:"removed"`
	Drift   []KitDrift `json:"drift"`
}

func (e *Engine) kitFiles() (map[string][]byte, error) {
	files, err := adapter.Files(assets.Kit, commandTree(), brand.VaultDir)
	if err != nil {
		return nil, core.Internal(err)
	}
	return files, nil
}

// kitDrift compares the vault's kit/ with the embedded kit; only managed paths count (overrides are the project's).
func (e *Engine) kitDrift(want map[string][]byte) ([]KitDrift, error) {
	drift := []KitDrift{}
	for _, p := range adapter.SortedPaths(want) {
		have, err := os.ReadFile(e.V.Path("kit", filepath.FromSlash(p)))
		switch {
		case err != nil:
			drift = append(drift, KitDrift{p, "missing"})
		case !bytes.Equal(have, want[p]):
			drift = append(drift, KitDrift{p, "changed"})
		}
	}
	root := e.V.Path("kit")
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		if adapter.Managed(rel) && want[rel] == nil {
			drift = append(drift, KitDrift{rel, "extra"})
		}
		return nil
	})
	if err != nil {
		return nil, core.Internal(err)
	}
	return drift, nil
}

// writeKit makes the vault's kit/ equal the embedded kit, inside a change.
func (e *Engine) writeKit() (*KitReport, error) {
	want, err := e.kitFiles()
	if err != nil {
		return nil, err
	}
	drift, err := e.kitDrift(want)
	if err != nil {
		return nil, err
	}
	r := &KitReport{Written: []string{}, Removed: []string{}, Drift: drift}
	for _, d := range drift {
		if d.State == "extra" {
			if err := platform.Remove(e.V.Path("kit", filepath.FromSlash(d.Path))); err != nil {
				return nil, core.M("AR-E0106", "{path}", d.Path, "{reason}", err.Error())
			}
			r.Removed = append(r.Removed, d.Path)
			continue
		}
		if err := e.V.Write("kit/"+d.Path, want[d.Path]); err != nil {
			return nil, err
		}
		r.Written = append(r.Written, d.Path)
	}
	return r, nil
}

// KitExport writes the embedded kit to the vault's kit/ folder, or with check only reports the drift.
func (e *Engine) KitExport(check bool) (*KitReport, error) {
	if check {
		want, err := e.kitFiles()
		if err != nil {
			return nil, err
		}
		drift, err := e.kitDrift(want)
		if err != nil {
			return nil, err
		}
		r := &KitReport{Written: []string{}, Removed: []string{}, Drift: drift}
		if len(drift) > 0 {
			var parts []string
			for _, d := range drift {
				parts = append(parts, d.Path+" ("+d.State+")")
			}
			return r, core.M("AR-E1101", "{n}", strconv.Itoa(len(drift)), "{paths}", capList(parts, 5))
		}
		return r, nil
	}
	var r *KitReport
	err := e.Mutate("kit export", func(t *Tx) error {
		var err error
		r, err = e.writeKit()
		if err != nil {
			return err
		}
		if len(r.Written)+len(r.Removed) > 0 {
			t.Commit("kit export: " + strconv.Itoa(len(r.Written)) + " written, " + strconv.Itoa(len(r.Removed)) + " removed")
		}
		return nil
	})
	return r, err
}

// KitLint lints the vault's kit/ (or the embedded kit when the vault has none yet).
func (e *Engine) KitLint(embedded bool) ([]adapter.Problem, string, error) {
	if !embedded {
		if _, err := os.Stat(e.V.Path("kit", "skills")); err == nil {
			return lintKit(os.DirFS(e.V.Path("kit")), brand.VaultDir+"/kit")
		}
	}
	return LintEmbeddedKit()
}

// LintEmbeddedKit lints the kit built into the engine; it needs no vault.
func LintEmbeddedKit() ([]adapter.Problem, string, error) { return lintKit(assets.Kit, "embedded kit") }

func lintKit(fsys fs.FS, where string) ([]adapter.Problem, string, error) {
	ps := adapter.Lint(fsys, commandTree())
	if ps == nil {
		ps = []adapter.Problem{}
	}
	if len(ps) > 0 {
		return ps, where, core.M("AR-E1102", "{n}", strconv.Itoa(len(ps)), "{where}", where)
	}
	return ps, where, nil
}
