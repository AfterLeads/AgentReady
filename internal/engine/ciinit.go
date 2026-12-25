package engine

import (
	"path/filepath"
	"strings"

	"github.com/afterleads/agentready/internal/brand"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/platform"
)

// CIWorkflowPath is where ci init writes the workflow, relative to the worktree.
const CIWorkflowPath = ".github/workflows/agentready.yml"

// EvidencePublicKey is the public key file ci init and the documentation name for evidence verify --key.
const EvidencePublicKey = ".agentready-evidence.pub"

// The actions the workflow uses, pinned to full commit hashes; the comment names the release each hash is.
const (
	checkoutAction = "actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1"
)

// CIInitResult is what ci init wrote or would write.
type CIInitResult struct {
	Path    string `json:"path"`
	Written bool   `json:"written"`
	Version string `json:"version"` // the AgentReady release the workflow installs; "latest" for a development build
	Key     bool   `json:"key"`     // the workflow checks signatures against the committed public key
	Content string `json:"content"`
}

// CIInit writes a GitHub Actions workflow that checks the evidence of every merge on each push and pull request:
// a read-only token, actions pinned to full hashes, the release installed with its checksum checked. It never
// replaces an existing file unless force is set; with dryRun it only returns the content.
func (e *Engine) CIInit(force, dryRun bool) (*CIInitResult, error) {
	path := filepath.Join(e.Work.Dir, filepath.FromSlash(CIWorkflowPath))
	version := strings.TrimPrefix(brand.Version, "v")
	if strings.Contains(version, "-dev") || version == "" {
		version = "latest"
	}
	key := platform.Exists(filepath.Join(e.Work.Dir, EvidencePublicKey))
	res := &CIInitResult{Path: CIWorkflowPath, Version: version, Key: key, Content: ciWorkflow(e.defaultBase(), version, key)}
	if dryRun {
		return res, nil
	}
	if platform.Exists(path) && !force {
		return nil, core.M("AR-E0996", "{path}", CIWorkflowPath)
	}
	if err := platform.WriteFile(path, []byte(res.Content), 0o644); err != nil {
		return nil, core.Internal(err)
	}
	res.Written = true
	return res, nil
}

func ciWorkflow(branch, version string, key bool) string {
	install := `sh install.sh --dir "$RUNNER_TEMP/bin"`
	ref := "main"
	if version != "latest" {
		install = `sh install.sh --version "` + version + `" --dir "$RUNNER_TEMP/bin"`
		ref = "v" + version
	}
	verify := "agentready evidence verify HEAD"
	if key {
		verify += " --key " + EvidencePublicKey
	}
	return `# SPDX-License-Identifier: 0BSD
# Written by 'agentready ci init'. It checks the evidence note of every merge commit on each push and pull
# request: the note exists, matches the commit's AgentReady-Evidence trailer and, with a committed public key, is
# signed by it. The token is read-only, the action is pinned to a full commit hash, and the release is installed
# only after its SHA-256 checksum is checked. Push the notes with: git push origin refs/notes/agentready-evidence
name: agentready
on:
  pull_request:
  push:
    branches: [` + branch + `]
permissions:
  contents: read
jobs:
  evidence:
    runs-on: ubuntu-latest
    timeout-minutes: 10
    steps:
      - uses: ` + checkoutAction + `
        with:
          fetch-depth: 0
          persist-credentials: false
      - name: Fetch the evidence notes
        env:
          GH_TOKEN: ${{ github.token }}
        run: |
          auth="$(printf 'x-access-token:%s' "$GH_TOKEN" | base64 -w0)"
          git -c "http.extraheader=AUTHORIZATION: basic $auth" fetch --no-tags origin \
            '+refs/notes/agentready-evidence:refs/notes/agentready-evidence' || echo "no evidence notes on the remote yet"
      - name: Install agentready
        run: |
          curl -fsSL -o install.sh https://raw.githubusercontent.com/AfterLeads/AgentReady/` + ref + `/scripts/install.sh
          ` + install + `
          echo "$RUNNER_TEMP/bin" >> "$GITHUB_PATH"
      - name: Check the evidence of every merge
        run: ` + verify + `
`
}
