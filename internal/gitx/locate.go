package gitx

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

// The top level of a working tree and the common git directory of a repository are asked for several times by one
// command, and by every command a long-lived process such as the test suite runs. Each answer is a git process, which
// costs far more on Windows than a few file checks, so successful answers are remembered and checked against the
// file system before they are used again. Failures and empty answers are never remembered, and nothing is remembered
// while git's repository variables are set, since they change the answers.
var (
	topLevels  sync.Map // clean absolute directory -> working tree top level
	commonDirs sync.Map // clean absolute working tree top level -> commonEntry
)

type commonEntry struct{ own, common string }

// cacheable reports whether answers for dir may be remembered.
func cacheable(dir string) bool {
	if dir == "" || !filepath.IsAbs(dir) {
		return false
	}
	for _, kv := range os.Environ() {
		for _, k := range repoVars {
			if strings.HasPrefix(kv, k+"=") {
				return false
			}
		}
	}
	return true
}

// cachedTopLevel returns a remembered top level for dir if it still holds: dir is inside it, the top level still has
// its .git, and no directory between them has become a repository of its own.
func cachedTopLevel(dir string) (string, bool) {
	v, ok := topLevels.Load(dir)
	if !ok {
		return "", false
	}
	top := v.(string)
	chain, inside := between(dir, filepath.Clean(filepath.FromSlash(top)))
	if !inside || !exists(filepath.Join(chain[len(chain)-1], ".git")) {
		topLevels.Delete(dir)
		return "", false
	}
	for _, p := range chain[:len(chain)-1] {
		if exists(filepath.Join(p, ".git")) {
			topLevels.Delete(dir)
			return "", false
		}
	}
	return top, true
}

// rememberTopLevel keeps a top level only when dir lies inside it as written, so that cachedTopLevel can check it.
func rememberTopLevel(dir, top string) {
	if _, inside := between(dir, filepath.Clean(filepath.FromSlash(top))); inside {
		topLevels.Store(dir, top)
	}
}

// between lists dir and its parents up to and including top; inside is false when top is not dir or one of its parents.
// Paths are compared as written first, then as files, because git prints the resolved path of a directory that was
// reached through a symbolic link or, on Windows, through a short 8.3 name.
func between(dir, top string) (chain []string, inside bool) {
	topInfo, err := os.Stat(top)
	if err != nil {
		return nil, false
	}
	for p := dir; ; {
		chain = append(chain, p)
		if samePath(p, top) {
			return chain, true
		}
		if info, err := os.Stat(p); err == nil && os.SameFile(info, topInfo) {
			return chain, true
		}
		parent := filepath.Dir(p)
		if parent == p {
			return nil, false
		}
		p = parent
	}
}

func samePath(a, b string) bool {
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// cachedCommonDir returns a remembered common git directory for a top level if its .git still points to the same place
// and the common directory still exists.
func cachedCommonDir(dir string) (string, bool) {
	v, ok := commonDirs.Load(dir)
	if !ok {
		return "", false
	}
	e := v.(commonEntry)
	if ownGitDir(dir) != e.own || !exists(filepath.FromSlash(e.common)) {
		commonDirs.Delete(dir)
		return "", false
	}
	return e.common, true
}

func rememberCommonDir(dir, common string) {
	if own := ownGitDir(dir); own != "" {
		commonDirs.Store(dir, commonEntry{own: own, common: common})
	}
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
