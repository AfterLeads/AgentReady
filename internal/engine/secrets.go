package engine

import (
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/afterleads/agentready/internal/brand"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/gitx"
	"github.com/afterleads/agentready/internal/memory/secrets"
)

// engineOwned are the vault folders that only the engine writes from data it already checked or produced itself:
// the worklog, the snapshot and leases. The scan still reports them; only the commit guard leaves them out, because
// a hash-chained log cannot be edited to remove a value.
func engineOwned(p string) bool {
	return strings.HasPrefix(p, "state/") || strings.HasPrefix(p, ".git/")
}

// vaultGuard refuses a vault commit whose added lines hold a secret. The message names the rule and
// the place, never the value.
func (e *Engine) vaultGuard(staged []byte) error {
	allow, err := e.secretsAllowlist()
	if err != nil {
		return err
	}
	var parts []string
	for _, f := range secrets.ScanRecordsDiff(staged, engineOwned) {
		if !allow.Allows(f) {
			parts = append(parts, f.Rule+" at "+f.Where()+" ("+f.Hash+")")
		}
	}
	if len(parts) == 0 {
		return nil
	}
	return core.M("AR-E0617", "{n}", strconv.Itoa(len(parts)), "{findings}", capList(parts, 5))
}

// SecretsReport is the result of a scan.
type SecretsReport struct {
	Scope    string            `json:"scope"`             // vault, project or history
	Commits  int               `json:"commits,omitempty"` // commits read by a history scan
	Files    int               `json:"files"`             // files read
	Findings []secrets.Finding `json:"findings"`          // not allowlisted
	Allowed  int               `json:"allowed"`           // findings the allowlist exempts
}

// SecretsScan reads every file of the vault (scope "vault") or every tracked file of the project ("project") and
// reports the secrets the allowlist does not exempt. Lockfiles are scanned for known token formats only.
func (e *Engine) SecretsScan(scope string) (*SecretsReport, error) {
	allow, err := e.secretsAllowlist()
	if err != nil {
		return nil, err
	}
	r := &SecretsReport{Scope: scope, Findings: []secrets.Finding{}}
	var root string
	var files []string
	scan := secrets.Scan
	switch scope {
	case "vault":
		root, scan = e.V.Dir, secrets.ScanRecords
		err = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if d.Name() == ".git" {
					return filepath.SkipDir
				}
				return nil
			}
			rel, _ := filepath.Rel(root, p)
			files = append(files, filepath.ToSlash(rel))
			return nil
		})
		if err != nil {
			return nil, core.Internal(err)
		}
	case "history":
		return e.secretsHistory(allow)
	case "project":
		root = e.Work.Dir
		out, err := e.Work.Run("ls-files", "-z", "--cached", "--others", "--exclude-standard")
		if err != nil {
			return nil, err
		}
		for _, f := range strings.Split(out, "\x00") {
			if f != "" && !strings.HasPrefix(f, brand.VaultDir+"/") { // the vault is scanned on its own
				files = append(files, f)
			}
		}
	default:
		return nil, core.M("AR-E0703", "{value}", scope, "{what}", "scan scope", "{allowed}", "vault, project, history")
	}
	sort.Strings(files)
	for _, f := range files {
		p := filepath.Join(root, filepath.FromSlash(f))
		if binary(readHead(p, 8000)) { // a large binary file is not read whole only to be skipped
			continue
		}
		b, err := readRegular(p, 0)
		if err != nil || binary(b) {
			continue
		}
		r.Files++
		for _, x := range scan(f, string(b)) {
			if allow.Allows(x) {
				r.Allowed++
				continue
			}
			r.Findings = append(r.Findings, x)
		}
	}
	return r, nil
}

// binary reports whether content looks binary: a NUL byte in its first 8000 bytes, as git decides.
func binary(b []byte) bool {
	n := len(b)
	if n > 8000 {
		n = 8000
	}
	for _, c := range b[:n] {
		if c == 0 {
			return true
		}
	}
	return false
}

// secretsHistory reads every commit reachable from HEAD and reports each secret a commit added, once, at the oldest
// commit that added it: a secret removed since is still in the history, and anyone with a clone has it.
func (e *Engine) secretsHistory(allow secrets.Allowlist) (*SecretsReport, error) {
	r := &SecretsReport{Scope: "history", Findings: []secrets.Finding{}}
	if _, ok, err := e.Work.RevParse("HEAD"); err != nil || !ok {
		return r, err
	}
	out, err := e.Work.RunBytes(nil, "log", "-p", "-U0", "--no-color", "--no-ext-diff", "--no-renames", "--diff-filter=ACMR",
		"--format=%x00%H", "--src-prefix=a/", "--dst-prefix=b/", "HEAD")
	if err != nil {
		return nil, gitx.Wrap(err)
	}
	seen := map[string]int{}
	files := map[string]bool{}
	for _, chunk := range strings.Split(string(out), "\x00") {
		oid, diff, ok := strings.Cut(chunk, "\n")
		if !ok || len(oid) < 40 {
			continue
		}
		r.Commits++
		vault := func(p string) bool { return p == brand.VaultDir || strings.HasPrefix(p, brand.VaultDir+"/") }
		for _, l := range strings.Split(diff, "\n") {
			if p, ok := strings.CutPrefix(l, "+++ b/"); ok && !vault(p) {
				files[p] = true
			}
		}
		for _, x := range secrets.ScanDiff([]byte(diff), vault) {
			if allow.Allows(x) {
				r.Allowed++
				continue
			}
			x.Commit = oid
			key := x.Rule + "\x00" + x.Path + "\x00" + x.Hash
			if i, dup := seen[key]; dup { // git log lists the newest first: keep the oldest commit
				r.Findings[i] = x
				continue
			}
			seen[key] = len(r.Findings)
			r.Findings = append(r.Findings, x)
		}
	}
	r.Files = len(files)
	order := map[string]int{} // position in git log, newest first; findings are listed oldest first
	n := 0
	for _, chunk := range strings.Split(string(out), "\x00") {
		if oid, _, ok := strings.Cut(chunk, "\n"); ok && len(oid) >= 40 {
			order[oid] = n
			n++
		}
	}
	sort.SliceStable(r.Findings, func(i, j int) bool {
		a, b := r.Findings[i], r.Findings[j]
		if order[a.Commit] != order[b.Commit] {
			return order[a.Commit] > order[b.Commit]
		}
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		return a.Line < b.Line
	})
	return r, nil
}
