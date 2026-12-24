package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strings"

	"github.com/afterleads/agentready/internal/approval"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/deps"
	"github.com/afterleads/agentready/internal/request"
)

// dependencyRequest fills a dependency request: either one dependency by name, version and licence, or
// the exact content of one manifest or lockfile (--file) for a lock refresh or a manifest AgentReady cannot read.
func (e *Engine) dependencyRequest(q *approval.Request, d DependencyOptions) (string, error) {
	need := func(what string) (string, error) {
		return "", core.M("AR-E0940", "{kind}", q.Kind, "{need}", what, "{why}", "a dependency record names the dependency, its version and its licence, or the exact content of one manifest or lockfile",
			"{do}", "agentready request dependency --name <name> --version <version> --licence <licence> --reason \"…\" (or --file <manifest or lockfile>)")
	}
	if d.File != "" {
		if d.Name != "" || d.Version != "" {
			return need("either --file or --name and --version, not both")
		}
		rel, abs, err := e.workPath(d.File)
		if err != nil {
			return "", err
		}
		if deps.Classify(rel) == deps.None {
			return "", core.M("AR-E0918", "{what}", rel, "{why}", "it is not a manifest or lockfile AgentReady recognises; other files need no dependency record")
		}
		h, err := fileHash(abs)
		if err != nil {
			return "", core.M("AR-E0939", "{what}", rel, "{why}", "no such file in the working tree", "{do}", "write the manifest or lockfile first, then file the request for its content")
		}
		q.Files = []approval.File{{Path: rel, Hash: h}}
		q.Dependency = &approval.Dependency{Licence: strings.TrimSpace(d.Licence)}
		q.Exact = "accept " + rel + " with the content " + h[:19] + "… in a commit"
		q.Effect = "a commit may change " + rel + " when its staged content is exactly what it is now; the record stays valid for that content"
		q.Risk = request.Risk(q.Kind, false)
		return rel + " (" + h[:19] + "…)", nil
	}
	name, version, licence := strings.TrimSpace(d.Name), strings.TrimSpace(d.Version), strings.TrimSpace(d.Licence)
	if name == "" || version == "" || licence == "" {
		return need("--name, --version and --licence")
	}
	if !licenceAllowed(licence, e.Cfg.Deps.Licences) {
		return "", core.M("AR-E0919", "{licence}", licence, "{dep}", name+"@"+version, "{allowed}", strings.Join(e.Cfg.Deps.Licences, ", "))
	}
	dep := deps.Dep{Name: name, Version: version}
	if e.depCovered(dep) {
		return "", core.M("AR-E0962", "{dep}", dep.String())
	}
	q.Dependency = &approval.Dependency{Name: name, Version: version, Licence: licence}
	q.Exact = "record " + dep.String() + " (" + licence + ") as an approved dependency"
	q.Effect = "commits that add " + name + " at " + version + " to a manifest, and the lockfile beside it, pass the pre-commit check; the record never runs out"
	q.Risk = request.Risk(q.Kind, true)
	return dep.String() + " (" + licence + ")", nil
}

// DependencyOptions are the fields of a dependency request.
type DependencyOptions struct {
	Name, Version, Licence, File string
}

// licenceAllowed reads an SPDX expression: one alternative of an OR whose AND parts are all on the allowlist.
func licenceAllowed(expr string, allowed []string) bool {
	ok := map[string]bool{}
	for _, l := range allowed {
		ok[strings.ToUpper(strings.TrimSpace(l))] = true
	}
	clean := strings.NewReplacer("(", " ", ")", " ").Replace(expr)
	for _, alt := range splitWord(clean, "OR") {
		all := true
		parts := splitWord(alt, "AND")
		for _, p := range parts {
			if !ok[strings.ToUpper(strings.TrimSpace(p))] {
				all = false
				break
			}
		}
		if all && len(parts) > 0 {
			return true
		}
	}
	return false
}

func splitWord(s, word string) []string {
	var out, cur []string
	for _, f := range strings.Fields(s) {
		if strings.EqualFold(f, word) {
			out = append(out, strings.Join(cur, " "))
			cur = nil
			continue
		}
		cur = append(cur, f)
	}
	return append(out, strings.Join(cur, " "))
}

// depRecords are the approved dependency requests: the named dependencies and the file contents they accept.
func (e *Engine) depRecords() (named []deps.Dep, files map[string]bool) {
	files = map[string]bool{}
	ids := make([]string, 0)
	for id, a := range e.State.Approvals {
		if a.Kind == approval.KindRequest && (a.Status == approval.Approved || a.Status == approval.Consumed) {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	for _, id := range ids {
		r, err := e.readApproval(id)
		if err != nil || r.Request == nil || r.Request.Kind != request.Dependency || !e.sealed(r) || r.Decision == nil || !r.Decision.Approved {
			continue
		}
		if d := r.Request.Dependency; d != nil && d.Name != "" {
			named = append(named, deps.Dep{Name: d.Name, Version: d.Version})
		}
		for _, f := range r.Request.Files {
			files[f.Path+"\x00"+f.Hash] = true
		}
	}
	return named, files
}

// depCovered reports whether the pre-approved list or an approved record covers a dependency at its version.
func (e *Engine) depCovered(d deps.Dep) bool {
	for _, p := range e.Cfg.Deps.Preapproved {
		if deps.Covers(p, d) {
			return true
		}
	}
	named, _ := e.depRecords()
	for _, n := range named {
		if strings.EqualFold(n.Name, d.Name) && deps.Normalize(n.Version) == deps.Normalize(d.Version) {
			return true
		}
	}
	return false
}

// commitDeps refuses a commit whose manifest or lockfile changes have no dependency record. Concluding
// a merge is not checked: the merged branch was checked when it committed the change.
func (e *Engine) commitDeps(changed []string) error {
	var watched []string
	for _, p := range changed {
		if deps.Classify(p) != deps.None {
			watched = append(watched, p)
		}
	}
	if len(watched) == 0 {
		return nil
	}
	if merging, _ := e.Work.Ok("rev-parse", "-q", "--verify", "MERGE_HEAD"); merging {
		return nil
	}
	_, files := e.depRecords()
	stagedSet := map[string]bool{}
	for _, p := range changed {
		stagedSet[p] = true
	}
	var missing, unreadable []string
	// The manifests first: a lockfile comes with the manifest beside it only when that manifest's dependencies
	// changed in this commit, so a cosmetic edit of the manifest does not let any lockfile content through.
	depsChanged := map[string]bool{}
	staged := func(p string) ([]byte, bool) {
		content, err := e.Work.RunBytes(nil, "show", ":"+p)
		if err != nil {
			return nil, false // not in the index any more
		}
		sum := sha256.Sum256(content)
		return content, !files[p+"\x00sha256:"+hex.EncodeToString(sum[:])]
	}
	for _, p := range watched {
		if deps.Classify(p) != deps.Manifest {
			continue
		}
		content, check := staged(p)
		if !check {
			depsChanged[p] = content != nil // an approved record of its exact content: the lockfile comes with it
			continue
		}
		after, err := deps.Parse(p, content)
		if err != nil {
			unreadable = append(unreadable, p)
			continue
		}
		var before []deps.Dep
		if old, err := e.Work.RunBytes(nil, "show", "HEAD:"+p); err == nil {
			before, _ = deps.Parse(p, old)
		}
		added := deps.Changed(before, after)
		depsChanged[p] = len(added) > 0 || len(deps.Changed(after, before)) > 0
		for _, d := range added {
			if !e.depCovered(d) {
				missing = append(missing, d.String()+" in "+p)
			}
		}
	}
	for _, p := range watched {
		kind := deps.Classify(p)
		if kind == deps.Manifest {
			continue
		}
		if _, check := staged(p); !check {
			continue
		}
		if m := deps.ManifestOf(p); kind == deps.Lockfile && m != "" && stagedSet[m] && depsChanged[m] {
			continue // the manifest beside it is checked on its own
		}
		unreadable = append(unreadable, p)
	}
	if len(missing) == 0 && len(unreadable) == 0 {
		return nil
	}
	var parts []string
	if len(missing) > 0 {
		parts = append(parts, capList(missing, 5))
	}
	if len(unreadable) > 0 {
		parts = append(parts, "the content of "+capList(unreadable, 5))
	}
	return core.M("AR-E0963", "{what}", strings.Join(parts, "; "))
}
