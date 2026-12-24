package engine

import (
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/afterleads/agentready/internal/adapter"
	"github.com/afterleads/agentready/internal/config"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/eventlog"
	"github.com/afterleads/agentready/internal/platform"
	"github.com/afterleads/agentready/internal/toml"
)

// ImportChange is one AgentReady setting an import sets, and the setting it comes from.
type ImportChange struct {
	Key   string `json:"key"`
	Value string `json:"value"`
	From  string `json:"from"`
}

// ImportSkip is a setting an import does not carry over, and why.
type ImportSkip struct {
	From string `json:"from"`
	Why  string `json:"why"`
}

// ImportReport is what 'import repowill' would change, or changed with Written.
type ImportReport struct {
	Source  string         `json:"source"`
	Changes []ImportChange `json:"changes"`
	Skipped []ImportSkip   `json:"skipped"`
	Next    []string       `json:"next"`
	Written bool           `json:"written"`
}

// importer collects the changes of one import onto a copy of the configuration.
type importer struct {
	cfg config.Config
	rep *ImportReport
}

func (im *importer) set(key, from string, value any) {
	im.rep.Changes = append(im.rep.Changes, ImportChange{Key: key, Value: fmt.Sprint(value), From: from})
}

// setList replaces a list setting when the import changes it.
func (im *importer) setList(key, from string, dst *[]string, next []string) {
	if slices.Equal(*dst, next) {
		return
	}
	*dst = next
	im.set(key, from, strings.Join(next, ", "))
}

// setStr replaces a text setting when the import changes it.
func (im *importer) setStr(key, from string, dst *string, v string) {
	if *dst == v {
		return
	}
	*dst = v
	im.set(key, from, v)
}

func (im *importer) skip(from, why string) {
	im.rep.Skipped = append(im.rep.Skipped, ImportSkip{From: from, Why: why})
}

// get finds a dotted key in a TOML table.
func get(t map[string]any, key string) (any, bool) {
	var v any = t
	for _, k := range strings.Split(key, ".") {
		m, ok := v.(map[string]any)
		if !ok {
			return nil, false
		}
		if v, ok = m[k]; !ok {
			return nil, false
		}
	}
	return v, true
}

func getStr(t map[string]any, key string) string {
	v, _ := get(t, key)
	s, _ := v.(string)
	return s
}

func getInt(t map[string]any, key string) (int, bool) {
	v, _ := get(t, key)
	n, ok := v.(int64)
	return int(n), ok
}

func getBool(t map[string]any, key string) (bool, bool) {
	v, _ := get(t, key)
	b, ok := v.(bool)
	return b, ok
}

func getList(t map[string]any, key string) []string {
	v, _ := get(t, key)
	var out []string
	for _, x := range asList(v) {
		if s, ok := x.(string); ok && s != "" {
			out = append(out, s)
		}
	}
	return out
}

func asList(v any) []any {
	l, _ := v.([]any)
	return l
}

func getTables(t map[string]any, key string) []map[string]any {
	v, _ := get(t, key)
	var out []map[string]any
	for _, x := range asList(v) {
		if m, ok := x.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

// importDuration reads a RepoWill timeout ("90s", "10m", "1h" or a number of seconds) as seconds.
func importDuration(v any) (int, bool) {
	switch x := v.(type) {
	case int64:
		return int(x), x > 0
	case string:
		m := regexp.MustCompile(`^(\d+)\s*(s|m|h)?$`).FindStringSubmatch(strings.TrimSpace(x))
		if m == nil {
			return 0, false
		}
		n, _ := strconv.Atoi(m[1])
		return n * map[string]int{"": 1, "s": 1, "m": 60, "h": 3600}[m[2]], n > 0
	}
	return 0, false
}

// importBuiltins maps RepoWill's built-in check kinds to the AgentReady gates that do the same work.
var importBuiltins = map[string]string{"builtin:secrets": "builtin:secrets", "builtin:workflow-security": "builtin:workflows",
	"builtin:docs": "builtin:docs", "builtin:conflicts": "builtin:conflicts", "builtin:large-files": "builtin:files"}

// importStages maps the stages a RepoWill check runs at to AgentReady's gate profiles.
var importStages = map[string]string{"pre-commit": "task", "pre-push": "feature", "pre-merge": "merge", "ci": "merge", "agent-stop": "stop"}

// importAgents maps RepoWill's agent names to AgentReady's adapters.
var importAgents = map[string]string{"claude-code": "claude-code", "opencode": "opencode", "codex": "codex", "copilot": "copilot",
	"gemini": "gemini", "cursor": "cursor", "cline": "cline", "windsurf": "windsurf"}

// handledSections are the top-level parts of the rules file an import reads; every other part is reported.
var handledSections = map[string]string{"schema_version": "", "min_repowill_version": "", "project": "", "identity": "",
	"workflow": "", "protection": "", "gates": "", "waivers": "", "dependencies": "", "docs": "", "agents": "",
	"extends":  "profiles named in extends are not merged; import each one's settings by hand",
	"guards":   "AgentReady's guard has a fixed table that cannot be weakened; no setting chooses block or warn",
	"engine":   "AgentReady runs gates its own way; gates[].paths scopes them and checks.pre_commit picks the commit checks",
	"remote":   "AgentReady uses git.remote and the remote git has; hosting details are not recorded",
	"lock":     "AgentReady's approved policy already stops a change that weakens the rules",
	"settings": "not an AgentReady setting"}

// ImportRepoWill reads a RepoWill project's rules (<dir>/.repowill/policy.toml) and shows the AgentReady settings
// they map to; with write it applies them to config.yaml. It never deletes or changes the RepoWill files, and lists
// every setting it does not carry over.
func (e *Engine) ImportRepoWill(dir string, write bool) (*ImportReport, error) {
	if dir == "" {
		dir = e.Work.Dir
	} else if !filepath.IsAbs(dir) {
		dir = filepath.Join(e.Work.Dir, filepath.FromSlash(dir))
	}
	src := filepath.Join(dir, ".repowill", "policy.toml")
	b, err := platform.ReadFile(src, 4<<20)
	if err != nil {
		return nil, core.M("AR-E0987", "{path}", platform.ToSlash(src), "{why}", "it cannot be read: "+err.Error())
	}
	pol, err := toml.Parse(b)
	if err != nil {
		return nil, core.M("AR-E0987", "{path}", platform.ToSlash(src), "{why}", err.Error())
	}
	rel, _ := platform.Rel(e.Work.Dir, src)
	rep := &ImportReport{Source: platform.ToSlash(rel), Changes: []ImportChange{}, Skipped: []ImportSkip{}, Next: []string{}}
	im := &importer{cfg: e.Cfg, rep: rep}
	im.project(pol)
	im.identity(pol)
	im.workflow(pol)
	im.protection(pol)
	im.gates(pol)
	im.waivers(pol)
	im.dependencies(pol)
	im.docs(pol)
	im.agents(pol)
	keys := make([]string, 0, len(pol))
	for k := range pol {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		why, known := handledSections[k]
		switch {
		case !known:
			im.skip(k, "not a RepoWill setting AgentReady knows")
		case why != "":
			im.skip(k, why)
		}
	}
	for _, f := range []struct{ name, next string }{
		{"baseline.json", "the RepoWill baseline is not carried over: once the checks are set, 'agentready check accept --reason \"…\"' records today's findings"},
		{"local.toml", ".repowill/local.toml holds one computer's settings and is not read"},
	} {
		if platform.Exists(filepath.Join(dir, ".repowill", f.name)) {
			rep.Next = append(rep.Next, f.next)
		}
	}
	if err := im.cfg.Validate(); err != nil {
		return nil, err
	}
	if old, perr := e.approvedPolicy(); perr == nil && old != nil && len(rep.Changes) > 0 {
		// Only what the import itself weakens: a weakening config.yaml already holds is reported by doctor.
		already := config.Weakenings(*old, config.PolicyOf(e.Cfg))
		w := slices.DeleteFunc(config.Weakenings(*old, config.PolicyOf(im.cfg)), func(x string) bool { return slices.Contains(already, x) })
		if len(w) > 0 {
			rep.Next = append(rep.Next, "this weakens the approved policy ("+strings.Join(w, "; ")+"): once written, work stops until a human approves 'agentready request policy --reason \"…\"', or 'agentready undo' puts the earlier config.yaml back")
		}
	}
	if !write || len(rep.Changes) == 0 {
		return rep, nil
	}
	if e.State.Policy == nil {
		// No policy is adopted yet (init leaves it to the first change): this change, which a person confirmed, adopts
		// the configuration it writes, not the one it replaces, or the import would leave config.yaml weaker than the
		// policy it adopted itself and stop all work.
		e.policyNext = &im.cfg
		defer func() { e.policyNext = nil }()
	}
	err = e.Mutate("import repowill", func(t *Tx) error {
		saved, err := e.saveForUndo("config.yaml")
		if err != nil {
			return err
		}
		out := RenderConfig(im.cfg)
		if err := e.V.Write("config.yaml", out); err != nil {
			return err
		}
		if err := t.Emit(eventlog.Event{Type: "config.imported", Subject: map[string]string{},
			Data: map[string]any{"source": rep.Source, "changes": len(rep.Changes), "skipped": len(rep.Skipped), "previous": saved, "sha": sha256Hex(out)}}); err != nil {
			return err
		}
		t.Commit("config: imported " + itoa(len(rep.Changes)) + " settings from " + rep.Source)
		return nil
	})
	if err != nil {
		return nil, err
	}
	rep.Written = true
	e.Cfg = im.cfg
	return rep, nil
}

func (im *importer) project(p map[string]any) {
	if n := getStr(p, "project.name"); n != "" && n != im.cfg.Project.Name {
		im.cfg.Project.Name = n
		im.set("project.name", "project.name", n)
	}
}

func (im *importer) identity(p map[string]any) {
	var ids []string
	add := func(name, email string) {
		switch {
		case name != "" && email != "":
			ids = append(ids, name+" <"+email+">")
		case email != "":
			ids = append(ids, email)
		}
	}
	add(getStr(p, "identity.name"), getStr(p, "identity.email"))
	for _, a := range getTables(p, "identity.allowed") {
		add(getStr(a, "name"), getStr(a, "email"))
	}
	if getStr(p, "identity.name") != "" && getStr(p, "identity.email") == "" {
		im.skip("identity.name", "AgentReady checks commit identities by email; a name alone is not carried over")
	}
	if len(ids) > 0 && getStr(p, "identity.enforce") != "off" {
		im.setList("git.commit.identity.allowed", "identity", &im.cfg.Git.Commit.Identity.Allowed, union(im.cfg.Git.Commit.Identity.Allowed, ids))
		if c, ok := getBool(p, "identity.check_committer"); ok && c != im.cfg.Git.Commit.Identity.Committer {
			im.cfg.Git.Commit.Identity.Committer = c
			im.set("git.commit.identity.committer", "identity.check_committer", c)
		}
	}
	if getStr(p, "identity.enforce") == "warn" {
		im.skip("identity.enforce", "AgentReady's identity check blocks; there is no warn-only mode")
	}
	if s := getStr(p, "identity.signing"); s != "" && s != im.cfg.Git.Commit.Signing {
		if slices.Contains([]string{"off", "any", "ssh", "gpg"}, s) {
			im.cfg.Git.Commit.Signing = s
			im.set("git.commit.signing", "identity.signing", s)
		}
	}
}

func (im *importer) workflow(p map[string]any) {
	branches := getList(p, "workflow.protected_branches")
	if m := getStr(p, "workflow.main_branch"); m != "" {
		branches = union([]string{m}, branches)
	}
	if len(branches) > 0 {
		im.setList("git.protected_branches", "workflow.protected_branches", &im.cfg.Git.ProtectedBranches, union(im.cfg.Git.ProtectedBranches, branches))
	}
	switch mode := getStr(p, "workflow.branch_naming.mode"); {
	case mode == "off":
		im.skip("workflow.branch_naming", "branch naming is off in RepoWill; git.branch_pattern is left as it is")
	case getStr(p, "workflow.branch_naming.pattern") != "":
		im.setStr("git.branch_pattern", "workflow.branch_naming.pattern", &im.cfg.Git.BranchPattern, getStr(p, "workflow.branch_naming.pattern"))
	case len(getList(p, "workflow.branch_naming.types")) > 0:
		types := getList(p, "workflow.branch_naming.types")
		im.setStr("git.branch_pattern", "workflow.branch_naming.types", &im.cfg.Git.BranchPattern,
			"^("+strings.Join(types, "|")+")/[a-z0-9][a-z0-9._-]*(/[a-z0-9][a-z0-9._-]*)*$")
	}
	if len(getList(p, "workflow.branch_naming.exceptions")) > 0 {
		im.skip("workflow.branch_naming.exceptions", "git.branch_pattern is one pattern; fold the exceptions into it by hand")
	}
	switch getStr(p, "workflow.commits.convention") {
	case "conventional":
		im.setStr("git.commit.style", "workflow.commits.convention", &im.cfg.Git.Commit.Style, "conventional")
		if types := getList(p, "workflow.commits.types"); len(types) > 0 {
			im.setList("git.commit.types", "workflow.commits.types", &im.cfg.Git.Commit.Types, types)
		}
	case "custom":
		if re := getStr(p, "workflow.commits.custom_pattern"); re != "" {
			im.setStr("git.commit.style", "workflow.commits.convention", &im.cfg.Git.Commit.Style, "regex")
			im.setStr("git.commit.regex", "workflow.commits.custom_pattern", &im.cfg.Git.Commit.Regex, re)
		}
	case "free":
		im.skip("workflow.commits.convention", "AgentReady checks commit headers as conventional commits or with a pattern; free style has neither")
	}
	if n, ok := getInt(p, "workflow.commits.subject_max"); ok && n > 0 && n != im.cfg.Git.Commit.HeaderMax {
		im.cfg.Git.Commit.HeaderMax = n
		im.set("git.commit.header_max", "workflow.commits.subject_max", n)
	}
	for _, tr := range getList(p, "workflow.commits.required_trailers") {
		if strings.EqualFold(tr, "Signed-off-by") {
			if !im.cfg.Git.Commit.Signoff {
				im.cfg.Git.Commit.Signoff = true
				im.set("git.commit.signoff", "workflow.commits.required_trailers", true)
			}
		} else {
			im.skip("workflow.commits.required_trailers", "only Signed-off-by is carried over (git.commit.signoff); "+tr+" is not")
		}
	}
	for _, k := range []string{"scopes", "require_scope", "require_body_for", "require_issue_ref"} {
		if v, ok := get(p, "workflow.commits."+k); ok && (v == true || len(asList(v)) > 0) {
			im.skip("workflow.commits."+k, "AgentReady's commit rules have no such setting")
		}
	}
	if getStr(p, "workflow.commits.atomic") == "off" {
		if im.cfg.Git.Commit.Atomic.MaxFiles != 0 || im.cfg.Git.Commit.Atomic.MaxLines != 0 {
			im.cfg.Git.Commit.Atomic.MaxFiles, im.cfg.Git.Commit.Atomic.MaxLines = 0, 0
			im.set("git.commit.atomic", "workflow.commits.atomic", "no limits")
		}
	} else {
		if n, ok := getInt(p, "workflow.commits.atomic_max_files"); ok && n != im.cfg.Git.Commit.Atomic.MaxFiles {
			im.cfg.Git.Commit.Atomic.MaxFiles = n
			im.set("git.commit.atomic.max_files", "workflow.commits.atomic_max_files", n)
		}
		if n, ok := getInt(p, "workflow.commits.atomic_max_lines"); ok && n != im.cfg.Git.Commit.Atomic.MaxLines {
			im.cfg.Git.Commit.Atomic.MaxLines = n
			im.set("git.commit.atomic.max_lines", "workflow.commits.atomic_max_lines", n)
		}
	}
	if a := getStr(p, "workflow.merge.after_merge"); a != "" {
		v := "archive"
		if a == "keep" {
			v = "keep"
		}
		if v != im.cfg.Git.Merge.AfterMerge {
			im.cfg.Git.Merge.AfterMerge = v
			im.set("git.merge.after_merge", "workflow.merge.after_merge", v)
		}
	}
	if s := getStr(p, "workflow.merge.strategy"); s != "" && s != "no-ff" {
		im.skip("workflow.merge.strategy", "AgentReady always merges with a merge commit")
	}
	if re := getStr(p, "workflow.tags.pattern"); re != "" && re != im.cfg.Git.Tags.Release {
		im.cfg.Git.Tags.Release = re
		im.set("git.tags.release", "workflow.tags.pattern", re)
	}
}

func (im *importer) protection(p map[string]any) {
	var pats []string
	for _, pp := range getTables(p, "protection.protected_paths") {
		if pat := getStr(pp, "pattern"); pat != "" {
			pats = append(pats, pat)
			if getStr(pp, "mode") == "warn" {
				im.skip("protection.protected_paths."+getStr(pp, "id"), "AgentReady protects "+pat+" fully; there is no warn-only protection")
			}
		}
	}
	im.setList("guard.protected_paths", "protection.protected_paths", &im.cfg.Guard.ProtectedPaths, union(im.cfg.Guard.ProtectedPaths, pats))
	for _, k := range []string{"delete", "policy", "snapshots", "integrity"} {
		if _, ok := get(p, "protection."+k); ok {
			im.skip("protection."+k, "AgentReady's guard and hooks cover this with fixed rules; there is no setting to carry over")
		}
	}
}

func (im *importer) gates(p map[string]any) {
	for _, g := range getTables(p, "gates") {
		id, uses := getStr(g, "id"), getStr(g, "uses")
		from := "gates." + id
		if id == "" {
			im.skip("gates", "a gate without an id is not carried over")
			continue
		}
		if getStr(g, "mode") == "off" || getStr(g, "trigger") == "manual" {
			im.skip(from, "it is off or manual in RepoWill")
			continue
		}
		run := getStr(g, "with.run")
		if b, ok := importBuiltins[uses]; ok && run == "" {
			run = b
		}
		if run == "" {
			im.skip(from, "its kind ("+uses+") has no AgentReady gate and it names no command")
			continue
		}
		if slices.ContainsFunc(im.cfg.Gates, func(x config.Gate) bool { return x.ID == id }) {
			im.skip(from, "a gate with this id is already in config.yaml and is kept")
			continue
		}
		gate := config.Gate{ID: id, Run: run, Tags: getList(g, "tags"), Paths: getList(g, "paths.include")}
		if gate.Tags == nil {
			gate.Tags = []string{}
		}
		if v, ok := get(g, "timeout"); ok {
			if s, ok := importDuration(v); ok {
				gate.Timeout = s
			}
		}
		if gate.Timeout == 0 {
			gate.Timeout = 600
		}
		if len(getList(g, "paths.exclude")) > 0 {
			im.skip(from+".paths.exclude", "gate paths list only the files that start a gate; the excluded ones are not carried over")
		}
		if getStr(g, "mode") == "warn" {
			im.skip(from+".mode", "a gate in AgentReady blocks; this one only warned in RepoWill")
		}
		im.cfg.Gates = append(slices.Clone(im.cfg.Gates), gate)
		im.set("gates."+id, from, run)
		for _, st := range getList(g, "stages") {
			prof, ok := importStages[st]
			if !ok {
				continue
			}
			gp := &im.cfg.GateProfiles
			list := map[string]*[]string{"task": &gp.Task, "feature": &gp.Feature, "merge": &gp.Merge, "stop": &gp.Stop}[prof]
			if !slices.Contains(*list, id) {
				*list = append(slices.Clone(*list), id)
				im.set("gate_profiles."+prof, from+".stages", strings.Join(*list, ", "))
			}
		}
	}
}

func (im *importer) waivers(p map[string]any) {
	for _, w := range getTables(p, "waivers") {
		from := "waivers." + getStr(w, "id")
		target, ok := strings.CutPrefix(getStr(w, "target"), "gates.")
		if !ok {
			im.skip(from, "only exceptions to checks are carried over; this one is to "+getStr(w, "target"))
			continue
		}
		check := ""
		for _, g := range getTables(p, "gates") {
			if getStr(g, "id") == target {
				check = importBuiltins[getStr(g, "uses")]
			}
		}
		if !slices.Contains(config.CheckGates, check) {
			im.skip(from, "it excuses "+target+", which is not one of AgentReady's checks")
			continue
		}
		x := config.CheckException{Check: check, Paths: getList(w, "paths"), Until: getStr(w, "expires"), Reason: getStr(w, "reason")}
		if len(x.Paths) == 0 || x.Until == "" || x.Reason == "" {
			im.skip(from, "an exception needs paths, an end date and a reason")
			continue
		}
		if slices.ContainsFunc(im.cfg.Checks.Exceptions, func(y config.CheckException) bool {
			return y.Check == x.Check && y.Until == x.Until && slices.Equal(y.Paths, x.Paths)
		}) {
			continue
		}
		im.cfg.Checks.Exceptions = append(slices.Clone(im.cfg.Checks.Exceptions), x)
		im.set("checks.exceptions", from, check+" until "+x.Until)
	}
}

func (im *importer) dependencies(p map[string]any) {
	d := &im.cfg.Deps
	if l := getList(p, "dependencies.licenses.allowed"); len(l) > 0 {
		im.setList("deps.licences", "dependencies.licenses.allowed", &d.Licences, union(d.Licences, l))
	}
	if len(getList(p, "dependencies.licenses.denied")) > 0 {
		im.skip("dependencies.licenses.denied", "deps.licences lists the allowed licences; a licence not on it is already refused")
	}
	for _, k := range []struct {
		from string
		to   *[]string
		key  string
	}{{"dependencies.lookalike.protect", &d.LookalikeProtect, "deps.lookalike_protect"}, {"dependencies.lookalike.ignore", &d.LookalikeIgnore, "deps.lookalike_ignore"}} {
		if l := getList(p, k.from); len(l) > 0 {
			im.setList(k.key, k.from, k.to, union(*k.to, l))
		}
	}
	if n, ok := getInt(p, "dependencies.versions.min_release_age_days"); ok && n != d.MinReleaseDays {
		d.MinReleaseDays = n
		im.set("deps.min_release_days", "dependencies.versions.min_release_age_days", n)
	}
	if len(getList(p, "dependencies.vulnerabilities.vex_files")) > 0 {
		im.skip("dependencies.vulnerabilities.vex_files", "write each statement that applies as a deps.vex entry")
	}
	for _, k := range []string{"network", "malicious", "risk", "sources"} {
		if _, ok := get(p, "dependencies."+k); ok {
			im.skip("dependencies."+k, "AgentReady makes no network calls; 'deps check' with deps.advisories and 'deps review' cover this offline")
		}
	}
}

func (im *importer) docs(p map[string]any) {
	dc := &im.cfg.Docs
	if l := getList(p, "docs.required"); len(l) > 0 {
		im.setList("docs.required", "docs.required", &dc.Required, union(dc.Required, l))
	}
	if n, ok := getInt(p, "docs.staleness_days"); ok && n != dc.StaleDays {
		dc.StaleDays = n
		im.set("docs.stale_days", "docs.staleness_days", n)
	}
	if s := getStr(p, "docs.staleness_key"); s != "" && s != dc.StaleKey {
		dc.StaleKey = s
		im.set("docs.stale_key", "docs.staleness_key", s)
	}
	if s := getStr(p, "docs.not_needed_trailer"); s != "" && s != dc.NotNeeded {
		dc.NotNeeded = s
		im.set("docs.not_needed_trailer", "docs.not_needed_trailer", s)
	}
	for _, c := range getTables(p, "docs.coupling") {
		cp := config.Coupling{When: getList(c, "when_changed"), Need: getList(c, "require_changed")}
		if len(cp.When) > 0 && len(cp.Need) > 0 && !slices.ContainsFunc(dc.Coupling, func(x config.Coupling) bool {
			return slices.Equal(x.When, cp.When) && slices.Equal(x.Need, cp.Need)
		}) {
			dc.Coupling = append(slices.Clone(dc.Coupling), cp)
			im.set("docs.coupling", "docs.coupling", strings.Join(cp.When, ", ")+" needs "+strings.Join(cp.Need, ", "))
		}
	}
	if f := getStr(p, "docs.changelog.file"); f != "" && f != dc.Changelog.File && getStr(p, "docs.changelog.mode") != "off" {
		dc.Changelog.File = f
		im.set("docs.changelog.file", "docs.changelog.file", f)
	}
	if l := getList(p, "docs.changelog.require_for"); len(l) > 0 && getStr(p, "docs.changelog.mode") != "off" {
		im.setList("docs.changelog.types", "docs.changelog.require_for", &dc.Changelog.Types, l)
	}
}

func (im *importer) agents(p map[string]any) {
	for _, a := range getList(p, "agents.enabled") {
		name, ok := importAgents[a]
		if _, known := adapter.LookupTool(name); !ok || !known {
			if a != "generic" {
				im.skip("agents.enabled", a+" has no AgentReady adapter")
			}
			continue
		}
		if !slices.Contains(im.cfg.Adapters.Installed, name) {
			im.rep.Next = append(im.rep.Next, "agentready adapter install "+name)
		}
	}
	if b, ok := getBool(p, "agents.mcp.require_pinned"); ok && b && !im.cfg.Guard.RequireMCPPins {
		im.cfg.Guard.RequireMCPPins = true
		im.set("guard.require_mcp_pins", "agents.mcp.require_pinned", true)
	}
	for _, k := range []string{"guard", "stop_check", "parallel", "checkpoints", "trace", "activity", "claude_code"} {
		if _, ok := get(p, "agents."+k); ok {
			im.skip("agents."+k, "AgentReady's adapters set this up when they are installed; there is no setting to carry over")
		}
	}
}
