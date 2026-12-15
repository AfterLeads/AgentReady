package vault

import (
	"path/filepath"
	"strconv"
	"strings"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/gitx"
	"github.com/afterleads/agentready/internal/platform"
)

// Entry is one commit of the vault repository.
type Entry struct {
	Commit  string   `json:"commit"`
	At      string   `json:"at"`
	Subject string   `json:"subject"`
	Tags    []string `json:"tags,omitempty"`
}

// TagInfo is one tag of the vault repository.
type TagInfo struct {
	Name    string `json:"name"`
	Commit  string `json:"commit"`
	At      string `json:"at"`
	Message string `json:"message"`
}

// Tags lists the tags of the vault repository, oldest first.
func (v *Vault) Tags() ([]TagInfo, error) {
	out, err := v.Repo().Run("for-each-ref", "--sort=creatordate", "--format=%(refname:short)%09%(creatordate:iso-strict)%09%(contents:subject)", "refs/tags")
	if err != nil {
		return nil, gitx.Wrap(err)
	}
	var tags []TagInfo
	for _, line := range lines(out) {
		f := strings.SplitN(line, "\t", 3)
		if len(f) < 3 {
			continue
		}
		commit, _, err := v.Repo().RevParse("refs/tags/" + f[0] + "^{commit}")
		if err != nil {
			return nil, err
		}
		tags = append(tags, TagInfo{Name: f[0], Commit: commit, At: f[1], Message: f[2]})
	}
	return tags, nil
}

// Log lists the most recent commits of the vault repository, newest first; limit 0 means all.
func (v *Vault) Log(limit int) ([]Entry, error) {
	r := v.Repo()
	if head, err := r.Head(); err != nil || head == "" {
		return nil, err
	}
	args := []string{"log", "--format=%H%x09%cI%x09%s"}
	if limit > 0 {
		args = append(args, "-n", strconv.Itoa(limit))
	}
	out, err := r.Run(args...)
	if err != nil {
		return nil, gitx.Wrap(err)
	}
	tags, err := v.Tags()
	if err != nil {
		return nil, err
	}
	byCommit := map[string][]string{}
	for _, t := range tags {
		byCommit[t.Commit] = append(byCommit[t.Commit], t.Name)
	}
	var list []Entry
	for _, line := range lines(out) {
		f := strings.SplitN(line, "\t", 3)
		if len(f) < 3 {
			continue
		}
		list = append(list, Entry{Commit: f[0], At: f[1], Subject: f[2], Tags: byCommit[f[0]]})
	}
	return list, nil
}

// Uncommitted lists the vault paths that differ from the vault repository's head (ignored paths excluded).
func (v *Vault) Uncommitted() ([]string, error) {
	out, err := v.Repo().Run("status", "--porcelain", "--untracked-files=all")
	if err != nil {
		return nil, gitx.Wrap(err)
	}
	var paths []string
	for _, line := range lines(out) {
		if len(line) > 3 {
			paths = append(paths, line[3:])
		}
	}
	return paths, nil
}

// Bundle writes the vault repository's whole history, its branch and its tags to file as a git bundle. The file is
// written beside its final name and renamed when complete, so an interrupted export never leaves half a bundle.
func (v *Vault) Bundle(file string) error {
	tmp := file + ".partial"
	_ = platform.Remove(tmp)
	if _, err := v.Repo().Run("bundle", "create", "-q", tmp, "--all"); err != nil {
		_ = platform.Remove(tmp)
		return gitx.Wrap(err)
	}
	if err := VerifyBundle(tmp, v.Dir); err != nil {
		_ = platform.Remove(tmp)
		return err
	}
	if err := platform.Move(tmp, file); err != nil {
		_ = platform.Remove(tmp)
		return core.M("AR-E0106", "{path}", file, "{reason}", err.Error())
	}
	return nil
}

// VerifyBundle checks that file is a complete bundle that carries the vault's branch. dir is any git repository
// (verification needs one); a bundle that needs prerequisite commits is refused, because a vault bundle is whole.
func VerifyBundle(file, dir string) error {
	bad := func(why string) error {
		return core.M("AR-E0114", "{file}", filepath.Base(file), "{reason}", why)
	}
	if !platform.Exists(file) {
		return core.M("AR-E0119", "{path}", file)
	}
	if _, err := (gitx.Repo{Dir: dir}).Run("bundle", "verify", "-q", file); err != nil {
		return bad(strings.TrimSpace(gitx.Wrap(err).Error()))
	}
	heads, err := BundleHeads(file, dir)
	if err != nil {
		return bad(err.Error())
	}
	if heads["refs/heads/main"] == "" {
		return bad("it carries no vault branch (refs/heads/main)")
	}
	return nil
}

// BundleHeads maps the references a bundle carries to their commits.
func BundleHeads(file, dir string) (map[string]string, error) {
	out, err := gitx.Repo{Dir: dir}.Run("bundle", "list-heads", file)
	if err != nil {
		return nil, gitx.Wrap(err)
	}
	heads := map[string]string{}
	for _, line := range lines(out) {
		if f := strings.Fields(line); len(f) == 2 {
			heads[f[1]] = f[0]
		}
	}
	return heads, nil
}

func lines(s string) []string {
	var out []string
	for _, l := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		if strings.TrimSpace(l) != "" {
			out = append(out, l)
		}
	}
	return out
}
