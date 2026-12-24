package engine

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/detect"
	"github.com/afterleads/agentready/internal/eventlog"
	"github.com/afterleads/agentready/internal/memory"
	"github.com/afterleads/agentready/internal/memory/secrets"
	"github.com/afterleads/agentready/internal/platform"
)

// MemoryInput is a new memory entry.
type MemoryInput struct {
	File       string   // memory-relative, e.g. CONVENTIONS.md or components/auth.md
	Section    string   // a "## " section of the file; default: the end of the file
	Title      string   // one line
	Body       string   // a few sentences
	Conf       string   // confidence class
	Src        string   // code:<path>, user:<ref>, doc:<path>, run:<id>, adr:<id> or session
	Tags       []string // free tags for the loading map and search
	Key        string   // optional single-valued fact name
	Review     string   // optional revalidation date
	Expires    string   // optional end date of a temporary fact
	Supersedes string   // the entry this one replaces
	By, At     string   // who established the fact and when, when it is not this session now (a promoted note)
}

// MemoryView is the memory as read from disk.
type MemoryView struct {
	Files    []string         `json:"files"`
	Entries  []memory.Entry   `json:"entries"`
	Problems []memory.Problem `json:"problems"`
}

func (e *Engine) memoryDir() string { return e.V.Path("memory") }

// MemoryFiles lists the Markdown files under memory/, memory-relative with forward slashes, sorted.
func (e *Engine) MemoryFiles() ([]string, error) {
	root := e.memoryDir()
	var out []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) && p == root {
				return filepath.SkipDir
			}
			return err
		}
		if !d.IsDir() && strings.HasSuffix(p, ".md") {
			rel, _ := filepath.Rel(root, p)
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		return nil, core.Internal(err)
	}
	sort.Strings(out)
	return out, nil
}

// LoadMemory parses every memory file.
func (e *Engine) LoadMemory() (*MemoryView, error) {
	files, err := e.MemoryFiles()
	if err != nil {
		return nil, err
	}
	v := &MemoryView{Files: files, Entries: []memory.Entry{}, Problems: []memory.Problem{}}
	for _, f := range files {
		if f == "INDEX.md" || f == "ACTIVE.md" || strings.HasPrefix(f, "history/") {
			continue // the history holds digests and superseded entries, which are no longer live
		}
		b, err := os.ReadFile(filepath.Join(e.memoryDir(), filepath.FromSlash(f)))
		if err != nil {
			return nil, core.Internal(err)
		}
		es, ps := memory.Parse(f, b)
		v.Entries = append(v.Entries, es...)
		v.Problems = append(v.Problems, ps...)
	}
	return v, nil
}

var memFileRE = regexp.MustCompile(`^(?:[A-Z][A-Z0-9-]*\.md|(?:components|integrations)/[a-z0-9][a-z0-9._-]*\.md)$`)

func (e *Engine) memoryTarget(file string) (string, error) {
	f := strings.TrimPrefix(filepath.ToSlash(filepath.Clean(file)), "memory/")
	switch {
	case f == "INDEX.md":
		return "", core.M("AR-E0610", "{file}", f, "{why}", "the index lists files and holds the loading map, not entries")
	case f == "ACTIVE.md":
		return "", core.M("AR-E0610", "{file}", f, "{why}", "it is generated from state at every checkpoint")
	case strings.HasPrefix(f, "history/"):
		return "", core.M("AR-E0610", "{file}", f, "{why}", "the history is written by 'session end' and 'memory supersede'")
	case !memFileRE.MatchString(f):
		return "", core.M("AR-E0610", "{file}", f, "{why}", "entries go in a standard file (PROJECT.md, CONVENTIONS.md, …) or in components/<name>.md or integrations/<name>.md, with a lower-case name")
	}
	return f, nil
}

func (e *Engine) checkEntryInput(in *MemoryInput) error {
	in.Title, in.Body = strings.TrimSpace(in.Title), strings.TrimSpace(in.Body)
	if in.Title == "" {
		return core.M("AR-E0709", "{what}", "memory add", "{need}", "--title", "{why}", "an entry's heading is its title", "{do}", "pass --title \"…\"")
	}
	if in.Conf == "" {
		return core.M("AR-E0709", "{what}", "memory add", "{need}", "--conf", "{why}", "every entry says how sure it is (AR-REQ-0606)", "{do}", "pass --conf with one of "+strings.Join(memory.Confidences, ", "))
	}
	if !memory.Valid(in.Conf, memory.Confidences) {
		return badValue(in.Conf, "confidence class", memory.Confidences)
	}
	if in.Src == "" {
		return core.M("AR-E0709", "{what}", "memory add", "{need}", "--src", "{why}", "every entry says where it comes from (AR-REQ-0605)", "{do}", "pass --src code:<path>, user:<reference>, doc:<path>, run:<id>, adr:<id> or session")
	}
	if k := memory.SourceKind(in.Src); !memory.Valid(k, memory.SourceKinds) || (k != "session" && !strings.Contains(in.Src, ":")) {
		return core.M("AR-E0703", "{value}", strconv.Quote(in.Src), "{what}", "source", "{allowed}", "code:<path>, user:<reference>, doc:<path>, run:<id>, adr:<id>, session")
	}
	for _, d := range []struct{ k, v string }{{"--review", in.Review}, {"--expires", in.Expires}} {
		if d.v != "" && !regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}$`).MatchString(d.v) {
			return core.M("AR-E0703", "{value}", strconv.Quote(d.v), "{what}", d.k+" date", "{allowed}", "YYYY-MM-DD")
		}
	}
	if max := e.Cfg.Memory.Budgets.EntryChars; max > 0 && len([]rune(in.Body)) > max {
		return core.M("AR-E0611", "{n}", strconv.Itoa(len([]rune(in.Body))), "{max}", strconv.Itoa(max))
	}
	for _, f := range secrets.Scan("memory", in.Title+"\n"+in.Body+"\n"+in.Src) {
		return core.M("AR-E0612", "{rule}", f.Rule)
	}
	return nil
}

// MemoryAdd writes a new entry with an identifier, provenance and confidence.
func (e *Engine) MemoryAdd(in MemoryInput) (*memory.Entry, error) {
	var out *memory.Entry
	err := e.Mutate("memory add", func(t *Tx) error {
		ents, err := e.addEntries(t, []MemoryInput{in})
		if err != nil {
			return err
		}
		out = &ents[0]
		t.Commit("memory add " + out.ID + " to " + out.File + ": " + out.Title)
		return nil
	})
	return out, err
}

func (e *Engine) addEntries(t *Tx, ins []MemoryInput) ([]memory.Entry, error) {
	var out []memory.Entry
	a := e.Actor()
	if err := e.reserveMemoryIDs(); err != nil {
		return nil, err
	}
	for _, in := range ins {
		f, err := e.memoryTarget(in.File)
		if err != nil {
			return nil, err
		}
		if err := e.checkEntryInput(&in); err != nil {
			return nil, err
		}
		id, err := e.alloc(core.KindMEM)
		if err != nil {
			return nil, err
		}
		tags := []string{}
		var vocab []string
		if ix, err := os.ReadFile(e.V.Path("memory", "INDEX.md")); err == nil {
			vocab = memory.ParseIndex(ix).Tags
		}
		for _, tg := range in.Tags {
			if tg = strings.ToLower(strings.TrimSpace(tg)); tg != "" {
				if vocab != nil && !memory.TagKnown(vocab, tg) {
					return nil, core.M("AR-E0614", "{tag}", tg, "{tags}", strings.Join(vocab, ", "))
				}
				tags = append(tags, tg)
			}
		}
		ent := memory.Entry{ID: id, Title: in.Title, Body: in.Body, File: f, Section: in.Section, Conf: in.Conf, Src: in.Src,
			At: e.Now().UTC().Format("2006-01-02"), By: e.ActorName(), Tool: a.Tool, Model: a.Model, Tags: tags, Key: in.Key,
			Review: in.Review, Expires: in.Expires, Supersedes: in.Supersedes}
		if in.By != "" {
			ent.By = in.By
		}
		if in.At != "" {
			ent.At = in.At
		}
		rel := "memory/" + f
		have, err := os.ReadFile(e.V.Path(filepath.FromSlash(rel)))
		if err != nil && !os.IsNotExist(err) {
			return nil, core.Internal(err)
		}
		if os.IsNotExist(err) { // a new component or integration file, listed in the index
			name := strings.TrimSuffix(filepath.Base(f), ".md")
			have = []byte("# " + name + "\n")
			ix, err := os.ReadFile(e.V.Path("memory", "INDEX.md"))
			if err != nil {
				return nil, core.Internal(err)
			}
			kind := "Component"
			if strings.HasPrefix(f, "integrations/") {
				kind = "Integration"
			}
			if err := e.V.Write("memory/INDEX.md", memory.AddToIndex(ix, f, kind+" knowledge: "+name)); err != nil {
				return nil, err
			}
		}
		if err := e.V.Write(rel, memory.Insert(have, in.Section, memory.Format(ent))); err != nil {
			return nil, err
		}
		if err := t.Emit(eventlog.Event{Type: "memory.added", Subject: map[string]string{"memory": id},
			Data: map[string]any{"file": f, "conf": ent.Conf, "src": memory.SourceKind(ent.Src)}}); err != nil {
			return nil, err
		}
		out = append(out, ent)
	}
	return out, nil
}

var memIDRE = regexp.MustCompile(`AR-MEM-[0-9]+`)

// reserveMemoryIDs raises the counter of memory entries above every identifier the memory files use, live or in the
// history, so that an entry written by hand or brought in with a copied file never gets its identifier again.
func (e *Engine) reserveMemoryIDs() error {
	files, err := e.MemoryFiles()
	if err != nil {
		return err
	}
	var ids []string
	for _, f := range files {
		b, err := os.ReadFile(filepath.Join(e.memoryDir(), filepath.FromSlash(f)))
		if err != nil {
			return core.Internal(err)
		}
		ids = append(ids, memIDRE.FindAllString(string(b), -1)...)
	}
	return e.V.Reserve(ids)
}

// MemoryFilter selects entries for memory list.
type MemoryFilter struct {
	File, Tag, Conf string
}

// MemoryList lists entries, optionally by file, tag or confidence.
func (e *Engine) MemoryList(f MemoryFilter) ([]memory.Entry, error) {
	v, err := e.LoadMemory()
	if err != nil {
		return nil, err
	}
	out := []memory.Entry{}
	for _, x := range v.Entries {
		if f.File != "" && x.File != strings.TrimPrefix(f.File, "memory/") {
			continue
		}
		if f.Conf != "" && x.Conf != f.Conf {
			continue
		}
		if f.Tag != "" && !contains(x.Tags, strings.ToLower(f.Tag)) {
			continue
		}
		out = append(out, x)
	}
	return out, nil
}

// MemoryLintReport is the result of memory lint.
type MemoryLintReport struct {
	Files    int              `json:"files"`
	Entries  int              `json:"entries"`
	Problems []memory.Problem `json:"problems"`
	Due      []memory.Problem `json:"due"` // due for review or expired: listed, not failing
}

func (e *Engine) memoryLintInput() (*MemoryView, memory.LintInput, error) {
	v, err := e.LoadMemory()
	if err != nil {
		return nil, memory.LintInput{}, err
	}
	in := memory.LintInput{Entries: v.Entries, Problems: v.Problems, Lines: map[string]int{}, Today: e.Now().UTC().Format("2006-01-02"),
		Budgets: memory.Budgets{FileLines: e.Cfg.Memory.Budgets.FileLines, EntryChars: e.Cfg.Memory.Budgets.EntryChars, IndexLines: e.Cfg.Memory.Budgets.IndexLines}}
	for _, f := range v.Files {
		b, err := os.ReadFile(filepath.Join(e.memoryDir(), filepath.FromSlash(f)))
		if err != nil {
			return nil, in, core.Internal(err)
		}
		in.Lines[f] = strings.Count(string(b), "\n")
		if f == "INDEX.md" {
			in.Index = b
		}
	}
	root := e.Work.Dir
	in.Path = func(p string) bool { return platform.Exists(filepath.Join(root, filepath.FromSlash(p))) }
	in.Memory = func(p string) bool { return platform.Exists(filepath.Join(e.memoryDir(), filepath.FromSlash(p))) }
	s, err := e.LoadItems()
	if err != nil {
		return nil, in, err
	}
	in.Item = func(id string) string {
		r := s.Resolve(id)
		if !s.Exists(r) {
			if _, ok := e.State.Items[r]; !ok {
				return "missing"
			}
		}
		if q, ok := s.Requirements[r]; ok && q.Status == "deprecated" {
			return "deprecated"
		}
		if sp, ok := s.Specs[r]; ok && sp.Status == "deprecated" {
			return "deprecated"
		}
		return ""
	}
	return v, in, nil
}

// MemoryLint runs every memory rule. Entries due for review or
// expired are listed without failing.
func (e *Engine) MemoryLint() (*MemoryLintReport, error) {
	v, in, err := e.memoryLintInput()
	if err != nil {
		return nil, err
	}
	r := memory.Lint(in)
	rep := &MemoryLintReport{Files: len(v.Files), Entries: len(v.Entries), Problems: r.Problems, Due: r.Due}
	if len(rep.Problems) > 0 {
		return rep, core.M("AR-E0613", "{n}", strconv.Itoa(len(rep.Problems)))
	}
	return rep, nil
}

// MemoryStats is the size of the memory against its budgets.
type MemoryStats struct {
	Files      []memory.FileStats `json:"files"`
	Entries    int                `json:"entries"`
	Lines      int                `json:"lines"`
	ByConf     map[string]int     `json:"by_conf"`
	IndexLines int                `json:"index_lines"`
	Budgets    memory.Budgets     `json:"budgets"`
	Over       []string           `json:"over"` // files above their line limit
	Due        int                `json:"due"`
}

// MemoryStats reports lines and entries per file, entries per confidence class and what is over budget.
func (e *Engine) MemoryStats() (*MemoryStats, error) {
	v, in, err := e.memoryLintInput()
	if err != nil {
		return nil, err
	}
	st := &MemoryStats{Files: []memory.FileStats{}, ByConf: map[string]int{}, Budgets: in.Budgets, Over: []string{}}
	per := map[string]*memory.FileStats{}
	for _, f := range v.Files {
		fs := &memory.FileStats{File: f, Lines: in.Lines[f], ByConf: map[string]int{}}
		switch {
		case f == "INDEX.md":
			fs.Limit = in.Budgets.IndexLines
			st.IndexLines = fs.Lines
		case f != "ACTIVE.md" && !strings.HasPrefix(f, "history/"):
			fs.Limit = in.Budgets.FileLines
		}
		if fs.Limit > 0 && fs.Lines > fs.Limit {
			st.Over = append(st.Over, f)
		}
		per[f] = fs
		st.Lines += fs.Lines
	}
	for _, x := range v.Entries {
		if fs := per[x.File]; fs != nil {
			fs.Entries++
			fs.ByConf[x.Conf]++
		}
		st.ByConf[x.Conf]++
		st.Entries++
	}
	for _, f := range v.Files {
		st.Files = append(st.Files, *per[f])
	}
	st.Due = len(memory.Lint(in).Due)
	return st, nil
}

// SeedReport is the result of memory seed.
type SeedReport struct {
	Added   []memory.Entry `json:"added"`
	Skipped []string       `json:"skipped"` // facts already in memory (by key) or without evidence that exists
	DryRun  bool           `json:"dry_run,omitempty"`
}

// MemorySeed turns what is known about an existing project into verified entries that cite its paths
// : languages, project types and the package manager from detection, the checks as conventions, the
// commit style from the history, and one component file per inventory capability with evidence. A fact whose key
// is already in memory is skipped, so seeding can be repeated.
func (e *Engine) MemorySeed(dry bool) (*SeedReport, error) {
	root := e.Work.Dir
	det := detect.Detect(root)
	if h, err := detect.AnalyseHistory(root, e.Now(), 90); err == nil {
		det.History = h // a project without git history seeds no commit style
	}
	s, err := e.LoadItems()
	if err != nil {
		return nil, err
	}
	v, err := e.LoadMemory()
	if err != nil {
		return nil, err
	}
	known := map[string]bool{}
	for _, x := range v.Entries {
		if x.Key != "" {
			known[x.Key] = true
		}
	}
	exists := func(p string) bool { return p != "" && platform.Exists(filepath.Join(root, filepath.FromSlash(p))) }
	ev := ""
	for _, p := range det.Evidence {
		if exists(p) {
			ev = p
			break
		}
	}
	rep := &SeedReport{Added: []memory.Entry{}, Skipped: []string{}, DryRun: dry}
	var ins []MemoryInput
	add := func(in MemoryInput) {
		if known[in.Key] {
			rep.Skipped = append(rep.Skipped, in.Key+": already in memory")
			return
		}
		known[in.Key] = true
		in.Conf = "verified"
		ins = append(ins, in)
	}
	if ev != "" && len(det.Languages) > 0 {
		add(MemoryInput{File: "PROJECT.md", Section: "Essentials", Title: "Languages: " + strings.Join(det.Languages, ", "),
			Body: "Detected from `" + ev + "`." + typesNote(det.Types), Src: "code:" + ev,
			Tags: []string{"stack"}, Key: "project.languages"})
	}
	if ev != "" && det.PackageManager != "" {
		add(MemoryInput{File: "CONVENTIONS.md", Section: "Code", Title: "Package manager: " + det.PackageManager,
			Body: "Use " + det.PackageManager + " for every package operation; its lockfile is the source of truth.",
			Src:  "code:" + ev, Tags: []string{"build", "deps"}, Key: "build.package_manager"})
	}
	if ev != "" && len(det.Gates) > 0 {
		var cmds []string
		for _, g := range det.Gates {
			cmds = append(cmds, g.ID+": `"+g.Run+"`")
		}
		add(MemoryInput{File: "CONVENTIONS.md", Section: "Tests", Title: "Checks to run before a commit",
			Body: strings.Join(cmds, "; ") + ".", Src: "code:" + ev, Tags: []string{"build", "tests"}, Key: "conventions.checks"})
	}
	if h := det.History; h != nil && h.Commits > 0 && h.CommitStyle != "" && exists(".git") {
		body := "Commit messages are " + h.CommitStyle + " (" + strconv.Itoa(int(h.Conventional*100+0.5)) + "% Conventional Commits over the last " + strconv.Itoa(h.Commits) + " commits)."
		if h.MergeStyle != "" {
			body += " Merges: " + h.MergeStyle + "."
		}
		add(MemoryInput{File: "CONVENTIONS.md", Section: "Commits and reviews", Title: "Commit style: " + h.CommitStyle,
			Body: body, Src: "code:.git", Tags: []string{"git"}, Key: "conventions.commit_style"})
	}
	for _, c := range s.Inventory {
		if c.Classification != "existing" && c.Classification != "partial" {
			continue
		}
		var paths []string
		for _, p := range c.Evidence {
			if exists(p) {
				paths = append(paths, "`"+p+"`")
			}
		}
		if len(paths) == 0 {
			rep.Skipped = append(rep.Skipped, c.ID+": no evidence path exists")
			continue
		}
		body := c.Capability + " is " + c.Classification + ". Evidence: " + strings.Join(paths, ", ") + "."
		if c.Notes != "" {
			body += " " + c.Notes
		}
		add(MemoryInput{File: "components/" + componentSlug(c.ID) + ".md", Title: c.Capability, Body: body,
			Src: "code:" + strings.Trim(paths[0], "`"), Tags: []string{"inventory", strings.ToLower(c.ID)}, Key: "inventory." + c.ID})
	}
	if dry {
		for _, in := range ins {
			rep.Added = append(rep.Added, memory.Entry{File: in.File, Title: in.Title, Body: in.Body, Conf: in.Conf, Src: in.Src, Key: in.Key, Tags: in.Tags})
		}
		return rep, nil
	}
	if len(ins) == 0 {
		return rep, nil
	}
	err = e.Mutate("memory seed", func(t *Tx) error {
		ents, err := e.addEntries(t, ins)
		if err != nil {
			return err
		}
		rep.Added = ents
		t.Commit("memory seed: " + strconv.Itoa(len(ents)) + " verified entries")
		return nil
	})
	return rep, err
}

// componentSlug turns CAP-SIGN-IN into sign-in.
func componentSlug(id string) string {
	s := strings.ToLower(strings.TrimPrefix(id, "CAP-"))
	s = regexp.MustCompile(`[^a-z0-9._-]+`).ReplaceAllString(s, "-")
	if s == "" || !regexp.MustCompile(`^[a-z0-9]`).MatchString(s) {
		s = "c" + s
	}
	return s
}

func typesNote(types []string) string {
	if len(types) == 0 {
		return ""
	}
	return " Project type: " + strings.Join(types, ", ") + "."
}
