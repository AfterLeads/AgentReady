package gitx

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// TrialMerge merges commit b into commit a without touching any working tree, index or ref, and returns the files
// that would conflict, none when the two merge cleanly. Git 2.38 and newer do it with `git merge-tree --write-tree`;
// an older git (the oldest supported is 2.34) gets the same answer from a three-way read-tree into a temporary
// index followed by a content merge of every file that both sides changed.
func (r Repo) TrialMerge(a, b string) ([]string, error) {
	// -z names each path whole and as it is written: without it git quotes a name with non-ASCII letters.
	raw, err := r.RunBytes(nil, "merge-tree", "--write-tree", "--name-only", "--no-messages", "-z", a, b)
	if err == nil {
		return nil, nil
	}
	var ge *Error
	if !errors.As(err, &ge) {
		return nil, err
	}
	switch ge.Code {
	case 1: // conflicts: the tree id, then one conflicting path, each ended by NUL
		parts := strings.Split(string(raw), "\x00")
		if strings.TrimSpace(parts[0]) == "" {
			return nil, err // no tree at all: git refused the commits (an unknown name exits 1 too)
		}
		var files []string
		for _, l := range parts[1:] {
			if l != "" && !has(files, l) {
				files = append(files, l)
			}
		}
		if len(files) == 0 {
			files = append(files, "(git named no file)")
		}
		return files, nil
	case 129: // usage: this git has no merge-tree --write-tree
		return r.trialMergeByIndex(a, b)
	}
	return nil, err
}

// trialMergeByIndex is TrialMerge for git before 2.38. With several merge bases it uses the first, which can report
// a conflict that a recursive merge would resolve; it never reports a clean merge that would conflict.
func (r Repo) trialMergeByIndex(a, b string) ([]string, error) {
	base, err := r.Run("merge-base", a, b)
	if err != nil {
		return nil, err
	}
	base = strings.Fields(base + " ")[0]
	tmp, err := os.MkdirTemp("", "agentready-merge-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	ri := r
	ri.Extra = append(append([]string{}, r.Extra...), "GIT_INDEX_FILE="+filepath.Join(tmp, "index"))
	if _, err := ri.Run("read-tree", "-i", "-m", "--aggressive", base, a, b); err != nil {
		return nil, err
	}
	raw, err := ri.RunBytes(nil, "ls-files", "-u", "-z")
	if err != nil {
		return nil, err
	}
	stages := map[string]map[string]string{} // path → stage → blob
	for _, rec := range bytes.Split(raw, []byte{0}) {
		meta, path, ok := strings.Cut(string(rec), "\t")
		if f := strings.Fields(meta); ok && len(f) == 3 {
			if stages[path] == nil {
				stages[path] = map[string]string{}
			}
			stages[path][f[2]] = f[1]
		}
	}
	var files []string
	for path, st := range stages {
		if st["1"] == "" || st["2"] == "" || st["3"] == "" {
			files = append(files, path) // added on both sides, or changed on one and deleted on the other
			continue
		}
		clean, err := r.mergeBlobs(tmp, st["2"], st["1"], st["3"])
		if err != nil {
			return nil, err
		}
		if !clean {
			files = append(files, path)
		}
	}
	sort.Strings(files)
	return files, nil
}

// mergeBlobs merges three blobs as `git merge-file` does and reports whether the result has no conflict. A file
// git cannot merge as text counts as a conflict.
func (r Repo) mergeBlobs(dir, ours, base, theirs string) (bool, error) {
	var paths []string
	for i, oid := range []string{ours, base, theirs} {
		b, err := r.RunBytes(nil, "cat-file", "blob", oid)
		if err != nil {
			return false, err
		}
		p := filepath.Join(dir, "blob"+string(rune('0'+i)))
		if err := os.WriteFile(p, b, 0o600); err != nil {
			return false, err
		}
		paths = append(paths, p)
	}
	_, err := r.RunBytes(nil, append([]string{"merge-file", "-q", "-p"}, paths...)...)
	if err == nil {
		return true, nil
	}
	var ge *Error
	if errors.As(err, &ge) {
		return false, nil // a positive count of conflicts, or a binary file
	}
	return false, err
}

func has(l []string, x string) bool {
	for _, y := range l {
		if y == x {
			return true
		}
	}
	return false
}
