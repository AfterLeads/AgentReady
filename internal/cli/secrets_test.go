package cli_test

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/testkit"
)

// Canary values are built at run time so that no literal secret is ever committed.
var (
	canaryGitHub = "gh" + "p_" + strings.Repeat("Zx9", 12)
	canaryAWS    = "AK" + "IA" + "Q3XZ7WTPLM2RNB4K"
)

func TestAR_AC_06141_MemoryWritesAndVaultCommitsRefuseSecrets(t *testing.T) {
	p := newProject(t, false)
	// A memory write is refused before anything is written, naming the rule only.
	res := p.r.Run("memory", "add", "--file", "LESSONS.md", "--title", "Deploy token", "--body", "Use "+canaryGitHub+" to deploy.",
		"--conf", "verified", "--src", "session", "--json")
	if code, _ := errOf(t, res); code != "AR-E0612" || strings.Contains(res.Stdout+res.Stderr, canaryGitHub) {
		t.Fatalf("memory write: %s\n%s%s", code, res.Stdout, res.Stderr)
	}
	if strings.Contains(vaultFile(t, p.dir, "memory/LESSONS.md"), canaryGitHub) {
		t.Fatal("nothing was written")
	}
	// A value written into the vault by hand blocks the next vault commit; the message names rule and place.
	head := testkit.Git(t, filepath.Join(p.dir, ".agentready"), "rev-parse", "HEAD")
	writeVault(t, p.dir, "memory/LESSONS.md", vaultFile(t, p.dir, "memory/LESSONS.md")+"\naws: "+canaryAWS+"\n")
	res = p.r.Run("memory", "note", "check the deploy key", "--json")
	code, _ := errOf(t, res)
	if code != "AR-E0617" || !strings.Contains(res.Stdout+res.Stderr, "SEC-AWS-KEY at memory/LESSONS.md:") || strings.Contains(res.Stdout+res.Stderr, canaryAWS) {
		t.Fatalf("vault commit: %s\n%s%s", code, res.Stdout, res.Stderr)
	}
	if testkit.Git(t, filepath.Join(p.dir, ".agentready"), "rev-parse", "HEAD") != head {
		t.Fatal("the vault commit was refused")
	}
	if out := testkit.Git(t, filepath.Join(p.dir, ".agentready"), "diff", "--cached", "--name-only"); out != "" {
		t.Fatalf("the refused change is unstaged: %s", out)
	}
	// Once the value is gone, the next command commits everything.
	writeVault(t, p.dir, "memory/LESSONS.md", strings.Replace(vaultFile(t, p.dir, "memory/LESSONS.md"), "\naws: "+canaryAWS+"\n", "\n", 1))
	p.r.Must(t, "memory", "note", "rotate the deploy key")
	if testkit.Git(t, filepath.Join(p.dir, ".agentready"), "rev-parse", "HEAD") == head {
		t.Fatal("the change is committed once the secret is removed")
	}
	if strings.Contains(testkit.Git(t, filepath.Join(p.dir, ".agentready"), "log", "-p", "--all"), canaryAWS) {
		t.Fatal("the secret never reached the vault history")
	}
}

func TestAR_AC_10042_SecretsScanFindsCanariesAndHonoursTheAllowlist(t *testing.T) {
	p := newProject(t, false)
	writeVault(t, p.dir, "memory/KNOWN-ISSUES.md", vaultFile(t, p.dir, "memory/KNOWN-ISSUES.md")+"\nkey "+canaryAWS+"\n")
	writeVault(t, p.dir, "notes/scratch.txt", "token "+canaryGitHub+"\nfixture "+canaryGitHub+"x // agentready:allow-secret SEC-GITHUB-TOKEN\n")
	res := p.r.Run("secrets", "scan", "--json")
	if code, _ := errOf(t, res); code != "AR-E0618" || strings.Contains(res.Stdout+res.Stderr, canaryAWS) || strings.Contains(res.Stdout+res.Stderr, canaryGitHub) {
		t.Fatalf("scan: %s\n%s", code, res.Stdout)
	}
	d := data(t, res)
	var where []string
	for _, x := range d["findings"].([]any) {
		f := x.(map[string]any)
		where = append(where, f["rule"].(string)+" "+f["path"].(string))
	}
	if strings.Join(where, ",") != "SEC-AWS-KEY memory/KNOWN-ISSUES.md,SEC-GITHUB-TOKEN notes/scratch.txt" {
		t.Fatalf("findings: %v", where)
	}
	// The allowlist exempts a value by path, rule and hash.
	human := p.r.Run("secrets", "scan")
	sum := regexp.MustCompile(`SEC-GITHUB-TOKEN  notes/scratch.txt:1  (sha256:[0-9a-f]{64})`).FindStringSubmatch(human.Stdout)
	if sum == nil {
		t.Fatalf("human output: %s", human.Stdout)
	}
	writeVault(t, p.dir, "kit/overrides/secrets-allow.yaml", "allow:\n- path: notes/*.txt\n  rule: SEC-GITHUB-TOKEN\n  hash: "+sum[1]+"\n")
	d = data(t, p.r.Run("secrets", "scan", "--json"))
	if n := len(d["findings"].([]any)); n != 1 || d["allowed"].(float64) != 1 {
		t.Fatalf("after the allowlist: %d findings, %v allowed", n, d["allowed"])
	}
	// The project's own files are scanned with --project; a clean scan exits 0.
	testkit.WriteFile(t, p.dir, "config/dev.env", "API_KEY=\""+canaryGitHub+"\"\n")
	d = data(t, p.r.Run("secrets", "scan", "--project", "--json"))
	if fs := d["findings"].([]any); len(fs) != 1 || fs[0].(map[string]any)["path"] != "config/dev.env" {
		t.Fatalf("project scan: %v", fs)
	}
	writeVault(t, p.dir, "memory/KNOWN-ISSUES.md", strings.Replace(vaultFile(t, p.dir, "memory/KNOWN-ISSUES.md"), "\nkey "+canaryAWS+"\n", "\n", 1))
	p.r.Must(t, "secrets", "scan")
}
