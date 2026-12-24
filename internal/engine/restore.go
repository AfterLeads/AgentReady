package engine

import (
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/afterleads/agentready/internal/brand"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/eventlog"
	"github.com/afterleads/agentready/internal/gitx"
	"github.com/afterleads/agentready/internal/platform"
)

// CheckpointList returns the recorded checkpoints, newest first; with task, only that task's.
func (e *Engine) CheckpointList(task string) ([]Checkpoint, error) {
	if task != "" {
		if s, err := e.LoadItems(); err == nil {
			if id := s.Resolve(task); id != "" {
				task = id
			}
		}
	}
	entries, err := os.ReadDir(e.V.Path("state", "checkpoints"))
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	out := []Checkpoint{}
	for _, de := range entries {
		name := de.Name()
		if de.IsDir() || !strings.HasSuffix(name, ".json") {
			continue
		}
		var ck Checkpoint
		if ok, err := e.V.ReadJSON("state/checkpoints/"+name, &ck); err != nil || !ok {
			continue
		}
		if task != "" && ck.Task != task {
			continue
		}
		out = append(out, ck)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID > out[j].ID })
	return out, nil
}

func (e *Engine) loadCheckpoint(id string) (*Checkpoint, error) {
	id = strings.ToUpper(strings.TrimSpace(id))
	if n, err := strconv.Atoi(strings.TrimPrefix(id, "AR-CKP-")); err == nil && n > 0 {
		id = "AR-CKP-" + pad4(n)
	}
	var ck Checkpoint
	ok, err := e.V.ReadJSON("state/checkpoints/"+id+".json", &ck)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, notFound(id, "checkpoint", "run 'agentready checkpoint list'")
	}
	return &ck, nil
}

// RestoreResult is what checkpoint restore did.
type RestoreResult struct {
	Checkpoint string   `json:"checkpoint"`
	Backup     string   `json:"backup"`
	Files      []string `json:"files"`
}

// CheckpointRestore puts the working tree's files back as the checkpoint's snapshot holds them. A checkpoint of the
// current files is taken first, so the restore can be undone; the index, the branch and ignored files are untouched.
func (e *Engine) CheckpointRestore(id string) (*RestoreResult, error) {
	session := e.SessionID()
	if session != "" {
		if _, err := e.RequireSession("checkpoint restore"); err != nil {
			return nil, err
		}
	}
	ck, err := e.loadCheckpoint(id)
	if err != nil {
		return nil, err
	}
	var res *RestoreResult
	err = e.Mutate("checkpoint restore", func(tx *Tx) error {
		r, err := e.restoreCheckpoint(tx, session, ck)
		if err != nil {
			return err
		}
		res = r
		tx.Commit("checkpoint restore " + ck.ID)
		return nil
	})
	return res, err
}

// restoreCheckpoint does the restore inside a change and records checkpoint.restored.
func (e *Engine) restoreCheckpoint(tx *Tx, session string, ck *Checkpoint) (*RestoreResult, error) {
	res, head, tree, err := e.putBack(tx, session, ck)
	if err != nil {
		return nil, err
	}
	subj := map[string]string{"checkpoint": ck.ID}
	if ck.Task != "" {
		subj["task"] = ck.Task
	}
	if err := tx.Emit(eventlog.Event{Type: "checkpoint.restored", Subject: subj, Data: map[string]any{
		"backup": res.Backup, "files": res.Files, "head": head, "tree": tree, "worktree": e.WorktreeName()}}); err != nil {
		return nil, err
	}
	return res, nil
}

// putBack takes a checkpoint of the current files, then writes the snapshot's files. It returns the head and the
// tree the working tree now holds.
func (e *Engine) putBack(tx *Tx, session string, ck *Checkpoint) (res *RestoreResult, head, tree string, err error) {
	if ck.WIPCommit == "" {
		return nil, "", "", core.M("AR-E0990", "{id}", ck.ID)
	}
	head, err = e.Work.Head()
	if err != nil {
		return nil, "", "", err
	}
	if head != ck.Head {
		return nil, "", "", core.M("AR-E0991", "{id}", ck.ID, "{head}", gitx.ShortOid(ck.Head), "{now}", gitx.ShortOid(head),
			"{branch}", orDetachedHead(ck.Branch))
	}
	backup, err := e.checkpoint(tx, session, ck.Task, "restore", "files before restoring "+ck.ID)
	if err != nil {
		return nil, "", "", err
	}
	// Only paths that differ from the head in either snapshot can differ between them.
	seen := map[string]bool{}
	var paths []string
	for _, from := range []string{ck.WIPCommit, backup.WIPCommit} {
		list, err := e.Work.ChangedFiles(ck.Head, from)
		if err != nil {
			return nil, "", "", err
		}
		for _, p := range list {
			if !seen[p] && p != brand.VaultDir && !strings.HasPrefix(p, brand.VaultDir+"/") {
				seen[p] = true
				paths = append(paths, p)
			}
		}
	}
	sort.Strings(paths)
	changed := []string{}
	for _, p := range paths {
		did, err := e.restoreFile(ck.WIPCommit, p)
		if err != nil {
			return nil, "", "", err
		}
		if did {
			changed = append(changed, p)
		}
	}
	if tree, err = e.Work.TreeOf(ck.WIPCommit); err != nil {
		return nil, "", "", err
	}
	return &RestoreResult{Checkpoint: ck.ID, Backup: backup.ID, Files: changed}, head, tree, nil
}

// restoreFile writes one path as the snapshot holds it, or removes it when the snapshot has no such file.
func (e *Engine) restoreFile(commit, rel string) (bool, error) {
	dst := filepath.Join(e.Work.Dir, filepath.FromSlash(rel))
	line, err := e.Work.Run("ls-tree", commit, "--", rel)
	if err != nil {
		return false, gitx.Wrap(err)
	}
	mode, _, _ := strings.Cut(strings.TrimSpace(line), " ")
	if mode == "" {
		if !platform.Exists(dst) || platform.IsDir(dst) {
			return false, nil
		}
		return true, platform.Remove(dst)
	}
	if mode == "160000" || mode == "120000" { // submodules and links are left to the user
		return false, nil
	}
	// The snapshot holds what 'git add' made of the file (with core.autocrlf off): its clean filter and end-of-line
	// attributes applied, so a Git LFS file is its pointer. The file is compared and written back through the same
	// conversions, the other way for the write, as a checkout does, so it comes back as it was, not as the repository
	// stores it. Only the working file changes: the index is left alone.
	want := strings.Fields(strings.TrimSpace(line))
	if platform.Exists(dst) && !platform.IsDir(dst) && len(want) >= 3 {
		if have, err := e.Work.Run("-c", "core.autocrlf=false", "hash-object", "--path="+rel, "--", dst); err == nil && strings.TrimSpace(have) == want[2] {
			return false, nil
		}
	}
	if err := platform.MkdirAll(filepath.Dir(dst)); err != nil {
		return false, err
	}
	if _, err := e.Work.Run("-c", "core.autocrlf=false", "restore", "--source="+commit, "--worktree", "--", ":(literal)"+rel); err != nil {
		return false, gitx.Wrap(err)
	}
	return true, nil
}

func orDetachedHead(b string) string {
	if b == "" {
		return "a detached head"
	}
	return b
}

// workTreeTree is the tree of the working tree's files as a checkpoint would snapshot them.
func (e *Engine) workTreeTree() (string, error) {
	if err := platform.MkdirAll(e.V.Path("tmp")); err != nil {
		return "", err
	}
	_, tree, err := e.Work.WorkTree(e.V.Path("tmp", "undo-index-"+strconv.Itoa(platform.PID())), []string{brand.VaultDir})
	return tree, err
}
