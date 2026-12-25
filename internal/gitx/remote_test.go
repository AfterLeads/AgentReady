package gitx_test

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/gitx"
	"github.com/afterleads/agentready/internal/testkit"
)

// remoteOf sets git config keys and reads the only remote.
func remoteOf(t *testing.T, dir string) gitx.RemoteAccess {
	t.Helper()
	list, err := gitx.Repo{Dir: dir}.Remotes()
	if err != nil || len(list) != 1 {
		t.Fatalf("remotes: %v %v", list, err)
	}
	return list[0]
}

func TestTheAddressGitContactsAndHow(t *testing.T) {
	for _, c := range []struct{ url, public, transport string }{
		{"https://github.com/acme/app.git", "https://github.com/acme/app.git", "https"},
		{"https://user:token@github.com/acme/app.git?key=1#x", "https://github.com/acme/app.git", "https"},
		{"HTTP://github.com/acme/app", "HTTP://github.com/acme/app", "http"},
		{"git@github.com:acme/app.git", "git@github.com:acme/app.git", "ssh"},
		{"ssh://git:pw@github.com:22/acme/app", "ssh://git@github.com:22/acme/app", "ssh"},
		{"git://host/app", "git://host/app", "git"},
		{"file:///srv/app.git", "file:///srv/app.git", "local"},
		{"/srv/app.git", "/srv/app.git", "local"},
		{"./a:b", "./a:b", "local"},
		{"ext::sh -c evil", "ext::sh -c evil", "other"},
		{"codecommit::eu-west-1://user:pw@app", "codecommit::eu-west-1://app", "other"},
	} {
		if got := gitx.PublicURL(c.url); got != c.public {
			t.Errorf("PublicURL(%s) = %s, want %s", c.url, got, c.public)
		}
		if got := (gitx.RemoteAccess{URL: c.url}).Transport(); got != c.transport {
			t.Errorf("transport of %s = %s, want %s", c.url, got, c.transport)
		}
	}
}

func TestRemotesResolvesInsteadOfAndRelativePaths(t *testing.T) {
	testkit.Isolate(t)
	dir := testkit.ExistingProject(t)
	testkit.Git(t, dir, "config", "remote.origin.url", "gh:acme/app")
	testkit.Git(t, dir, "config", "url.https://github.com/.insteadOf", "gh:")
	testkit.Git(t, dir, "config", "url.https://github.com/acme/.insteadOf", "gh:acme/") // the longest prefix wins
	testkit.Git(t, dir, "config", "url.https://push.invalid/.pushInsteadOf", "gh:")
	testkit.Git(t, dir, "config", "remote.empty.fetch", "+refs/heads/*:refs/remotes/empty/*") // no address: no remote
	if got := remoteOf(t, dir).URL; got != "https://github.com/acme/app" || got != testkit.Git(t, dir, "ls-remote", "--get-url", "origin") {
		t.Fatalf("the address: %s", got)
	}
	testkit.Git(t, dir, "config", "remote.origin.url", "../beside.git")
	if got, want := remoteOf(t, dir).URL, filepath.Join(filepath.Dir(dir), "beside.git"); got != want {
		t.Fatalf("a relative path: %s, want %s", got, want)
	}
	same := []string{"file:///srv/app.git", "/srv/app.git", "//host/share/app.git", "~/app.git"} // the same from every folder
	if runtime.GOOS == "windows" {
		same = append(same, `C:\srv\app.git`, "C:/srv/app.git", `\\host\share\app.git`, "C:app.git")
	}
	for _, url := range same {
		testkit.Git(t, dir, "config", "remote.origin.url", url)
		if got := remoteOf(t, dir).URL; got != url {
			t.Errorf("%s became %s", url, got)
		}
	}
	if runtime.GOOS == "windows" {
		testkit.Git(t, dir, "config", "remote.origin.url", `\srv\app.git`)
		if got, want := remoteOf(t, dir).URL, filepath.VolumeName(dir)+`\srv\app.git`; got != want {
			t.Errorf("a path on the project's drive: %s, want %s", got, want)
		}
	}
}

func TestOnlySettingsThatDecideTheServerCount(t *testing.T) {
	testkit.Isolate(t)
	for _, c := range []struct {
		name, url string
		config    [][2]string
		want      map[string]string
	}{
		{"https with checked certificates needs no fixed proxy", "https://user:pw@github.com/a", [][2]string{
			{"http.proxy", "http://proxy.invalid"}, {"http.sslVerify", "true"}, {"core.sshCommand", "ssh -i key"}, {"http.extraHeader", "x"}, {"remote.origin.proxy", "http://p"}}, map[string]string{}},
		{"loosened certificates count, and so does the proxy", "https://github.com/a", [][2]string{
			{"http.https://me:pw@github.com/.sslVerify", "false"}, {"http.proxy", "http://me:pw@proxy.invalid:1"}},
			map[string]string{"http.https://github.com/.sslverify": "false", "http.proxy": "http://proxy.invalid:1"}},
		{"plain http follows a proxy", "http://host/a", [][2]string{{"http.proxy", "http://p"}, {"http.curloptResolve", "host:80:10.0.0.1"}},
			map[string]string{"http.proxy": "http://p", "http.curloptresolve": "host:80:10.0.0.1"}},
		{"ssh", "git@github.com:a", [][2]string{{"core.sshCommand", "ssh -i key"}, {"ssh.variant", "ssh"}, {"http.sslVerify", "false"}},
			map[string]string{"core.sshcommand": "ssh -i key", "ssh.variant": "ssh"}},
		{"git", "git://host/a", [][2]string{{"core.gitProxy", "/tmp/p"}}, map[string]string{"core.gitproxy": "/tmp/p"}},
		{"a path", "/srv/a.git", [][2]string{{"remote.origin.uploadpack", "/tmp/u"}, {"remote.other.uploadpack", "/tmp/o"}, {"core.sshCommand", "x"}},
			map[string]string{"remote.origin.uploadpack": "/tmp/u"}},
		{"a query", "https://host/a?token=1", nil, map[string]string{gitx.QueryPart: "token=1"}},
	} {
		dir := testkit.ExistingProject(t)
		testkit.Git(t, dir, "config", "remote.origin.url", c.url)
		for _, kv := range c.config {
			testkit.Git(t, dir, "config", kv[0], kv[1])
		}
		if got := remoteOf(t, dir).Settings(); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func TestTipAsksWithWhatWasRead(t *testing.T) {
	testkit.Isolate(t)
	dir := testkit.ExistingProject(t)
	bare := filepath.Join(t.TempDir(), "r.git")
	testkit.Git(t, dir, "init", "-q", "--bare", "-b", "main", bare)
	testkit.Git(t, dir, "push", "-q", bare, "main", "main:x/refs/heads/main")
	testkit.Git(t, dir, "remote", "add", "origin", bare)
	a, away := remoteOf(t, dir), gitx.Repo{Dir: t.TempDir()}
	testkit.Git(t, dir, "remote", "set-url", "origin", "/nowhere") // too late to matter
	head := testkit.Git(t, dir, "rev-parse", "main")
	if tip, err := a.Tip(away, "main"); err != nil || tip != head {
		t.Fatalf("the tip: %s %v", tip, err)
	}
	testkit.Git(t, bare, "update-ref", "-d", "refs/heads/main")
	if tip, err := a.Tip(away, "main"); err != nil || tip != "" {
		t.Fatalf("a branch that only ends in the name: %q %v", tip, err)
	}
	if err := os.RemoveAll(bare); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Tip(away, "main"); err == nil {
		t.Fatal("a remote that is gone answered")
	}
	a.URL = "file://" + filepath.ToSlash(bare) + "?token=hunter2"
	if _, err := a.Tip(away, "main"); err == nil || strings.Contains(err.Error(), "hunter2") {
		t.Fatalf("the error names the address without its credential: %v", err)
	}
}

func TestGenuineIgnoresReplacementsAndGrafts(t *testing.T) {
	testkit.Isolate(t)
	dir := testkit.ExistingProject(t)
	r := gitx.Repo{Dir: dir}
	root := testkit.Git(t, dir, "rev-parse", "HEAD")
	testkit.Git(t, dir, "commit", "-q", "--allow-empty", "-m", "chore: tip")
	tip := testkit.Git(t, dir, "rev-parse", "HEAD")
	testkit.Git(t, dir, "switch", "-q", "-c", "side", root)
	testkit.Git(t, dir, "commit", "-q", "--allow-empty", "-m", "chore: side")
	side := testkit.Git(t, dir, "rev-parse", "HEAD")
	testkit.Git(t, dir, "replace", tip, testkit.Git(t, dir, "commit-tree", tip+"^{tree}", "-p", side, "-m", "x"))
	if ok, _ := r.IsAncestor(side, tip); !ok {
		t.Fatal("the replacement does not work here, so this tests nothing")
	}
	if ok, _ := r.Genuine().IsAncestor(side, tip); ok {
		t.Fatal("a replacement object gave the commit another parent")
	}
	testkit.Git(t, dir, "replace", "-d", tip)
	testkit.WriteFile(t, dir, ".git/info/grafts", tip+" "+side+"\n")
	if ok, _ := r.IsAncestor(side, tip); !ok {
		t.Fatal("the graft does not work here, so this tests nothing")
	}
	if ok, _ := r.Genuine().IsAncestor(side, tip); ok {
		t.Fatal("a graft gave the commit another parent")
	}
	if ok, _ := r.Genuine().IsAncestor(root, tip); !ok {
		t.Fatal("the real parent is gone")
	}
}

func TestProgramIsThePinnedGitWhileItExists(t *testing.T) {
	here, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	gone := filepath.Join(t.TempDir(), "git")
	for _, c := range []struct{ first, second, want string }{
		{"", "", "git"}, {"git", "", "git"}, {here, "", here}, {gone, here, here}, {gone, gone, "git"},
	} {
		t.Setenv(gitx.PinnedGitEnv, c.first)
		t.Setenv(gitx.PinnedGit2Env, c.second)
		if got := gitx.Program(); got != c.want {
			t.Errorf("%q, %q: %s, want %s", c.first, c.second, got, c.want)
		}
	}
}
