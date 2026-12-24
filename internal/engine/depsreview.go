package engine

import (
	"net/url"
	"sort"
	"strings"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/deps"
	"github.com/afterleads/agentready/internal/platform"
)

// DepsChange is one difference 'deps review' found between the base's lockfiles and the working tree's.
type DepsChange struct {
	Ecosystem string `json:"ecosystem"`
	Name      string `json:"name"`
	From      string `json:"from,omitempty"` // the base's version; empty for an added package
	To        string `json:"to,omitempty"`   // the working tree's version; empty for a removed package
	Lockfile  string `json:"lockfile"`
	// Kind is added, removed, upgraded, downgraded, changed-hash (the same version with another checksum) or
	// source-changed (the same version from somewhere else).
	Kind string `json:"kind"`
	// Risks name what deserves a look: changed-hash, unusual-source, moved-source, install-scripts, downgrade.
	Risks  []string `json:"risks,omitempty"`
	Detail string   `json:"detail,omitempty"`
}

// DepsReviewReport is the result of 'deps review'.
type DepsReviewReport struct {
	Base    string       `json:"base"`
	Changes []DepsChange `json:"changes"`
	Risky   int          `json:"risky"` // changes with a risk that blocks: changed-hash, unusual-source, moved-source
}

// blockingRisks are the risks 'deps review' exits 1 for; the others are listed for a reviewer.
var blockingRisks = map[string]bool{"changed-hash": true, "unusual-source": true, "moved-source": true}

// registryHosts are the hosts packages normally come from; a source elsewhere is unusual.
var registryHosts = map[string]bool{"registry.npmjs.org": true, "registry.yarnpkg.com": true, "registry.npmmirror.com": true,
	"index.crates.io": true, "github.com/rust-lang/crates.io-index": true, "files.pythonhosted.org": true, "pypi.org": true,
	"repo.packagist.org": true, "api.github.com": true, "codeload.github.com": true, "rubygems.org": true}

// sourceHost is where a lockfile source points, as host (and for registry+ sources the index path); empty when the
// lockfile gives no source.
func sourceHost(src string) string {
	if src == "" {
		return ""
	}
	src = strings.TrimPrefix(strings.TrimPrefix(src, "registry+"), "sparse+")
	u, err := url.Parse(src)
	if err != nil || u.Host == "" {
		return src
	}
	if u.Host == "github.com" && strings.HasSuffix(strings.TrimSuffix(u.Path, "/"), "crates.io-index") {
		return "github.com/rust-lang/crates.io-index"
	}
	return u.Host
}

// unusualSource reports a source that is not a package registry over https: git, plain http, a local file, or a host
// no registry uses. Composer's dist URLs on GitHub's API are its usual form.
func unusualSource(p deps.Package) (string, bool) {
	src := p.Source
	switch {
	case src == "":
		return "", false
	case strings.HasPrefix(src, "git+") || strings.HasPrefix(src, "git:") || strings.HasPrefix(src, "github:") || strings.HasSuffix(src, ".git"):
		return "comes from a git repository (" + src + ")", true
	case strings.HasPrefix(src, "http:"):
		return "is downloaded over plain http (" + src + ")", true
	case strings.HasPrefix(src, "file:"):
		return "comes from a local file (" + src + ")", true
	}
	if h := sourceHost(src); !registryHosts[h] && strings.Contains(src, "://") {
		return "comes from " + h + ", not a package registry", true
	}
	return "", false
}

// lockSet reads the lockfiles of a tree: the working tree when ref is empty, otherwise the commit ref names. It maps
// each lockfile and package to every version that lockfile pins of it (npm can nest several).
func (e *Engine) lockSet(ref string) (map[string]map[string]deps.Package, error) {
	var files []string
	if ref == "" {
		fs, err := e.Work.LsWorkFiles()
		if err != nil {
			return nil, err
		}
		files = fs
	} else {
		out, err := e.Work.RunBytes(nil, "ls-tree", "-r", "-z", "--name-only", ref)
		if err != nil {
			return nil, core.M("AR-E0005", "{value}", ref, "{name}", "--base", "{reason}", "it is not a commit this repository has", "{allowed}", "a branch, tag or commit")
		}
		files = splitZ(out)
	}
	set := map[string]map[string]deps.Package{}
	for _, f := range files {
		if !deps.IsReadableLock(f) || core.GlobAny(e.Cfg.Checks.Ignore, f) || strings.Contains("/"+f, "/node_modules/") {
			continue
		}
		var b []byte
		var err error
		if ref == "" {
			b, err = platform.ReadFile(e.Work.Dir+"/"+f, 64<<20)
		} else {
			b, err = e.Work.RunBytes(nil, "show", ref+":"+f)
		}
		if err != nil {
			continue // listed but deleted in the working tree
		}
		pkgs, perr := deps.ParseLock(f, b)
		if perr != nil {
			return nil, core.M("AR-E0201", "{problem}", perr.Error(), "{where}", "fix the lockfile, or regenerate it with its package manager")
		}
		for _, p := range pkgs {
			k := f + "\x00" + p.Ecosystem + "/" + p.Name
			if set[k] == nil {
				set[k] = map[string]deps.Package{}
			}
			if _, ok := set[k][p.Version]; !ok {
				set[k][p.Version] = p
			}
		}
	}
	return set, nil
}

// reviewBase is the commit 'deps review' compares with when none is given: where the work left its target branch.
func (e *Engine) reviewBase() string {
	branch, _ := e.Work.Branch()
	target := e.State.DefaultBranch
	if fid := e.featureOfBranch(branch); fid != "" {
		target = e.targetOf(e.State.Features[fid])
	}
	if target == "" || branch == target {
		return "HEAD"
	}
	if base, err := e.Work.MergeBase("refs/heads/"+target, "HEAD"); err == nil && base != "" {
		return base
	}
	return "HEAD"
}

// DepsReview compares the packages the lockfiles pin at base (by default where the work left its target branch) with
// the working tree, and names what deserves a reviewer's look: a version whose checksum changed, a package from an
// unusual or moved source, a new or changed version that runs install scripts, and a downgrade.
func (e *Engine) DepsReview(base string) (*DepsReviewReport, error) {
	if base == "" {
		base = e.reviewBase()
	}
	before, err := e.lockSet(base)
	if err != nil {
		return nil, err
	}
	after, err := e.lockSet("")
	if err != nil {
		return nil, err
	}
	rep := &DepsReviewReport{Base: base, Changes: []DepsChange{}}
	keys := map[string]bool{}
	for k := range after {
		keys[k] = true
	}
	for k := range before {
		keys[k] = true
	}
	for k := range keys {
		was, now := before[k], after[k]
		// A version on both sides is compared with itself; the others are paired oldest with oldest as upgrades or
		// downgrades, and what is left over was added or removed. Every version counts, not only the newest, so a
		// second version slipped in beside an existing one is seen.
		var added, removed []string
		for v, p := range now {
			if old, ok := was[v]; ok {
				if c, changed := reviewSame(old, p); changed {
					rep.Changes = append(rep.Changes, c)
				}
				continue
			}
			added = append(added, v)
		}
		for v := range was {
			if _, ok := now[v]; !ok {
				removed = append(removed, v)
			}
		}
		bySemver := func(l []string) {
			sort.Slice(l, func(i, j int) bool {
				if c := deps.CompareSemver(l[i], l[j]); c != 0 {
					return c < 0
				}
				return l[i] < l[j]
			})
		}
		bySemver(added)
		bySemver(removed)
		for i, v := range added {
			p := now[v]
			if i < len(removed) {
				rep.Changes = append(rep.Changes, reviewMoved(was[removed[i]], p))
				continue
			}
			rep.Changes = append(rep.Changes, reviewAdded(p))
		}
		for i := len(added); i < len(removed); i++ {
			p := was[removed[i]]
			rep.Changes = append(rep.Changes, DepsChange{Ecosystem: p.Ecosystem, Name: p.Name, From: p.Version, Lockfile: p.Lockfile, Kind: "removed"})
		}
	}
	sort.Slice(rep.Changes, func(i, j int) bool {
		a, b := rep.Changes[i], rep.Changes[j]
		if a.Lockfile != b.Lockfile {
			return a.Lockfile < b.Lockfile
		}
		if a.Ecosystem+"/"+a.Name != b.Ecosystem+"/"+b.Name {
			return a.Ecosystem+"/"+a.Name < b.Ecosystem+"/"+b.Name
		}
		return a.From+"\x00"+a.To < b.From+"\x00"+b.To
	})
	for _, c := range rep.Changes {
		for _, r := range c.Risks {
			if blockingRisks[r] {
				rep.Risky++
				break
			}
		}
	}
	return rep, nil
}

// reviewSame compares one version that both sides pin: a changed checksum or a changed source is a change.
func reviewSame(old, p deps.Package) (DepsChange, bool) {
	c := DepsChange{Ecosystem: p.Ecosystem, Name: p.Name, From: old.Version, To: p.Version, Lockfile: p.Lockfile}
	var notes []string
	if old.Hash == "" || p.Hash == "" || old.Hash == p.Hash {
		if sourceHost(old.Source) == sourceHost(p.Source) {
			return c, false
		}
		c.Kind = "source-changed"
	} else {
		c.Kind = "changed-hash"
		c.Risks = append(c.Risks, "changed-hash")
		notes = append(notes, "the same version now has another checksum, which a registry never does for a published version")
	}
	return sourceRisks(c, notes, old, p, true), true
}

// reviewMoved is a version that replaced another: an upgrade or a downgrade.
func reviewMoved(old, p deps.Package) DepsChange {
	c := DepsChange{Ecosystem: p.Ecosystem, Name: p.Name, From: old.Version, To: p.Version, Lockfile: p.Lockfile, Kind: "upgraded"}
	var notes []string
	if deps.CompareSemver(p.Version, old.Version) < 0 {
		c.Kind = "downgraded"
		c.Risks = append(c.Risks, "downgrade")
		notes = append(notes, "an older version than before")
	}
	return sourceRisks(c, notes, old, p, true)
}

// reviewAdded is a version the base did not pin at all.
func reviewAdded(p deps.Package) DepsChange {
	c := DepsChange{Ecosystem: p.Ecosystem, Name: p.Name, To: p.Version, Lockfile: p.Lockfile, Kind: "added"}
	return sourceRisks(c, nil, deps.Package{}, p, false)
}

// sourceRisks adds what deserves a look about where a version comes from and whether it runs install scripts.
func sourceRisks(c DepsChange, notes []string, old, p deps.Package, had bool) DepsChange {
	if why, ok := unusualSource(p); ok {
		c.Risks = append(c.Risks, "unusual-source")
		notes = append(notes, why)
	} else if had && old.Source != "" && p.Source != "" && sourceHost(old.Source) != sourceHost(p.Source) {
		c.Risks = append(c.Risks, "moved-source")
		notes = append(notes, "now comes from "+sourceHost(p.Source)+" instead of "+sourceHost(old.Source))
	}
	if p.Scripts && (!had || old.Version != p.Version || !old.Scripts) {
		c.Risks = append(c.Risks, "install-scripts")
		notes = append(notes, "runs install scripts")
	}
	c.Detail = strings.Join(notes, "; ")
	return c
}
