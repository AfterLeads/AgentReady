package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"strconv"
	"strings"

	"github.com/afterleads/agentready/internal/config"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/eventlog"
	"github.com/afterleads/agentready/internal/gitx"
)

// UndoEntry is one recorded change that has an inverse: what it was, and whether undoing it is possible now.
type UndoEntry struct {
	Seq      int64  `json:"seq"`
	Type     string `json:"type"`
	At       string `json:"at"`
	What     string `json:"what"`
	Undoable bool   `json:"undoable"`
	Why      string `json:"why,omitempty"` // why it cannot be undone now
	Human    bool   `json:"human"`         // undoing it needs a person at the terminal
	UndoneBy int64  `json:"undone_by,omitempty"`
	Undoes   int64  `json:"undoes,omitempty"` // for an undo: the change it reversed
	Redo     bool   `json:"redo,omitempty"`   // an undo of an undo: the change done again
	Target   string `json:"target,omitempty"` // the vault file an undo puts back, for a file change
	restore  string // the vault-relative copy that undoing it puts back
}

// Next reports whether a plain 'undo' may pick the entry: a change, or a change done again, that is not undone yet.
func (u UndoEntry) Next() bool { return (u.Type != "undo.done" || u.Redo) && u.UndoneBy == 0 }

// UndoResult is the outcome of an undo.
type UndoResult struct {
	Undid int64  `json:"undid"`
	What  string `json:"what"`
	Seq   int64  `json:"seq"` // the undo's own entry, which can itself be undone
}

// inverse is what undoing a change does: move a branch back, or put a vault file back.
type inverse struct {
	kind   string // "ref" or "file"
	target string // the ref, or the vault-relative file
	from   string // what it must be now: the ref's commit, or the file's SHA-256
	to     string // what it becomes: a commit, or the vault-relative copy to restore
	human  bool
	what   string
}

// inverseOf returns the inverse a change recorded, if it has one.
func inverseOf(ev eventlog.Event) (inverse, bool) {
	switch ev.Type {
	case "feature.updated":
		if ev.Str("commit") == "" || ev.Str("before") == "" {
			return inverse{}, false
		}
		return inverse{kind: "ref", target: "refs/heads/" + ev.Str("branch"), from: ev.Str("commit"), to: ev.Str("before"),
			what: "the update of " + ev.Subject["feature"] + " from " + ev.Str("target") + " (" + ev.Str("branch") + " back to " + gitx.ShortOid(ev.Str("before")) + ")"}, true
	case "config.imported":
		if ev.Str("previous") == "" || ev.Str("sha") == "" {
			return inverse{}, false
		}
		return inverse{kind: "file", target: "config.yaml", from: ev.Str("sha"), to: ev.Str("previous"), human: true,
			what: "the import of the RepoWill rules into config.yaml"}, true
	case "config.saved":
		if ev.Str("previous") == "" || ev.Str("sha") == "" {
			return inverse{}, false
		}
		return inverse{kind: "file", target: "config.yaml", from: ev.Str("sha"), to: ev.Str("previous"), human: true,
			what: configEntryWhat(ev)}, true
	case "checkpoint.restored":
		if ev.Str("backup") == "" || ev.Str("tree") == "" {
			return inverse{}, false
		}
		return inverse{kind: "checkpoint", target: ev.Str("worktree"), from: ev.Str("tree"), to: ev.Str("backup"),
			what: "the restore of " + ev.Subject["checkpoint"] + " (files back as " + ev.Str("backup") + " holds them)"}, true
	case "undo.done":
		b, _ := ev.Data["human"].(bool)
		return inverse{kind: ev.Str("kind"), target: ev.Str("target"), from: ev.Str("from"), to: ev.Str("to"), human: b,
			what: "the undo of " + ev.Str("what")}, ev.Str("kind") != ""
	}
	return inverse{}, false
}

// UndoList lists the newest changes that have an inverse, newest first, at most n.
func (e *Engine) UndoList(n int) ([]UndoEntry, error) {
	type rec struct {
		ev  eventlog.Event
		inv inverse
	}
	var recs []rec
	undoneBy := map[int64]int64{}
	isUndo := map[int64]bool{}
	err := e.Log.Each(func(ev eventlog.Event) error {
		isUndo[ev.Seq] = ev.Type == "undo.done"
		if ev.Type == "undo.done" {
			if s, err := strconv.ParseInt(ev.Str("undoes"), 10, 64); err == nil {
				undoneBy[s] = ev.Seq
			}
		}
		if inv, ok := inverseOf(ev); ok {
			recs = append(recs, rec{ev, inv})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	out := []UndoEntry{}
	for i := len(recs) - 1; i >= 0 && len(out) < n; i-- {
		r := recs[i]
		u := UndoEntry{Seq: r.ev.Seq, Type: r.ev.Type, At: r.ev.TS, What: r.inv.what, Human: r.inv.human || e.protectedRef(r.inv), UndoneBy: undoneBy[r.ev.Seq]}
		if r.inv.kind == "file" {
			u.Target, u.restore = r.inv.target, r.inv.to
		}
		if r.ev.Type == "undo.done" {
			u.Undoes, _ = strconv.ParseInt(r.ev.Str("undoes"), 10, 64)
			u.Redo = isUndo[u.Undoes]
		}
		switch {
		case u.UndoneBy != 0:
			u.Why = "already undone by entry " + strconv.FormatInt(u.UndoneBy, 10)
		default:
			u.Why = e.blocked(r.inv)
		}
		u.Undoable = u.Why == ""
		out = append(out, u)
	}
	return out, nil
}

func (e *Engine) protectedRef(inv inverse) bool {
	return inv.kind == "ref" && e.protected(strings.TrimPrefix(inv.target, "refs/heads/"))
}

// blocked says why an inverse cannot be applied now, or "" when it can: the branch or file must be exactly as the
// change left it, so later work is never thrown away.
func (e *Engine) blocked(inv inverse) string {
	switch inv.kind {
	case "ref":
		now, ok, err := e.Repo.RevParse(inv.target)
		switch {
		case err != nil:
			return firstLine(err.Error())
		case !ok:
			return strings.TrimPrefix(inv.target, "refs/heads/") + " no longer exists"
		case now != inv.from:
			return strings.TrimPrefix(inv.target, "refs/heads/") + " has moved since (now " + gitx.ShortOid(now) + ")"
		}
		if _, ok, _ := e.Repo.RevParse(inv.to + "^{commit}"); !ok {
			return "the commit " + gitx.ShortOid(inv.to) + " is no longer in the repository"
		}
	case "file":
		b, err := os.ReadFile(e.V.Path(inv.target))
		if err != nil {
			return inv.target + " cannot be read"
		}
		if sha256Hex(b) != inv.from {
			return inv.target + " has changed since"
		}
		if _, err := os.Stat(e.V.Path(inv.to)); err != nil {
			return "the saved copy " + inv.to + " is missing"
		}
	case "checkpoint":
		if wt := e.WorktreeName(); inv.target != wt {
			return "it was done in the worktree " + inv.target + "; run the undo there"
		}
		ck, err := e.loadCheckpoint(inv.to)
		if err != nil || ck.WIPCommit == "" {
			return "the checkpoint " + inv.to + " is missing"
		}
		if head, err := e.Work.Head(); err != nil || head != ck.Head {
			return "the worktree is no longer at " + gitx.ShortOid(ck.Head)
		}
		tree, err := e.workTreeTree()
		if err != nil {
			return firstLine(err.Error())
		}
		if tree != inv.from {
			return "files have changed since"
		}
	default:
		return "this kind of change has no inverse"
	}
	return ""
}

// Undo reverses one recorded change; seq 0 means the newest change (or change done again) that is not undone yet.
// The undo is an entry of its own, so undoing it does the change again. Whether a person must confirm is the
// caller's to check (UndoEntry.Human).
func (e *Engine) Undo(seq int64) (*UndoResult, error) {
	list, err := e.UndoList(1 << 30)
	if err != nil {
		return nil, err
	}
	var pick *UndoEntry
	for i := range list {
		u := &list[i]
		if (seq == 0 && u.Next()) || u.Seq == seq {
			pick = u
			break
		}
	}
	if pick == nil {
		if seq == 0 {
			return nil, core.M("AR-E0980")
		}
		return nil, core.M("AR-E0988", "{what}", "entry "+strconv.FormatInt(seq, 10), "{why}", "it is not a change that can be undone")
	}
	if !pick.Undoable {
		return nil, core.M("AR-E0988", "{what}", pick.What, "{why}", pick.Why)
	}
	var ev eventlog.Event
	_ = e.Log.Each(func(x eventlog.Event) error {
		if x.Seq == pick.Seq {
			ev = x
		}
		return nil
	})
	inv, _ := inverseOf(ev)
	res := &UndoResult{Undid: pick.Seq, What: inv.what}
	var lazySwitch *eventlog.Event // putting back config.yaml can switch Lazy mode
	if inv.kind == "file" && inv.target == "config.yaml" {
		// The policy check judges the configuration the undo restores: putting back a stronger config.yaml is how a
		// weakening is undone, so the weakening must not refuse it. A restored file that weakens is still refused.
		if b, rerr := os.ReadFile(e.V.Path(inv.to)); rerr == nil {
			if next, perr := config.Parse(b); perr == nil {
				e.policyNext = &next
				defer func() { e.policyNext = nil }()
				lazySwitch = e.lazySwitchEvent(next, "undo")
			}
		}
	}
	err = e.Mutate("undo", func(t *Tx) error {
		if why := e.blocked(inv); why != "" { // nothing may have moved since the list was read
			return core.M("AR-E0988", "{what}", inv.what, "{why}", why)
		}
		back := inverse{kind: inv.kind, target: inv.target, human: inv.human}
		switch inv.kind {
		case "ref":
			if err := e.moveRef(inv); err != nil {
				return err
			}
			back.from, back.to = inv.to, inv.from
		case "file":
			saved, err := e.saveForUndo(inv.target)
			if err != nil {
				return err
			}
			b, err := os.ReadFile(e.V.Path(inv.to))
			if err != nil {
				return err
			}
			if err := e.V.Write(inv.target, b); err != nil {
				return err
			}
			back.from, back.to = sha256Hex(b), saved
			if lazySwitch != nil {
				if err := t.Emit(*lazySwitch); err != nil {
					return err
				}
			}
		case "checkpoint":
			ck, err := e.loadCheckpoint(inv.to)
			if err != nil {
				return err
			}
			res, _, tree, err := e.putBack(t, e.SessionID(), ck)
			if err != nil {
				return err
			}
			back.from, back.to = tree, res.Backup
		}
		if err := t.Emit(eventlog.Event{Type: "undo.done", Subject: map[string]string{}, Data: map[string]any{
			"undoes": strconv.FormatInt(pick.Seq, 10), "kind": back.kind, "target": back.target, "from": back.from, "to": back.to,
			"human": back.human, "what": strings.TrimPrefix(inv.what, "the undo of ")}}); err != nil {
			return err
		}
		t.Commit("undo: " + inv.what)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if last, ok, _ := e.Log.LastEvent(); ok {
		res.Seq = last.Seq
	}
	return res, nil
}

// moveRef puts a branch back. A branch checked out in a worktree is reset there with --keep, which keeps local
// changes and refuses when they would be lost; any other branch moves only if it still points where it did.
func (e *Engine) moveRef(inv inverse) error {
	if wt := e.checkedOutIn(inv.target); wt != "" {
		if _, err := (gitx.Repo{Dir: wt}).Run("reset", "--keep", "--quiet", inv.to); err != nil {
			return core.M("AR-E0988", "{what}", inv.what, "{why}", firstLine(gitx.Wrap(err).Error()))
		}
		return nil
	}
	return e.Repo.UpdateRef(inv.target, inv.to, inv.from, "agentready: undo")
}

// saveForUndo copies a vault file to state/undo/ and returns the copy's vault-relative path.
func (e *Engine) saveForUndo(rel string) (string, error) {
	b, err := os.ReadFile(e.V.Path(rel))
	if err != nil {
		return "", err
	}
	name := "state/undo/" + strings.ReplaceAll(rel, "/", "-") + "-" + sha256Hex(b)[:16]
	return name, e.V.Write(name, b)
}

func sha256Hex(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}
