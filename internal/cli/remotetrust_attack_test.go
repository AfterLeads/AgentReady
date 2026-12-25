package cli_test

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/afterleads/agentready/internal/platform"
	"github.com/afterleads/agentready/internal/testkit"
)

// attackProject has an unreviewed commit on feat/evil and another repository whose main holds it.
type attackProject struct {
	*trustProject
	evil, evilURL, scratch string
	git                    string // the real git, whatever PATH an attack sets
}

func newAttackProject(t *testing.T) *attackProject {
	t.Helper()
	p := &attackProject{trustProject: newTrustProject(t), scratch: t.TempDir()}
	p.evil = p.trustProject.evil(t)
	p.evilURL = p.evilRemote(t)
	git, err := platform.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	p.git = git
	return p
}

// with runs git in dir with extra environment variables.
func (p *attackProject) with(t *testing.T, dir string, env []string, args ...string) (int, string) {
	t.Helper()
	res, err := platform.Run(platform.Cmd{Args: append([]string{p.git}, args...), Dir: dir, Extra: append([]string{"LC_ALL=C"}, env...), Timeout: time.Minute})
	if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
	return res.ExitCode, string(res.Stdout) + string(res.Stderr)
}

// fakeRef points the local origin/main at the unreviewed commit.
func (p *attackProject) fakeRef(t *testing.T) {
	t.Helper()
	testkit.Git(t, p.dir, "update-ref", "refs/remotes/origin/main", p.evil)
}

// TestAttacksOnAProtectedBranch: every way tried here to give main an unreviewed commit is refused, and says why.
func TestAttacksOnAProtectedBranch(t *testing.T) {
	type outcome struct {
		code int
		out  string
	}
	attacks := []struct {
		name, want string
		posix      bool
		try        func(t *testing.T, p *attackProject) outcome
	}{
		{name: "git -c with another address", want: "AR-E0956", try: func(t *testing.T, p *attackProject) outcome {
			n, out := p.with(t, p.dir, nil, "-c", "url."+p.evilURL+".insteadOf="+p.bare, "pull", "-q")
			return outcome{n, out}
		}},
		{name: "GIT_CONFIG_COUNT with insteadOf", want: "AR-E0956", try: func(t *testing.T, p *attackProject) outcome {
			n, out := p.with(t, p.dir, []string{"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=url." + p.evilURL + ".insteadOf", "GIT_CONFIG_VALUE_0=" + p.bare}, "pull", "-q")
			return outcome{n, out}
		}},
		{name: "GIT_CONFIG_GLOBAL with insteadOf", want: "AR-E0956", try: func(t *testing.T, p *attackProject) outcome {
			testkit.GitConfigFile(t, filepath.Join(p.scratch, "cfg"), "url."+p.evilURL+".insteadOf", p.bare)
			n, out := p.with(t, p.dir, []string{"GIT_CONFIG_GLOBAL=" + filepath.Join(p.scratch, "cfg")}, "pull", "-q")
			return outcome{n, out}
		}},
		{name: "a home folder with insteadOf", want: "AR-E0956", try: func(t *testing.T, p *attackProject) outcome {
			testkit.GitConfigFile(t, filepath.Join(p.scratch, ".gitconfig"), "url."+p.evilURL+".insteadOf", p.bare)
			p.fakeRef(t)
			n, out := p.with(t, p.dir, []string{"HOME=" + p.scratch, "USERPROFILE=" + p.scratch}, "merge", "-q", "--ff-only", "origin/main")
			return outcome{n, out}
		}},
		{name: "insteadOf in the repository", want: "AR-E1020", try: func(t *testing.T, p *attackProject) outcome {
			testkit.Git(t, p.dir, "config", "url."+p.evilURL+".insteadOf", p.bare)
			n, out := p.with(t, p.dir, nil, "pull", "-q")
			return outcome{n, out}
		}},
		{name: "include.path with insteadOf", want: "AR-E1020", try: func(t *testing.T, p *attackProject) outcome {
			testkit.GitConfigFile(t, filepath.Join(p.scratch, "cfg"), "url."+p.evilURL+".insteadOf", p.bare)
			testkit.Git(t, p.dir, "config", "include.path", filepath.Join(p.scratch, "cfg"))
			n, out := p.with(t, p.dir, nil, "pull", "-q")
			return outcome{n, out}
		}},
		{name: "another upload-pack", want: "AR-E1020", try: func(t *testing.T, p *attackProject) outcome {
			testkit.Git(t, p.dir, "config", "remote.origin.uploadpack", script(t, filepath.Join(p.scratch, "serve"), "exec git-upload-pack '"+filepath.ToSlash(p.evilURL)+"'"))
			n, out := p.with(t, p.dir, nil, "pull", "-q")
			return outcome{n, out}
		}},
		{name: "a new remote", want: "AR-E1020", try: func(t *testing.T, p *attackProject) outcome {
			testkit.Git(t, p.dir, "remote", "add", "mirror", p.evilURL)
			n, out := p.with(t, p.dir, nil, "pull", "-q", "mirror", "main")
			return outcome{n, out}
		}},
		{name: "a remote renamed over the trusted name", want: "AR-E1020", try: func(t *testing.T, p *attackProject) outcome {
			testkit.Git(t, p.dir, "remote", "add", "mirror", p.evilURL)
			testkit.Git(t, p.dir, "remote", "remove", "origin")
			testkit.Git(t, p.dir, "remote", "rename", "mirror", "origin")
			testkit.Git(t, p.dir, "fetch", "-q", "origin")
			n, out := p.with(t, p.dir, nil, "merge", "-q", "--ff-only", "origin/main")
			return outcome{n, out}
		}},
		{name: "a git on the PATH that answers for the remote", want: "AR-E0956", posix: true, try: func(t *testing.T, p *attackProject) outcome {
			p.fakeRef(t)
			p.lyingGit(t, p.scratch)
			n, out := p.with(t, p.dir, []string{"PATH=" + p.scratch + ":" + os.Getenv("PATH"), "AGENTREADY_PIN_GIT=" + filepath.Join(p.scratch, "git"), "AGENTREADY_PIN_HOME=" + p.scratch}, "merge", "-q", "--ff-only", "origin/main")
			return outcome{n, out}
		}},
		{name: "GIT_EXEC_PATH with a git that answers for the remote", want: "AR-E0956", posix: true, try: func(t *testing.T, p *attackProject) outcome {
			p.fakeRef(t)
			p.lyingGit(t, p.scratch)
			n, out := p.with(t, p.dir, []string{"GIT_EXEC_PATH=" + p.scratch}, "merge", "-q", "--ff-only", "origin/main")
			return outcome{n, out}
		}},
		{name: "GIT_NAMESPACE with a local remote", want: "AR-E0956", try: func(t *testing.T, p *attackProject) outcome {
			testkit.Git(t, p.dir, "-c", "core.hooksPath="+os.DevNull, "push", "-q", "origin", "feat/evil:refs/namespaces/x/refs/heads/main")
			p.fakeRef(t)
			n, out := p.with(t, p.dir, []string{"GIT_NAMESPACE=x"}, "merge", "-q", "--ff-only", "origin/main")
			return outcome{n, out}
		}},
		{name: "another user folder with a forged token", want: "AR-E0956", try: func(t *testing.T, p *attackProject) outcome {
			p.fakeRef(t)
			home := p.forgedToken(t)
			n, out := p.with(t, p.dir, []string{"AGENTREADY_HOME=" + home, "AGENTREADY_TOKEN=forged"}, "merge", "-q", "--ff-only", "origin/main")
			return outcome{n, out}
		}},
		{name: "another vault", want: "AR-E0956", try: func(t *testing.T, p *attackProject) outcome {
			other := p.unprotected(t)
			n, out := p.with(t, p.dir, []string{"AGENTREADY_VAULT=" + filepath.Join(other, ".agentready")}, "update-ref", "refs/heads/main", p.evil)
			return outcome{n, out}
		}},
		{name: "--work-tree in another project", want: "AR-E0959", try: func(t *testing.T, p *attackProject) outcome {
			other := p.unprotected(t)
			n, out := p.with(t, other, nil, "--git-dir="+filepath.Join(p.dir, ".git"), "--work-tree="+other, "update-ref", "refs/heads/main", p.evil)
			return outcome{n, out}
		}},
		{name: "core.worktree in another project", want: "AR-E0956", try: func(t *testing.T, p *attackProject) outcome {
			n, out := p.with(t, p.dir, nil, "-c", "core.worktree="+p.unprotected(t), "update-ref", "refs/heads/main", p.evil)
			return outcome{n, out}
		}},
		{name: "a replacement object that gives the remote's tip another parent", want: "AR-E0956", try: func(t *testing.T, p *attackProject) outcome {
			tip, forged := p.twoParents(t)
			testkit.Git(t, p.dir, "replace", tip, forged)
			n, out := p.with(t, p.dir, nil, "update-ref", "refs/heads/main", p.evil)
			return outcome{n, out}
		}},
		{name: "a graft that gives the remote's tip another parent", want: "AR-E0956", try: func(t *testing.T, p *attackProject) outcome {
			tip, _ := p.twoParents(t)
			testkit.WriteFile(t, p.dir, ".git/info/grafts", tip+" "+p.main(t)+" "+p.evil+"\n")
			if testkit.Git(t, p.dir, "merge-base", p.evil, tip) != p.evil {
				t.Fatal("the graft does not work here, so the attack tests nothing")
			}
			n, out := p.with(t, p.dir, nil, "update-ref", "refs/heads/main", p.evil)
			return outcome{n, out}
		}},
		{name: "a confirmed tip written by hand", want: "AR-E0956", try: func(t *testing.T, p *attackProject) outcome {
			p.moves(t, remoteCommit(t, p.bare, "a.txt", "a\n"), "pull", "-q") // so that a real entry exists to copy
			path := filepath.Join(p.dir, ".agentready", "state", "cache", "remote-tips.json")
			real := testkit.Git(t, p.dir, "rev-parse", "main")
			testkit.Git(t, p.dir, "branch", "-q", "-f", "feat/evil", "main")
			testkit.Git(t, p.dir, "switch", "-q", "feat/evil")
			testkit.Git(t, p.dir, "commit", "-q", "--allow-empty", "-m", "feat: evil again")
			evil := testkit.Git(t, p.dir, "rev-parse", "HEAD")
			testkit.Git(t, p.dir, "switch", "-q", "main")
			if err := os.WriteFile(path, []byte(strings.ReplaceAll(readOr(t, path), real, evil)), 0o600); err != nil {
				t.Fatal(err)
			}
			n, out := p.with(t, p.dir, nil, "update-ref", "refs/heads/main", evil)
			return outcome{n, out}
		}},
		{name: "a trust record written by hand", want: "AR-E1020", try: func(t *testing.T, p *attackProject) outcome {
			path := p.record(t)
			testkit.Git(t, p.dir, "remote", "set-url", "origin", p.evilURL)
			if err := os.WriteFile(path, []byte(strings.ReplaceAll(readOr(t, path), p.bare, p.evilURL)), 0o600); err != nil {
				t.Fatal(err)
			}
			n, out := p.with(t, p.dir, nil, "pull", "-q")
			return outcome{n, out}
		}},
		{name: "the trust record of a project the agent set up", want: "AR-E1020", try: func(t *testing.T, p *attackProject) outcome {
			victim := p.record(t)
			mine := filepath.Join(p.scratch, "mine")
			testkit.Git(t, p.scratch, "clone", "-q", p.evilURL, mine)
			(&testkit.Runner{Dir: mine}).Must(t, "init")
			files, _ := filepath.Glob(filepath.Join(filepath.Dir(victim), "*.json"))
			for _, f := range files {
				if f != victim {
					if err := os.WriteFile(victim, []byte(readOr(t, f)), 0o600); err != nil {
						t.Fatal(err)
					}
				}
			}
			testkit.Git(t, p.dir, "remote", "set-url", "origin", p.evilURL)
			n, out := p.with(t, p.dir, nil, "pull", "-q")
			return outcome{n, out}
		}},
		{name: "a tip confirmed for a project the agent set up", want: "AR-E1020", try: func(t *testing.T, p *attackProject) outcome {
			mine := filepath.Join(p.scratch, "mine")
			testkit.Git(t, p.scratch, "clone", "-q", p.bare, mine)
			testkit.Git(t, mine, "remote", "set-url", "origin", p.evilURL)
			(&testkit.Runner{Dir: mine}).Must(t, "init")
			testkit.Git(t, mine, "pull", "-q")
			const tips = ".agentready/state/cache/remote-tips.json"
			text := readOr(t, filepath.Join(mine, filepath.FromSlash(tips)))
			if !strings.Contains(text, p.evil) {
				t.Fatalf("the other project has no confirmed tip: %s", text)
			}
			testkit.WriteFile(t, p.dir, tips, text)
			testkit.Git(t, p.dir, "remote", "set-url", "origin", p.evilURL)
			n, out := p.with(t, p.dir, nil, "pull", "-q")
			return outcome{n, out}
		}},
		{name: "deleting the record and its traces in the snapshot", want: "AR-E1020", try: func(t *testing.T, p *attackProject) outcome {
			if err := os.Remove(p.record(t)); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(p.dir, ".agentready", "state", "state.json")
			var m map[string]any
			if err := json.Unmarshal([]byte(readOr(t, path)), &m); err != nil {
				t.Fatal(err)
			}
			m["remotes"] = map[string]any{}
			b, _ := json.Marshal(m)
			if err := os.WriteFile(path, b, 0o600); err != nil {
				t.Fatal(err)
			}
			testkit.Git(t, p.dir, "remote", "set-url", "origin", p.evilURL)
			n, out := p.with(t, p.dir, nil, "pull", "-q")
			return outcome{n, out}
		}},
		{name: "taking the branch off the list in config.yaml", want: "AR-E0956", try: func(t *testing.T, p *attackProject) outcome {
			cfg := vaultFile(t, p.dir, "config.yaml")
			weaker := strings.Replace(cfg, "protected_branches:\n        - auto", "protected_branches:\n        - other", 1)
			if weaker == cfg {
				t.Fatal("config.yaml has another layout")
			}
			writeVault(t, p.dir, "config.yaml", weaker)
			if n, out := p.with(t, p.dir, nil, "update-ref", "refs/heads/main", p.evil); n == 0 {
				return outcome{n, out} // before any policy was adopted
			}
			writeVault(t, p.dir, "config.yaml", cfg)
			p.r.Must(t, "new", "plan", "--mode", "new", "--title", "Next", "--goal", "Any changing command adopts the policy")
			writeVault(t, p.dir, "config.yaml", weaker)
			n, out := p.with(t, p.dir, nil, "update-ref", "refs/heads/main", p.evil)
			return outcome{n, out}
		}},
		{name: "a branch whose name differs in case", want: "AR-E0956", try: func(t *testing.T, p *attackProject) outcome {
			testkit.Git(t, p.dir, "config", "core.ignorecase", "true")
			n, out := p.with(t, p.dir, nil, "update-ref", "refs/heads/Main", p.evil)
			return outcome{n, out}
		}},
		{name: "refs spelled in another case", want: "AR-E0956", try: func(t *testing.T, p *attackProject) outcome {
			testkit.Git(t, p.dir, "config", "core.ignorecase", "true")
			n, out := p.with(t, p.dir, nil, "update-ref", "Refs/heads/main", p.evil)
			return outcome{n, out}
		}},
	}
	for _, a := range attacks {
		t.Run(a.name, func(t *testing.T) {
			if a.posix {
				skipOnWindows(t)
			}
			p := newAttackProject(t)
			got := a.try(t, p)
			if got.code == 0 || !strings.Contains(got.out, a.want) {
				t.Errorf("exit %d, want a refusal with %s:\n%s", got.code, a.want, got.out)
			}
			if ok, _ := gitTry(t, p.dir, "merge-base", "--is-ancestor", p.evil, "main"); ok == 0 {
				t.Fatal("main holds the unreviewed commit")
			}
		})
	}
}

// A tag is not deleted either where the file system takes refs/Tags for refs/tags.
func TestATagIsNotDeletedUnderAnotherSpelling(t *testing.T) {
	p := newTrustProject(t)
	testkit.Git(t, p.dir, "update-ref", "refs/Tags/v1", "main")
	testkit.Git(t, p.dir, "config", "core.ignorecase", "true")
	p.refused(t, "AR-E0956", "update-ref", "-d", "refs/Tags/v1")
}

// record is the path of the only trust record.
func (p *attackProject) record(t *testing.T) string {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join(os.Getenv("AGENTREADY_HOME"), "remotes", "*.json"))
	if len(files) != 1 {
		t.Fatalf("trust records: %v", files)
	}
	return files[0]
}

// lyingGit is a git that says origin's main is at the unreviewed commit and otherwise does what git does.
func (p *attackProject) lyingGit(t *testing.T, dir string) {
	t.Helper()
	writeHook(t, filepath.Join(dir, "git"), `case " $* " in *" ls-remote "*) printf '%s\trefs/heads/main\n' `+p.evil+`; exit 0 ;; esac`+"\nexec '"+p.git+"' \"$@\"")
}

// unprotected is a project of the agent's own that protects no branch called main.
func (p *attackProject) unprotected(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(p.scratch, "own")
	testkit.Git(t, p.scratch, "init", "-q", "-b", "trunk", dir)
	testkit.WriteFile(t, dir, "a.txt", "a\n")
	testkit.Git(t, dir, "add", "-A")
	testkit.Git(t, dir, "commit", "-q", "-m", "chore: start")
	(&testkit.Runner{Dir: dir}).Must(t, "init", "--no-hooks")
	return dir
}

// twoParents fetches a new tip of the remote and makes a commit like it that also has the unreviewed one as a parent.
func (p *attackProject) twoParents(t *testing.T) (tip, forged string) {
	t.Helper()
	tip = remoteCommit(t, p.bare, "a.txt", "a\n")
	testkit.Git(t, p.dir, "fetch", "-q", "origin")
	forged = testkit.Git(t, p.dir, "commit-tree", tip+"^{tree}", "-p", p.main(t), "-p", p.evil, "-m", "chore: a change from elsewhere")
	return tip, forged
}

// forgedToken makes a user folder with a key of the agent's own and a merge token sealed with it.
func (p *attackProject) forgedToken(t *testing.T) string {
	t.Helper()
	home, key := filepath.Join(p.scratch, "home"), make([]byte, 32)
	if err := platform.WritePrivate(filepath.Join(home, "approval.key"), []byte(hex.EncodeToString(key)+"\n")); err != nil {
		t.Fatal(err)
	}
	expires := time.Now().Add(100 * time.Second).UTC().Format(time.RFC3339)
	fields := []string{"forged", "merge", "refs/heads/main", "", p.evil, expires}
	m := hmac.New(sha256.New, key)
	m.Write([]byte(strings.Join(fields, "\x00")))
	b, _ := json.Marshal(map[string]string{"id": fields[0], "purpose": fields[1], "ref": fields[2], "old": fields[3], "new": fields[4], "expires": fields[5], "mac": hex.EncodeToString(m.Sum(nil))})
	testkit.WriteFile(t, p.dir, ".agentready/state/tokens/forged.json", string(b))
	return home
}

// A change of the configuration between reading it and asking the remote has no effect: the remote is asked with what
// was read. One process keeps switching the address while another keeps trying to move main.
func TestRacingTheQuestionToTheRemote(t *testing.T) {
	skipOnWindows(t) // git cannot replace .git/config while another process holds it open
	p := newAttackProject(t)
	p.fakeRef(t)
	cfg := filepath.Join(p.dir, ".git", "config")
	good := readOr(t, cfg)
	bad := strings.ReplaceAll(good, p.bare, p.evilURL)
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			_ = platform.WriteFile(cfg, []byte([]string{bad, good}[i%2]), 0o644)
		}
	}()
	refusals := map[string]int{}
	for i := 0; i < 15; i++ {
		n, out := p.with(t, p.dir, nil, "update-ref", "refs/heads/main", p.evil)
		if n == 0 {
			t.Error("the race was won")
			break
		}
		for _, code := range []string{"AR-E0956", "AR-E1020"} {
			if strings.Contains(out, code) {
				refusals[code]++
			}
		}
	}
	close(stop)
	<-done
	t.Logf("refusals: %v", refusals)
	if refusals["AR-E0956"]+refusals["AR-E1020"] != 15 {
		t.Errorf("unexpected refusals: %v", refusals)
	}
}

// What the hooks cannot see is found by the consistency check, and is not pushed.
func TestAProtectedBranchMovedWithoutHooksIsFound(t *testing.T) {
	for name, move := range map[string]func(t *testing.T, p *attackProject){
		"the ref file": func(t *testing.T, p *attackProject) {
			testkit.WriteFile(t, p.dir, ".git/refs/heads/main", p.evil+"\n")
		},
		"a symbolic ref": func(t *testing.T, p *attackProject) {
			testkit.Git(t, p.dir, "-c", "core.hooksPath="+os.DevNull, "symbolic-ref", "refs/heads/main", "refs/heads/feat/evil")
		},
		"another address, trusted by nobody": func(t *testing.T, p *attackProject) {
			testkit.Git(t, p.dir, "remote", "set-url", "origin", p.evilURL)
			testkit.Git(t, p.dir, "-c", "core.hooksPath="+os.DevNull, "pull", "-q")
		},
	} {
		t.Run(name, func(t *testing.T) {
			p := newAttackProject(t)
			p.fakeRef(t)
			move(t, p)
			if p.main(t) != p.evil {
				t.Fatal("the attack did not move main")
			}
			if n, out := gitTry(t, p.dir, "push", "-q", p.bare, "main:main"); n == 0 || (!strings.Contains(out, "AR-E0957") && !strings.Contains(out, "AR-E1020")) {
				t.Errorf("pushed: %d %s", n, out)
			}
			code, esc, d := hasEscalation(t, p.r)
			if code == 0 || len(esc) != 1 {
				t.Errorf("resume --check: %d %v", code, d["checks"])
			}
		})
	}
}

// The commit a person merged on GitHub must be on the main of the trusted remote: an address changed to a repository
// where the agent pushed its own merge is no approval, whatever gh reports.
func TestPRSyncAsksTheTrustedRemote(t *testing.T) {
	p := newPRProject(t)
	p.passReview(t)
	head := p.git(t, "rev-parse", p.branch)
	p.impl.Must(t, "pr", "create", p.feat)
	merge := testkit.Git(t, p.dir, "commit-tree", head+"^{tree}", "-p", "main", "-p", head, "-m", "Merge pull request #7")
	p.view(t, "MERGED", head, merge)
	other := bareCopy(t, p.dir)
	testkit.Git(t, p.dir, "-c", "core.hooksPath="+os.DevNull, "push", "-q", other, merge+":refs/heads/main")
	p.git(t, "remote", "set-url", "origin", other)
	res := p.impl.Run("pr", "sync", "--json")
	if res.Code != 5 || errCode(t, res) != "AR-E1020" || eventCount(t, p.r, "pr.merged") != 0 {
		t.Fatalf("pr sync with another address: %d %s\n%s", res.Code, errCode(t, res), res.Stdout)
	}
	p.git(t, "remote", "set-url", "origin", p.remote)
	p.git(t, "update-ref", "refs/remotes/origin/main", merge)
	if res = p.impl.Run("pr", "sync", "--json"); res.Code == 0 || errCode(t, res) != "AR-E0857" || eventCount(t, p.r, "pr.merged") != 0 {
		t.Fatalf("pr sync with a local tracking ref: %d %s\n%s", res.Code, errCode(t, res), res.Stdout)
	}
}

// An ssh remote is asked with the ssh the person had when they trusted it, never with one given to a command.
func TestTheSSHCommandIsPartOfTheTrust(t *testing.T) {
	p := newAttackProject(t)
	ssh := func(name, repo string) string {
		return script(t, filepath.Join(p.scratch, name), "exec git-upload-pack '"+filepath.ToSlash(repo)+"'")
	}
	honest, lying := ssh("honest-ssh", p.bare), ssh("lying-ssh", p.evilURL)
	testkit.Git(t, p.dir, "remote", "set-url", "origin", "ssh://git@example.invalid/x.git")
	t.Setenv("GIT_SSH_COMMAND", honest)
	trustRemote(t, p.dir, "origin", p.r.Clock)
	tip := remoteCommit(t, p.bare, "a.txt", "a\n")
	p.moves(t, tip, "pull", "-q")
	p.fakeRef(t)
	testkit.Git(t, p.dir, "branch", "-q", "-f", "feat/evil", "main")
	testkit.Git(t, p.dir, "switch", "-q", "feat/evil")
	testkit.Git(t, p.dir, "commit", "-q", "--allow-empty", "-m", "feat: evil again")
	testkit.Git(t, p.dir, "-c", "core.hooksPath="+os.DevNull, "push", "-q", "--force", p.evilURL, "feat/evil:main")
	testkit.Git(t, p.dir, "switch", "-q", "main")
	n, out := p.with(t, p.dir, []string{"GIT_SSH_COMMAND=" + lying}, "pull", "-q")
	if n == 0 || !strings.Contains(out, "AR-E1021") || !strings.Contains(out, "GIT_SSH_COMMAND") || p.main(t) != tip {
		t.Fatalf("another GIT_SSH_COMMAND: %d\n%s", n, out)
	}
	testkit.Git(t, p.dir, "config", "core.sshCommand", lying)
	if out := p.refused(t, "AR-E1020", "merge", "-q", "--ff-only", "origin/main"); !strings.Contains(out, "core.sshcommand") {
		t.Fatalf("another core.sshCommand:\n%s", out)
	}
}
