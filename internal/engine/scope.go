package engine

import (
	"path"
	"sort"
	"strings"

	"github.com/afterleads/agentready/internal/approval"
	"github.com/afterleads/agentready/internal/brand"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/items"
	"github.com/afterleads/agentready/internal/request"
)

// scopeRequest fills a scope request: path patterns added to the scope of one feature. The feature is
// --feature, or the feature of the task the request serves.
func (e *Engine) scopeRequest(q *approval.Request, globs []string, feature string) (string, error) {
	if len(globs) == 0 {
		return "", core.M("AR-E0940", "{kind}", q.Kind, "{need}", "at least one path or pattern", "{why}", "the request names what it adds to the scope",
			"{do}", "agentready request scope 'src/report/**' --reason \"…\"")
	}
	clean := make([]string, 0, len(globs))
	for _, g := range globs {
		c, err := scopePattern(g)
		if err != nil {
			return "", err
		}
		if !contains(clean, c) {
			clean = append(clean, c)
		}
	}
	s, err := e.LoadItems()
	if err != nil {
		return "", err
	}
	var f *items.Feature
	switch {
	case feature != "":
		f = s.Features[s.Resolve(feature)]
		if f == nil {
			return "", notFound(feature, "feature", "run 'agentready plan show'")
		}
	case q.Task != "":
		if t := s.Tasks[q.Task]; t != nil {
			f = s.Features[s.Resolve(t.Feature)]
		}
	}
	if f == nil {
		return "", core.M("AR-E0940", "{kind}", q.Kind, "{need}", "a task (--task) or a feature (--feature)",
			"{why}", "a scope extension belongs to one feature", "{do}", "agentready request scope <pattern>… --feature <feature> --reason \"…\"")
	}
	var already []string
	for _, c := range clean {
		if len(f.Scope) > 0 && core.GlobAny(append(append([]string{}, f.Scope...), e.scopeExtensions(f.ID)...), c) && !strings.ContainsAny(c, "*?[") {
			already = append(already, c)
		}
	}
	if len(already) == len(clean) && len(f.Scope) > 0 {
		return "", core.M("AR-E0948", "{paths}", strings.Join(already, ", "), "{feature}", f.ID)
	}
	q.Feature, q.Paths = f.ID, clean
	q.Exact = "add " + strings.Join(clean, ", ") + " to the scope of " + f.ID
	q.Effect = "writes and commits matching " + strings.Join(clean, ", ") + " count as inside the scope of " + f.ID +
		" for the guard and the pre-commit hook, from the approval until the feature is merged"
	q.Risk = request.Risk(q.Kind, false)
	return f.ID + ": " + strings.Join(clean, ", "), nil
}

// scopePattern checks one path or pattern: relative to the project, with forward slashes, outside the vault and .git.
func scopePattern(g string) (string, error) {
	c := strings.TrimPrefix(strings.ReplaceAll(strings.TrimSpace(g), "\\", "/"), "./")
	bad := func(why string) (string, error) { return "", core.M("AR-E0949", "{pattern}", g, "{why}", why) }
	switch {
	case c == "" || c == "." || c == "**" || c == "*":
		return bad("it would cover the whole project; name the directories or files the work needs")
	case strings.HasPrefix(c, "/") || driveLetterPath(c):
		return bad("it is absolute; patterns are relative to the project root")
	case c != path.Clean(strings.TrimSuffix(c, "/")) && !strings.HasSuffix(c, "/**"):
		return bad("it is not in its simplest form (no '..', '//' or './')")
	case core.GlobMatch(c, "a") && core.GlobMatch(c, "a/b/c.d"): // '**/*', '*/**' and the like match every path
		return bad("it would cover the whole project; name the directories or files the work needs")
	}
	for _, part := range strings.Split(c, "/") {
		if part == ".." {
			return bad("it leaves the project")
		}
	}
	first := strings.Split(c, "/")[0]
	// In any case: Windows and macOS read .AgentReady/ and .GIT/ as the same folders.
	if strings.EqualFold(first, brand.VaultDir) || strings.EqualFold(first, ".git") {
		return bad("it lies in " + first + "/, which is never part of a task's scope")
	}
	return c, nil
}

func driveLetterPath(p string) bool { return len(p) > 1 && p[1] == ':' }

// scopeExtensions are the patterns that approved scope requests added to a feature's scope.
func (e *Engine) scopeExtensions(feature string) []string {
	ids := make([]string, 0)
	for id, a := range e.State.Approvals {
		if a.Kind == approval.KindRequest && (a.Status == approval.Approved || a.Status == approval.Consumed) {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	var out []string
	for _, id := range ids {
		r, err := e.readApproval(id)
		if err != nil || r.Request == nil || r.Request.Kind != request.Scope || r.Request.Feature != feature || !e.sealed(r) ||
			r.Decision == nil || !r.Decision.Approved {
			continue
		}
		for _, p := range r.Request.Paths {
			if !contains(out, p) {
				out = append(out, p)
			}
		}
	}
	return out
}

// withExtensions adds a feature's approved scope extensions to a declared scope. An empty scope stays empty: it
// places no limit.
func (e *Engine) withExtensions(scope []string, feature string) []string {
	if len(scope) == 0 || feature == "" {
		return scope
	}
	ext := e.scopeExtensions(feature)
	if len(ext) == 0 {
		return scope
	}
	out := append([]string{}, scope...)
	for _, p := range ext {
		if !contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

// outOfScope lists the paths that the scope does not cover, by the same rule as the guard (GR-SCOPE): the vault is
// always allowed, and an empty scope places no limit.
func outOfScope(scope, paths []string) []string {
	if len(scope) == 0 {
		return nil
	}
	var out []string
	for _, p := range paths {
		if p == brand.VaultDir || strings.HasPrefix(p, brand.VaultDir+"/") || core.GlobAny(scope, p) {
			continue
		}
		out = append(out, p)
	}
	return out
}
