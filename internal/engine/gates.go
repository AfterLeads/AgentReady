package engine

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/gitx"
	"github.com/afterleads/agentready/internal/platform"
	"github.com/afterleads/agentready/internal/verify"
)

// isolatedTree checks head out, detached, in a new temporary working tree outside the repository and
// returns its directory and the function that removes it.
func (e *Engine) isolatedTree(head string) (string, func(), error) {
	if head == "" {
		return "", nil, core.M("AR-E0201", "{problem}", "an isolated gate needs a commit", "{where}", "commit first: the gate runs on a checkout of the head commit")
	}
	parent, err := os.MkdirTemp("", "agentready-isolated-")
	if err != nil {
		return "", nil, err
	}
	dir := filepath.Join(parent, "tree")
	if err := e.Work.WorktreeAddDetached(dir, head); err != nil {
		_ = platform.RemoveAll(parent)
		return "", nil, err
	}
	return dir, func() {
		_ = e.Work.WorktreeDiscard(dir)
		_ = platform.RemoveAll(parent)
	}, nil
}

// docsLinkGate is the built-in documentation gate: the relative links and anchors of the Markdown
// files that docs.globs names, tracked or not, must resolve in root.
func (e *Engine) docsLinkGate(res *GateResult, root string) (*GateResult, []byte) {
	files, err := gitx.Repo{Dir: root}.LsWorkFiles()
	if err != nil {
		res.Result, res.Summary = "error", "could not list the files: "+err.Error()
		return res, nil
	}
	docs := map[string][]byte{}
	for _, f := range files {
		if !strings.HasSuffix(strings.ToLower(f), ".md") || !core.GlobAny(e.Cfg.Docs.Globs, f) {
			continue
		}
		if b, rerr := platform.ReadFile(filepath.Join(root, filepath.FromSlash(f)), reportLimit); rerr == nil {
			docs[f] = b
		}
	}
	exists := func(p string) bool { return platform.Exists(filepath.Join(root, filepath.FromSlash(p))) }
	broken := verify.DocLinks(docs, exists)
	var out strings.Builder
	for _, b := range broken {
		out.WriteString(b.String() + "\n")
	}
	if len(broken) == 0 {
		res.Result, res.Summary = verify.Pass, strconv.Itoa(len(docs))+" Markdown files, every relative link resolves"
		out.WriteString(res.Summary + "\n")
		return res, []byte(out.String())
	}
	res.Result, res.ExitCode = verify.Fail, 1
	res.Summary = strconv.Itoa(len(broken)) + " broken links in " + strconv.Itoa(len(docs)) + " Markdown files; the first is " + broken[0].String()
	return res, []byte(out.String())
}
