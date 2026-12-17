package engine

import (
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/afterleads/agentready/internal/config"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/deps"
	"github.com/afterleads/agentready/internal/platform"
)

// recordLimit is the largest single OSV record read; real records are a few kilobytes.
const recordLimit = 8 << 20

// DepsFinding is one thing 'deps check' found about a locked package.
type DepsFinding struct {
	Package deps.Package `json:"package"`
	Kind    string       `json:"kind"` // malicious, vulnerability or lookalike
	ID      string       `json:"id,omitempty"`
	Detail  string       `json:"detail"`
	VEX     string       `json:"vex,omitempty"` // the reason of the VEX statement that silences it
}

// DepsReport is the result of 'deps check'.
type DepsReport struct {
	Lockfiles  []string      `json:"lockfiles"`
	Packages   int           `json:"packages"`
	Advisories []string      `json:"advisories"` // the advisory databases read, as deps.advisories names them
	Records    int           `json:"records"`    // OSV records read from them
	Findings   []DepsFinding `json:"findings"`
	Silenced   []DepsFinding `json:"silenced"`
}

// lockedPackages reads every lockfile of the working tree that checks.ignore does not skip.
func (e *Engine) lockedPackages() ([]string, []deps.Package, error) {
	files, err := e.Work.LsWorkFiles()
	if err != nil {
		return nil, nil, err
	}
	var locks []string
	seen := map[string]deps.Package{}
	for _, f := range files {
		if !deps.IsReadableLock(f) || core.GlobAny(e.Cfg.Checks.Ignore, f) || strings.Contains("/"+f, "/node_modules/") {
			continue
		}
		b, rerr := platform.ReadFile(e.Work.Dir+"/"+f, 64<<20)
		if rerr != nil {
			continue // listed but deleted in the working tree
		}
		pkgs, perr := deps.ParseLock(f, b)
		if perr != nil {
			return nil, nil, core.M("AR-E0201", "{problem}", perr.Error(), "{where}", "fix the lockfile, or regenerate it with its package manager")
		}
		locks = append(locks, f)
		for _, p := range pkgs {
			if _, ok := seen[p.Key()]; !ok {
				seen[p.Key()] = p
			}
		}
	}
	out := make([]deps.Package, 0, len(seen))
	for _, p := range seen {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key() < out[j].Key() })
	return locks, out, nil
}

// DepsCheck looks at every package version the lockfiles pin, offline. Look-alike names of popular packages are
// always checked; the advisory databases deps.advisories names (local copies of OSV) report known vulnerabilities and
// malicious packages. Nothing is ever sent anywhere. VEX statements in deps.vex silence advisories that do not affect
// the project. A database that cannot be read fails the check: no package is reported clean against it.
func (e *Engine) DepsCheck() (*DepsReport, error) {
	locks, pkgs, err := e.lockedPackages()
	if err != nil {
		return nil, err
	}
	d := e.Cfg.Deps
	rep := &DepsReport{Lockfiles: locks, Packages: len(pkgs), Advisories: append([]string{}, d.Advisories...), Findings: []DepsFinding{}, Silenced: []DepsFinding{}}
	if rep.Lockfiles == nil {
		rep.Lockfiles = []string{}
	}
	byName := map[string][]deps.Package{}
	for _, p := range pkgs {
		k := p.Ecosystem + "/" + deps.PackageName(p.Ecosystem, p.Name)
		byName[k] = append(byName[k], p)
	}
	hits := map[string][]deps.Advisory{} // package key → advisories
	for _, db := range d.Advisories {
		n, err := e.readAdvisories(db, func(r deps.Record) {
			for _, k := range r.Names() {
				for _, p := range byName[k] {
					if r.Affects(p) && !slices.ContainsFunc(hits[p.Key()], func(a deps.Advisory) bool { return a.ID == r.ID }) {
						hits[p.Key()] = append(hits[p.Key()], r.Advisory())
					}
				}
			}
		})
		if err != nil {
			return nil, core.M("AR-E0969", "{db}", db, "{why}", err.Error())
		}
		rep.Records += n
	}
	for _, p := range pkgs {
		e.depsFindings(rep, p, hits[p.Key()])
	}
	return rep, nil
}

// readAdvisories reads one advisory database: a folder of OSV records (*.json, at any depth), a zip of them, or a
// single record. Relative paths are relative to the project root.
func (e *Engine) readAdvisories(db string, fn func(deps.Record)) (int, error) {
	path := db
	if !filepath.IsAbs(path) {
		path = filepath.Join(e.Work.Dir, filepath.FromSlash(db))
	}
	n := 0
	one := func(name string, b []byte) error {
		if !strings.HasSuffix(strings.ToLower(name), ".json") {
			return nil
		}
		r, err := deps.ParseRecord(b)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		n++
		fn(r)
		return nil
	}
	switch {
	case platform.IsDir(path):
		err := platform.Walk(path, func(p string, de fs.DirEntry, err error) error {
			if err != nil || de.IsDir() {
				return err
			}
			if !strings.HasSuffix(strings.ToLower(p), ".json") {
				return nil
			}
			b, err := platform.ReadFile(p, recordLimit)
			if err != nil {
				return err
			}
			return one(p, b)
		})
		return n, err
	case strings.HasSuffix(strings.ToLower(path), ".zip"):
		return n, platform.ReadZip(path, recordLimit, one)
	}
	b, err := platform.ReadFile(path, recordLimit)
	if err != nil {
		return 0, err
	}
	return n, one(path, b)
}

func (e *Engine) depsFindings(rep *DepsReport, p deps.Package, advisories []deps.Advisory) {
	d := e.Cfg.Deps
	if eco := deps.LookalikeEcosystem(p.Ecosystem); eco != "" {
		if l, ok := deps.FindLookalike(eco, p.Name, d.LookalikeProtect, d.LookalikeIgnore); ok {
			rep.Findings = append(rep.Findings, DepsFinding{Package: p, Kind: "lookalike", Detail: l.Text()})
		}
	}
	sort.Slice(advisories, func(i, j int) bool { return advisories[i].ID < advisories[j].ID })
	for _, a := range advisories {
		f := DepsFinding{Package: p, Kind: "vulnerability", ID: a.ID, Detail: strings.TrimSpace(a.Summary)}
		if a.Malicious {
			f.Kind = "malicious"
		}
		if why, ok := vexSilences(d.VEX, p, a); ok {
			f.VEX = why
			rep.Silenced = append(rep.Silenced, f)
			continue
		}
		rep.Findings = append(rep.Findings, f)
	}
}

// vexSilences reports the VEX statement, if any, that says the advisory does not affect this package.
func vexSilences(xs []config.VEX, p deps.Package, a deps.Advisory) (string, bool) {
	for _, x := range xs {
		names := append([]string{a.ID}, a.Aliases...)
		match := false
		for _, n := range names {
			if strings.EqualFold(n, x.ID) {
				match = true
			}
		}
		if !match {
			continue
		}
		if x.Package == "" || x.Package == p.Name || x.Package == p.Ecosystem+"/"+p.Name || x.Package == p.Name+"@"+p.Version {
			return x.Status + ": " + x.Reason, true
		}
	}
	return "", false
}

// DepsSBOM writes the locked packages as an SBOM document in the format; n is the number of packages in it.
func (e *Engine) DepsSBOM(format string) ([]byte, int, error) {
	_, pkgs, err := e.lockedPackages()
	if err != nil {
		return nil, 0, err
	}
	name := e.Cfg.Project.Name
	if name == "" {
		name = filepath.Base(e.Work.Dir)
	}
	doc, err := deps.SBOM(format, name, pkgs, e.Now())
	return doc, len(pkgs), err
}
