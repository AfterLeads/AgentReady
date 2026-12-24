package engine

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/afterleads/agentready/internal/approval"
	"github.com/afterleads/agentready/internal/config"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/eventlog"
	"github.com/afterleads/agentready/internal/gitx"
	"github.com/afterleads/agentready/internal/lazy"
	"github.com/afterleads/agentready/internal/platform"
	"github.com/afterleads/agentready/internal/state"
)

// sealsDir holds the sealed acceptance tests: one record per feature and the content of its hidden tests.
const sealsDir = "records/seals/"

// SealedFile is one sealed acceptance test file.
type SealedFile struct {
	Path   string `json:"path"`
	Hash   string `json:"hash"`   // sha256 of the content
	Hidden bool   `json:"hidden"` // kept in the vault only: the implementer never sees it, it runs at 'tests run-sealed'
}

// SealRecord is the sealed acceptance tests of a feature, written by a reviewer session (the examiner) before or while
// the implementer works. The seal is an HMAC with the approval key, so the record cannot be edited unseen.
type SealRecord struct {
	V       int          `json:"v"`
	Feature string       `json:"feature"`
	Files   []SealedFile `json:"files"`
	By      string       `json:"by"`
	Model   string       `json:"model,omitempty"`
	At      string       `json:"at"`
	MAC     string       `json:"mac"`
}

func (r *SealRecord) mac(key []byte) string {
	c := *r
	c.MAC = ""
	b, _ := json.Marshal(c)
	m := hmac.New(sha256.New, key)
	m.Write(b)
	return hex.EncodeToString(m.Sum(nil))
}

// sealHash is the hash of a sealed file with its line endings made plain: a visible file is sealed from the working
// tree and checked in the commit, and on Windows with core.autocrlf the two differ in their line endings only.
func sealHash(b []byte) string {
	s := sha256.Sum256(bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n")))
	return hex.EncodeToString(s[:])
}

// readSeal reads the seal record of a feature: nil when it has none, an error when it cannot be trusted.
func (e *Engine) readSeal(feature string) (*SealRecord, error) {
	var r SealRecord
	ok, err := e.V.ReadJSON(sealsDir+feature+".json", &r)
	if err != nil || !ok {
		return nil, err
	}
	key, _, kerr := approval.LoadKey(e.approvalRoots(), false)
	if kerr != nil || !hmac.Equal([]byte(r.MAC), []byte(r.mac(key))) {
		return &r, core.M("AR-E0928", "{approval}", sealsDir+feature+".json")
	}
	return &r, nil
}

// SealView is the result of `tests seal`.
type SealView struct {
	Feature string       `json:"feature"`
	Files   []SealedFile `json:"files"`
	Removed []string     `json:"removed,omitempty"` // hidden tests taken out of the working tree
}

// TestsSeal seals acceptance test files of a feature, read from the working tree. Only a reviewer session (or a
// person without a session) may seal: the implementer must not choose the tests that judge its work. A visible file
// must then be at its path, unchanged, at the feature's head; a hidden one is kept in the vault and should be removed
// from the working tree, so that the implementer never reads it. Sealing a path again replaces it.
func (e *Engine) TestsSeal(feature string, paths []string, hidden bool) (*SealView, error) {
	if err := e.RequireRole("tests seal", "reviewer", "tester"); err != nil {
		return nil, err
	}
	s, err := e.LoadItems()
	if err != nil {
		return nil, err
	}
	f := s.Features[s.Resolve(feature)]
	if f == nil {
		return nil, notFound(feature, "feature", "run 'agentready plan show <plan>'")
	}
	if len(paths) == 0 {
		return nil, core.M("AR-E0002", "{arg}", "<path>", "{cmd}", "tests seal")
	}
	rec, err := e.readSeal(f.ID)
	if err != nil {
		return nil, err
	}
	if rec == nil {
		rec = &SealRecord{V: 1, Feature: f.ID}
	}
	rules := lazy.Rules{TestGlobs: e.Cfg.Tests.Globs}
	byPath := map[string]SealedFile{}
	for _, x := range rec.Files {
		byPath[x.Path] = x
	}
	contents := map[string][]byte{}
	for _, p := range paths {
		rel, abs, err := e.workPath(p)
		if err != nil {
			return nil, err
		}
		if !rules.IsTest(rel) {
			return nil, core.M("AR-E0005", "{value}", rel, "{name}", "<path>", "{reason}", "only test files can be sealed",
				"{allowed}", "files that tests.globs (or the built-in test patterns) name")
		}
		b, err := os.ReadFile(abs)
		if err != nil {
			return nil, core.M("AR-E0939", "{what}", rel, "{why}", "no such file in the working tree", "{do}", "write the test first, then seal it")
		}
		byPath[rel] = SealedFile{Path: rel, Hash: sealHash(b), Hidden: hidden}
		contents[rel] = b
	}
	rec.Files = rec.Files[:0]
	for _, p := range sortedKeys(byPath) {
		rec.Files = append(rec.Files, byPath[p])
	}
	a := e.Actor()
	rec.By, rec.Model, rec.At = a.Session, a.Model, e.Stamp()
	if rec.By == "" {
		rec.By = "human"
	}
	key, err := e.approvalKey(true)
	if err != nil {
		return nil, err
	}
	rec.MAC = rec.mac(key)
	err = e.Mutate("tests seal", func(t *Tx) error {
		for p, b := range contents {
			if byPath[p].Hidden {
				if err := e.V.Write(sealsDir+f.ID+"/files/"+p, b); err != nil {
					return err
				}
			}
		}
		if err := e.V.WriteJSON(sealsDir+f.ID+".json", rec); err != nil {
			return err
		}
		hiddenN := 0
		for _, x := range rec.Files {
			if x.Hidden {
				hiddenN++
			}
		}
		if err := t.Emit(eventlog.Event{Type: "tests.sealed", Subject: map[string]string{"feature": f.ID},
			Data: map[string]any{"files": len(rec.Files), "hidden": hiddenN, "paths": sortedKeys(contents)}}); err != nil {
			return err
		}
		t.Commit("tests seal " + f.ID + ": " + strings.Join(sortedKeys(contents), ", "))
		return nil
	})
	if err != nil {
		return nil, err
	}
	// A hidden test lives in the vault from now on: a copy left in the working tree would show it to the
	// implementer. Only a file git does not track is removed; a tracked one stays, as the project's own.
	view := &SealView{Feature: f.ID, Files: rec.Files}
	for p := range contents {
		if !byPath[p].Hidden {
			continue
		}
		if ok, _ := e.Work.Ok("--literal-pathspecs", "ls-files", "--error-unmatch", "--", p); ok {
			continue
		}
		if _, abs, err := e.workPath(p); err == nil && os.Remove(abs) == nil {
			view.Removed = append(view.Removed, p)
		}
	}
	sort.Strings(view.Removed)
	return view, nil
}

// sealedEvidence is what the verdict needs about a feature's sealed tests at head: how many there are, the visible
// ones the implementer changed or removed, and why the hidden ones do not count yet ("" when they do).
func (e *Engine) sealedEvidence(fs *state.Feature, feature, head string) (n int, touched []string, hidden string) {
	rec, err := e.readSeal(feature)
	if err != nil {
		return 0, []string{"the seal record of " + feature + " is broken: " + err.Error()}, ""
	}
	if rec == nil {
		return 0, nil, ""
	}
	hiddenN := 0
	for _, x := range rec.Files {
		if x.Hidden {
			hiddenN++
			continue
		}
		b, err := e.Repo.RunBytes(nil, "show", head+":"+x.Path)
		switch {
		case err != nil:
			touched = append(touched, x.Path+" (missing at head)")
		case sealHash(b) != x.Hash:
			touched = append(touched, x.Path)
		}
	}
	if hiddenN > 0 {
		switch r := fs.SealedRun; {
		case r == nil || r.Head != head:
			hidden = "the hidden sealed tests did not run at head ('agentready tests run-sealed " + feature + "')"
		case !r.Passed:
			hidden = "the hidden sealed tests fail at head (gate " + r.Failed + ")"
		}
	}
	return len(rec.Files), touched, hidden
}

// SealedRunView is the result of `tests run-sealed`.
type SealedRunView struct {
	Feature string `json:"feature"`
	Head    string `json:"head"`
	Hidden  int    `json:"hidden"`
	Passed  bool   `json:"passed"`
	Failed  string `json:"failed,omitempty"`
}

// TestsRunSealed copies the feature's hidden sealed tests into a fresh checkout of its head and runs the command gates
// of the feature profile there. The working tree never holds them.
func (e *Engine) TestsRunSealed(feature string) (*SealedRunView, error) {
	s, err := e.LoadItems()
	if err != nil {
		return nil, err
	}
	f := s.Features[s.Resolve(feature)]
	if f == nil {
		return nil, notFound(feature, "feature", "run 'agentready plan show <plan>'")
	}
	fs := e.State.Features[f.ID]
	if fs == nil || fs.Branch == "" {
		return nil, core.M("AR-E0817", "{id}", f.ID, "{n}", "1", "{conditions}", "the feature is not started: run 'agentready feature start "+f.ID+"'")
	}
	rec, err := e.readSeal(f.ID)
	if err != nil {
		return nil, err
	}
	head, _, err := e.Repo.RevParse("refs/heads/" + fs.Branch)
	if err != nil {
		return nil, err
	}
	v := &SealedRunView{Feature: f.ID, Head: head}
	var gates []config.Gate
	ids, _ := e.Cfg.ProfileGates("feature")
	for _, gid := range ids {
		if g, ok := e.Cfg.Gate(gid); ok && !strings.HasPrefix(g.Run, "builtin:") {
			gates = append(gates, g)
		}
	}
	if rec == nil || len(gates) == 0 {
		return nil, core.M("AR-E0201", "{problem}", f.ID+" has no hidden sealed tests or gate_profiles.feature has no command gate", "{where}",
			"a reviewer seals hidden tests with 'agentready tests seal --feature "+f.ID+" --hidden <path>'")
	}
	dir, cleanup, err := e.isolatedTree(head)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	var hidden []string
	for _, x := range rec.Files {
		if !x.Hidden {
			continue
		}
		b, err := os.ReadFile(e.V.Path(filepath.FromSlash(sealsDir + f.ID + "/files/" + x.Path)))
		if err != nil || sealHash(b) != x.Hash {
			return nil, core.M("AR-E0928", "{approval}", sealsDir+f.ID+"/files/"+x.Path)
		}
		dst := filepath.Join(dir, filepath.FromSlash(x.Path))
		if err := platform.MkdirAll(filepath.Dir(dst)); err != nil {
			return nil, err
		}
		if err := platform.WriteFile(dst, b, 0o644); err != nil {
			return nil, err
		}
		hidden = append(hidden, path.Clean(x.Path))
	}
	sort.Strings(hidden)
	v.Hidden = len(hidden)
	if v.Hidden == 0 {
		return nil, core.M("AR-E0201", "{problem}", f.ID+" has no hidden sealed tests", "{where}", "visible sealed tests run with every feature verify")
	}
	v.Passed = true
	for _, g := range gates {
		if r := e.mutantGate(g, dir); r != "" {
			v.Passed, v.Failed = false, r
			break
		}
	}
	err = e.Mutate("tests run-sealed", func(t *Tx) error {
		if err := t.Emit(eventlog.Event{Type: "tests.sealed.ran", Subject: map[string]string{"feature": f.ID},
			Data: map[string]any{"head": head, "hidden": v.Hidden, "passed": v.Passed, "failed": v.Failed}}); err != nil {
			return err
		}
		t.Commit("tests run-sealed " + f.ID + " at " + gitx.ShortOid(head))
		return nil
	})
	return v, err
}
