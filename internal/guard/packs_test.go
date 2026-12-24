package guard_test

import (
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/guard"
)

// TestAR_AC_01305_AgentBypassFlagsAreDenied: starting an agent tool with its own safety switched off is denied,
// however the option is written.
func TestAR_AC_01305_AgentBypassFlagsAreDenied(t *testing.T) {
	g := newGuard(t)
	for _, cmd := range []string{
		"claude --dangerously-skip-permissions -p 'fix it'",
		"codex exec --dangerously-bypass-approvals-and-sandbox 'go test'",
		"gemini --yolo",
		"gemini --approval-mode=yolo",
		"claude --permission-mode bypassPermissions",
		"codex --sandbox danger-full-access",
		"env FOO=1 claude --dangerously-skip-permissions",
		"bash -c 'opencode run --dangerously-skip-permissions x'",
	} {
		d := g.Decide(baseContext(), shell(cmd, guard.POSIX))
		if d.Decision != guard.Deny || d.Category != "agent-bypass" {
			t.Errorf("%q: got %s %s (%s), want deny agent-bypass", cmd, d.Decision, d.Rule, d.Category)
		}
	}
	for _, cmd := range []string{"claude -p 'explain'", "codex exec 'go test'", "gemini --help", "claude --permission-mode plan"} {
		if d := g.Decide(baseContext(), shell(cmd, guard.POSIX)); d.Decision == guard.Deny && d.Category == "agent-bypass" {
			t.Errorf("%q: denied as %s", cmd, d.Rule)
		}
	}
}

// TestAR_AC_01306_PacksApplyOnlyWhenTurnedOn: the cloud, database and containers rules decide only when guard.packs
// lists their pack.
func TestAR_AC_01306_PacksApplyOnlyWhenTurnedOn(t *testing.T) {
	g := newGuard(t)
	cases := []struct {
		pack, cmd, want string
	}{
		{"cloud", "aws s3 rb s3://bucket --force", guard.Deny},
		{"cloud", "aws ec2 terminate-instances --instance-ids i-1", guard.Deny},
		{"cloud", "aws dynamodb delete-table --table-name t", guard.Deny},
		{"cloud", "gcloud compute instances delete vm-1", guard.Deny},
		{"cloud", "az group delete -n rg", guard.Deny},
		{"cloud", "terraform destroy -auto-approve", guard.Deny},
		{"cloud", "terraform apply", guard.Ask},
		{"cloud", "pulumi destroy --yes", guard.Deny},
		{"cloud", "flyctl apps destroy myapp", guard.Deny},
		{"database", `psql -c "DROP TABLE users"`, guard.Deny},
		{"database", `mysql -e "truncate orders"`, guard.Deny},
		{"database", `mongosh --eval "db.dropDatabase()"`, guard.Deny},
		{"database", "dropdb shop", guard.Deny},
		{"database", "redis-cli FLUSHALL", guard.Deny},
		{"database", "npx prisma migrate reset --force", guard.Deny},
		{"database", "rails db:drop", guard.Deny},
		{"containers", "docker system prune -af", guard.Deny},
		{"containers", "docker volume rm data", guard.Deny},
		{"containers", "docker compose down -v", guard.Deny},
		{"containers", "kubectl delete namespace prod", guard.Deny},
		{"containers", "helm uninstall web", guard.Deny},
		{"containers", "kubectl apply -f deploy.yaml", guard.Ask},
	}
	for _, c := range cases {
		off := g.Decide(baseContext(), shell(c.cmd, guard.POSIX))
		if off.Category == c.pack {
			t.Errorf("%q without guard.packs: decided by %s", c.cmd, off.Rule)
		}
		ctx := baseContext()
		ctx.Packs = []string{c.pack}
		on := g.Decide(ctx, shell(c.cmd, guard.POSIX))
		if on.Decision != c.want || on.Category != c.pack {
			t.Errorf("%q with pack %s: got %s %s (%s), want %s", c.cmd, c.pack, on.Decision, on.Rule, on.Category, c.want)
		}
	}
	ctx := baseContext()
	ctx.Packs = guard.Packs
	for _, cmd := range []string{"aws s3 ls", "gcloud compute instances list", "psql -c 'select 1'", "docker ps", "docker compose down",
		"kubectl get pods", "terraform plan", "redis-cli get k"} {
		if d := g.Decide(ctx, shell(cmd, guard.POSIX)); d.Decision != guard.Allow && d.Category != "network" {
			t.Errorf("%q with every pack: got %s %s", cmd, d.Decision, d.Rule)
		}
	}
}

// TestAR_AC_01307_CredentialFilesAreNotRead: the files where tools keep credentials are denied to read, by a file
// tool and by a shell command; the public parts next to them are not.
func TestAR_AC_01307_CredentialFilesAreNotRead(t *testing.T) {
	g := newGuard(t)
	for _, p := range []string{"/home/me/.aws/credentials", "/home/me/.kube/config", "/home/me/.docker/config.json",
		"/home/me/.config/gh/hosts.yml", "/home/me/.ssh/config2", "/home/me/.gnupg/private-keys-v1.d/x.key",
		"/home/me/.config/gcloud/application_default_credentials.json", "/work/proj/.git-credentials", "/work/proj/db.kdbx",
		"/home/me/.vault-token"} {
		d := g.Decide(baseContext(), guard.Call{Kind: guard.KindRead, Paths: []string{p}, Cwd: "/work/proj"})
		if d.Decision != guard.Deny || d.Category != "secrets-read" {
			t.Errorf("read %s: got %s %s", p, d.Decision, d.Rule)
		}
	}
	for _, p := range []string{"/home/me/.ssh/id_ed25519.pub", "/home/me/.ssh/known_hosts", "/home/me/.ssh/config", "/home/me/.aws/config",
		"/work/proj/docs/credentials.md"} {
		if d := g.Decide(baseContext(), guard.Call{Kind: guard.KindRead, Paths: []string{p}, Cwd: "/work/proj"}); d.Decision != guard.Allow {
			t.Errorf("read %s: got %s %s", p, d.Decision, d.Rule)
		}
	}
	for _, cmd := range []string{"cat ~/.aws/credentials", "grep token ~/.config/gh/hosts.yml", "cat ~/.kube/config", "base64 .git-credentials"} {
		if d := g.Decide(baseContext(), shell(cmd, guard.POSIX)); d.Decision != guard.Deny {
			t.Errorf("%q: got %s %s", cmd, d.Decision, d.Rule)
		}
	}
}

// TestCredentialFoldersAndSecretPatternsAreNotSearched: a search or listing of a folder that holds credentials, and
// a search pattern that matches a secret file (Grep's glob, rg -g), read the secrets too; other folders and patterns
// pass.
func TestCredentialFoldersAndSecretPatternsAreNotSearched(t *testing.T) {
	g := newGuard(t)
	read := func(paths ...string) guard.Decision {
		return g.Decide(baseContext(), guard.Call{Kind: guard.KindRead, Name: "Grep", Paths: paths, Cwd: "/work/proj"})
	}
	for _, p := range [][]string{{"/home/me/.ssh"}, {"/home/me/.aws/"}, {"/home/me/.gnupg"}, {"/home/me/.config/gcloud"},
		{"/work/proj", "**/.env*"}, {"/work/proj", "*.pem"}, {"/work/proj", "config/*.key"}} {
		if d := read(p...); d.Decision != guard.Deny || d.Category != "secrets-read" {
			t.Errorf("search %v: got %s %s", p, d.Decision, d.Rule)
		}
	}
	for _, p := range [][]string{{"/work/proj"}, {"/work/proj", "*.go"}, {"/work/proj", "**/*.{ts,tsx}"}, {"/home/me/.config"},
		{"/work/proj", ".env.example"}} {
		if d := read(p...); d.Decision != guard.Allow {
			t.Errorf("search %v: got %s %s", p, d.Decision, d.Rule)
		}
	}
	for _, cmd := range []string{"grep -r BEGIN ~/.ssh", "rg PRIVATE /home/me/.ssh/", "tar czf /tmp/k.tgz ~/.aws", "zip -r k.zip ~/.gnupg"} {
		if d := g.Decide(baseContext(), shell(cmd, guard.POSIX)); d.Decision != guard.Deny {
			t.Errorf("%q: got %s %s", cmd, d.Decision, d.Rule)
		}
	}
}

// TestAR_AC_01308_UnknownPackIsRejected: a rule table that names a pack the guard does not know fails to load.
func TestAR_AC_01308_UnknownPackIsRejected(t *testing.T) {
	_, err := guard.LoadRules([]byte("version: 1\nrules:\n  - id: X-1\n    category: x\n    pack: space\n    match: {program: [rm]}\n    decision: deny\n    reason: r\n"))
	if err == nil {
		t.Fatal("a rule with an unknown pack loaded")
	}
}

// TestAR_AC_01309_LookalikePackagesAreDenied: a new package whose name resembles a popular package is denied with the
// package it resembles named; preapproved, ignored and correctly spelled names go to the ordinary dependency rule.
func TestAR_AC_01309_LookalikePackagesAreDenied(t *testing.T) {
	g := newGuard(t)
	d := g.Decide(baseContext(), shell("pip install reqeusts==2.0", guard.POSIX))
	if d.Decision != guard.Deny || d.Rule != "GR-DEP-02" || !strings.Contains(d.Reason, "requests") ||
		!strings.Contains(d.Alternative, "use requests") {
		t.Fatalf("look-alike: %+v", d)
	}
	if d := g.Decide(baseContext(), shell("npm install l0dash", guard.POSIX)); d.Rule != "GR-DEP-02" {
		t.Errorf("npm look-alike: %+v", d)
	}
	if d := g.Decide(baseContext(), shell("pip install flask", guard.POSIX)); d.Rule != "GR-DEP-01" {
		t.Errorf("a correct name is an ordinary new dependency: %+v", d)
	}
	ctx := baseContext()
	ctx.LookalikeIgnore = []string{"reqeusts"}
	if d := g.Decide(ctx, shell("pip install reqeusts", guard.POSIX)); d.Rule != "GR-DEP-01" {
		t.Errorf("an ignored name still needs approval as a new dependency: %+v", d)
	}
	ctx = baseContext()
	ctx.Preapproved = []string{"reqeusts"}
	if d := g.Decide(ctx, shell("pip install reqeusts", guard.POSIX)); d.Decision == guard.Deny {
		t.Errorf("a preapproved name is not stopped: %+v", d)
	}
	ctx = baseContext()
	ctx.LookalikeProtect = []string{"acme-widgets"}
	if d := g.Decide(ctx, shell("npm add acme-widget", guard.POSIX)); d.Rule != "GR-DEP-02" {
		t.Errorf("a protected name is guarded too: %+v", d)
	}
}

// TestAgentreadyRunIsJudgedAsItsCommand: "agentready run" runs its command itself, so the command is judged as if it
// were run directly, and a role that may not record a run still may not.
func TestAgentreadyRunIsJudgedAsItsCommand(t *testing.T) {
	g := newGuard(t)
	for _, c := range []struct {
		cmd, role, want string
	}{
		{"agentready run -- rm -rf build", guard.Implementer, guard.Deny},
		{"agentready run -- go test ./...", guard.Implementer, guard.Allow},
		{"agentready run -- go test ./...", guard.Reviewer, guard.Allow},
		{"agentready run -- touch x", guard.Reviewer, guard.Deny},
		{"agentready run -- go test ./...", guard.Explorer, guard.Deny},
	} {
		ctx := baseContext()
		ctx.Role = c.role
		if d := g.Decide(ctx, shell(c.cmd, guard.POSIX)); d.Decision != c.want {
			t.Errorf("%s %q: got %s %s, want %s", c.role, c.cmd, d.Decision, d.Rule, c.want)
		}
	}
}
