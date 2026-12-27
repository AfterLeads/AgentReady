package hooks

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/config"
)

func conventionalPolicy() config.Commit {
	return config.Commit{Style: "conventional", Types: []string{"feat", "fix", "docs", "chore"}, HeaderMax: 72, Trailer: "Refs"}
}

func TestAR_AC_09211_TheMessagePolicyIsChecked(t *testing.T) {
	c := conventionalPolicy()
	cases := []struct {
		name, msg string
		want      string // a fragment of the single problem expected; "" means accepted
	}{
		{"conventional", "feat(auth): add sign-in\n\nRefs: AR-TASK-0001", ""},
		{"breaking with no scope", "fix!: drop the old flag", ""},
		{"comments and scissors are ignored", "docs: tidy\n# a comment\n# ------------------------ >8 ------------------------\nanything", ""},
		{"git merge message", "Merge branch 'feat/x' into main", ""},
		{"pull request merge", "Merge pull request #3: Stage 1", ""},
		{"empty", "# only comments\n", "empty"},
		{"not conventional", "Added sign-in", "type(scope): subject"},
		{"unknown type", "perf(db): faster", "is not one of git.commit.types"},
		{"bad scope", "feat(Auth): add", "scope (Auth)"},
		{"too long", "feat: " + strings.Repeat("x", 80), "more than git.commit.header_max (72)"},
		{"no blank line", "feat: add\nbody right away", "blank line"},
		{"fixup", "fixup! feat: add", "autosquash"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := CheckMessage(c, CleanMessage(tc.msg)) // as git stores a message from the editor
			if tc.want == "" {
				if len(got) != 0 {
					t.Fatalf("accepted expected, got %q", got)
				}
				return
			}
			if !strings.Contains(strings.Join(got, " | "), tc.want) {
				t.Fatalf("want a problem with %q, got %q", tc.want, got)
			}
		})
	}
	if got := CheckMessage(c, "# feat: add sign-in"); len(got) != 1 {
		t.Fatalf("a header that git commit -m stores with its #: %q", got)
	}
	t.Run("regex style", func(t *testing.T) {
		r := config.Commit{Style: "regex", Regex: `^\[[A-Z]+-\d+\] .+`}
		if p := CheckMessage(r, "[AR-12] add"); len(p) != 0 {
			t.Fatalf("regex accepted: %q", p)
		}
		if p := CheckMessage(r, "add"); len(p) != 1 || !strings.Contains(p[0], "git.commit.regex") {
			t.Fatalf("regex refused: %q", p)
		}
	})
	t.Run("signoff", func(t *testing.T) {
		s := conventionalPolicy()
		s.Signoff = true
		if p := CheckMessage(s, "feat: a\n\nSigned-off-by: A <a@example.com>"); len(p) != 0 {
			t.Fatalf("signed: %q", p)
		}
		if p := CheckMessage(s, "feat: a"); len(p) != 1 {
			t.Fatalf("unsigned: %q", p)
		}
	})
}

func TestTrailerReadsTheLastParagraphOnly(t *testing.T) {
	msg := "feat: a\n\nRefs: AR-TASK-0009 in the body\n\nrefs: AR-TASK-0001, AR-TASK-0002\nCo-Authored-By: X"
	got := Trailer(msg, "Refs")
	if strings.Join(got, ",") != "AR-TASK-0001,AR-TASK-0002" {
		t.Fatalf("trailer: %q", got)
	}
	// 'git commit -m' keeps lines that look like comments, so they do not hide what follows them.
	if got := Trailer("feat: a\n\nRefs: AR-TASK-0001\n# ------------------------ >8 ------------------------\n\nmore", "Refs"); got != nil {
		t.Fatalf("a trailer that is not in the last paragraph: %q", got)
	}
	if Trailer("feat: a", "Refs") != nil {
		t.Fatal("a one-paragraph message has no trailer block")
	}
}

func TestShimRunsTheEngineAndFailsClosed(t *testing.T) {
	s := Shim("/opt/it's here/agentready", "pre-commit", Pins{})
	if !IsShim([]byte(s)) || ShimEngine([]byte(s)) != "/opt/it's here/agentready" {
		t.Fatalf("shim engine: %q", ShimEngine([]byte(s)))
	}
	if !strings.Contains(s, `exec "$AR" hook pre-commit "$@"`) || !strings.Contains(s, "exit 1") {
		t.Fatalf("pre-commit shim:\n%s", s)
	}
	if p := Shim("/x/agentready", "post-commit", Pins{}); strings.Contains(p, "exit 1") || !strings.Contains(p, "exit 0") {
		t.Fatalf("post-commit never blocks:\n%s", p)
	}
	if IsShim([]byte("#!/bin/sh\nmake lint\n")) {
		t.Fatal("a foreign hook is not a shim")
	}
	pins := Pins{Home: "/home/o'neil/.local/share/agentready", Git: "/usr/lib/git-core/git", Git2: "/usr/bin/git", Vault: "/srv/vault"}
	if got := ShimPins([]byte(Shim("/x/agentready", "pre-push", pins))); !reflect.DeepEqual(got, pins) {
		t.Fatalf("the pins read back: %+v", got)
	}
	if strings.Contains(Shim("/x/agentready", "pre-push", pins)[strings.Index(Shim("/x/agentready", "pre-push", pins), "fi\n"):], "[") {
		t.Fatal("a pin rests on a test, which a shell function in the environment can replace")
	}
	if got := ShimPins([]byte(s)); !reflect.DeepEqual(got, Pins{}) {
		t.Fatalf("a shim without pins: %+v", got)
	}
}

// TestEditedFindsLinesOfAPerson: a removal keeps them, and does not keep what an older version of AgentReady wrote.
func TestEditedFindsLinesOfAPerson(t *testing.T) {
	shim := Shim(`C:/Program Files/o'neil/agentready.exe`, "pre-commit", Pins{Home: "/h", Git: "/g", Git2: "/g2", Vault: "/v"})
	old := "#!/bin/sh\n" + Marker + "\nAR=\"/usr/bin/agentready\"\nif [ ! -x \"$AR\" ]; then\n  echo \"AgentReady: engine not found.\" >&2\n  exit 1\nfi\nexec \"$AR\" hook pre-commit \"$@\"\n"
	for _, s := range []string{shim, old, strings.ReplaceAll(shim, "\n", "\r\n"), Shim("/x", "post-merge", Pins{})} {
		if Edited([]byte(s)) {
			t.Errorf("nobody edited:\n%s", s)
		}
	}
	for _, line := range []string{"npm test", "# my note", "  npm test"} {
		if !Edited([]byte(shim + line + "\n")) {
			t.Errorf("%q is a person's", line)
		}
	}
	if !IsWholeShim([]byte(shim)) || IsWholeShim([]byte("#!/bin/sh\necho x\n"+shim)) || IsWholeShim([]byte("notes on "+Marker)) {
		t.Error("a whole shim starts with the shim's first lines")
	}
}

func TestParsersReadGitsHookInput(t *testing.T) {
	z := strings.Repeat("0", 40)
	a, b := strings.Repeat("a", 40), strings.Repeat("b", 40)
	u := ParseRefUpdates([]byte(z + " " + a + " refs/heads/x\n" + a + " " + z + " refs/heads/y\n\n"))
	if len(u) != 2 || !u[0].Created() || !u[1].Deleted() || u[0].Ref != "refs/heads/x" {
		t.Fatalf("ref updates: %+v", u)
	}
	p := ParsePush([]byte("refs/heads/main " + a + " refs/heads/main " + b + "\n(delete) " + z + " refs/heads/old " + b + "\n"))
	if len(p) != 2 || p[0].Deletion() || !p[1].Deletion() || p[1].RemoteRef != "refs/heads/old" {
		t.Fatalf("push: %+v", p)
	}
}

func TestAR_AC_00171_HookManagersAreDetectedAndGetSnippets(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{".husky/pre-commit", "lefthook.yml", ".pre-commit-config.yaml"} {
		p := filepath.Join(dir, filepath.FromSlash(f))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ms := DetectManagers(dir, "")
	var names []string
	for _, m := range ms {
		names = append(names, m.Name)
		if sn := Snippet(m, "/usr/local/bin/agentready"); !strings.Contains(sn, "'/usr/local/bin/agentready' hook pre-commit") {
			t.Fatalf("%s snippet:\n%s", m.Name, sn)
		}
	}
	if strings.Join(names, ",") != "husky,lefthook,pre-commit" {
		t.Fatalf("managers: %v", names)
	}
	if ms := DetectManagers(t.TempDir(), ".husky/_"); len(ms) != 1 || ms[0].Name != "husky" {
		t.Fatalf("husky by core.hooksPath: %v", ms)
	}
}
