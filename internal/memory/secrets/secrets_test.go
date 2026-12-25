package secrets

import (
	"crypto/rand"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
)

// canary builds a secret-shaped value at run time, so no secret is ever committed.
func canary(prefix string, n int) string {
	const alnum = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	for i := range b {
		b[i] = alnum[int(b[i])%len(alnum)]
	}
	return prefix + string(b)
}

// random40 is a value that looks random and is the same in every run. The entropy rule lets a token pass that happens to
// be half made of word-like runs of letters, which about one random value in a hundred is, so a test of one value needs
// a fixed one.
func random40() string {
	const alnum = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
	h := sha512.Sum512([]byte("AgentReady"))
	b := make([]byte, 40)
	for i := range b {
		b[i] = alnum[int(h[i])%len(alnum)]
	}
	return string(b)
}

// TestEntropyFindsNearlyEveryRandomValue: the rule's price for not reporting identifiers stays small.
func TestEntropyFindsNearlyEveryRandomValue(t *testing.T) {
	missed := 0
	for i := 0; i < 2000; i++ {
		if len(ScanLine("app.go", 1, "value = "+canary("", 40))) == 0 {
			missed++
		}
	}
	if missed > 80 { // about 20 are expected
		t.Fatalf("%d of 2000 random values were not found", missed)
	}
}

func rules(fs []Finding) string {
	var r []string
	for _, f := range fs {
		r = append(r, f.Rule)
	}
	return strings.Join(r, ",")
}

func TestAR_AC_10041_SecretsAreFoundAndCanBeAllowed(t *testing.T) {
	gh := canary("gh"+"p_", 36)
	random := make([]byte, 30)
	_, _ = rand.Read(random)
	cases := []struct{ line, rule string }{
		{"token := \"" + gh + "\"", GitHubToken},
		{"-----BEGIN " + "RSA PRIVATE KEY-----", PrivateKey},
		{"id = " + canary("AK"+"IA", 0) + strings.ToUpper(canary("", 16)), AWSKey},
		{"OPENAI=" + canary("s"+"k-", 40), GenericToken},
		{`password = "` + canary("", 20) + `"`, Assignment},
		{"DATABASE_URL=postgres://app:" + canary("", 16) + "@db.internal:5432/app", ConnectionString},
	}
	for _, tc := range cases {
		if got := rules(ScanLine("config/app.env", 3, tc.line)); !strings.Contains(got, tc.rule) {
			t.Errorf("%s: found %q in %q", tc.rule, got, tc.line)
		}
	}
	f := ScanLine("main.go", 7, "token := \""+gh+"\"")
	if len(f) != 1 || f[0].Where() != "main.go:7" || f[0].Hash != Hash(gh) {
		t.Fatalf("finding: %+v", f)
	}
	// The inline marker exempts the rule it names, and only that rule.
	if got := ScanLine("main.go", 7, "token := \""+gh+"\" // "+AllowMarker+" "+GitHubToken); len(got) != 0 {
		t.Fatalf("marker: %+v", got)
	}
	if got := ScanLine("main.go", 7, "token := \""+gh+"\" // "+AllowMarker+" "+JWT); len(got) != 1 {
		t.Fatalf("marker names another rule: %+v", got)
	}
	// The allowlist exempts a value by path (or glob), rule and hash.
	list, err := ParseAllowlist([]byte("allow:\n- path: \"testdata/*.go\"\n  rule: " + GitHubToken + "\n  hash: " + Hash(gh) + "\n"))
	if err != nil {
		t.Fatal(err)
	}
	if !list.Allows(Finding{Rule: GitHubToken, Path: "testdata/x.go", Hash: Hash(gh)}) ||
		list.Allows(Finding{Rule: GitHubToken, Path: "main.go", Hash: Hash(gh)}) ||
		list.Allows(Finding{Rule: GitHubToken, Path: "testdata/x.go", Hash: Hash("other")}) {
		t.Fatal("allowlist matching")
	}
	if got := ScanLine("app.go", 1, "key = "+base64.RawURLEncoding.EncodeToString(random)); !strings.Contains(rules(got), Entropy) && len(got) == 0 {
		t.Logf("a random token was not flagged (the entropy rule misses a small share by design): %+v", got)
	}
}

func TestOrdinaryTextIsNotASecret(t *testing.T) {
	quiet := []string{
		`const PrivateKey = "SEC-PRIVATE-KEY"`,
		`password = "${DB_PASSWORD_FROM_ENV}"`,
		`token: "<your-token-here>"`,
		"func TestAR_AC_08061_ANewCommitAndANewPlanRevisionInvalidateTheApproval(t *testing.T) {",
		"commit 9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08",
		"see https://example.com/a/b/c/d/e/f/g/h/i/j/k/l",
		"postgres://user:" + "password@localhost/db", // built in two parts so that no scanner reads a URL with credentials here
	}
	for _, l := range quiet {
		if got := ScanLine("app.go", 1, l); len(got) != 0 {
			t.Errorf("false positive %s on %q", rules(got), l)
		}
	}
	if got := ScanLine("go.sum", 1, "golang.org/x/term v0.1.0 h1:"+canary("", 43)+"="); len(got) != 0 {
		t.Fatalf("lockfiles hold hashes: %+v", got)
	}
}

func TestScanDiffReadsAddedLinesWithTheirNumbers(t *testing.T) {
	tok := "gh" + "p_" + strings.Repeat("Q7w", 12)
	diff := "diff --git a/x.md b/x.md\n--- a/x.md\n+++ b/x.md\n@@ -3,0 +4,2 @@\n+plain\n+t " + tok + "\n" +
		"diff --git a/state/log b/state/log\n--- a/state/log\n+++ b/state/log\n@@ -0,0 +1 @@\n+" + tok + "\n" +
		"diff --git a/y.md b/y.md\n--- a/y.md\n+++ b/y.md\n@@ -1 +1 @@\n-old " + tok + "\n+new\n"
	got := ScanDiff([]byte(diff), func(p string) bool { return strings.HasPrefix(p, "state/") })
	if len(got) != 1 || got[0].Where() != "x.md:5" || got[0].Rule != GitHubToken {
		t.Fatalf("findings: %+v", got)
	}
	if n := len(ScanDiff([]byte(diff), nil)); n != 2 {
		t.Fatalf("without skip: %d", n)
	}
}

// TestScanDiffKeepsContentThatLooksLikeAHeader: an added line "++ state/x" reads "+++ state/x" in the diff; it must
// not switch the scan to a skipped file and hide the secret on the next line.
func TestScanDiffKeepsContentThatLooksLikeAHeader(t *testing.T) {
	tok := "gh" + "p_" + strings.Repeat("Q7w", 12)
	diff := "diff --git a/x.md b/x.md\n--- a/x.md\n+++ b/x.md\n@@ -1,0 +1,3 @@\n+plain\n+++ state/log\n+t " + tok + "\n"
	got := ScanDiff([]byte(diff), func(p string) bool { return strings.HasPrefix(p, "state/") })
	if len(got) != 1 || got[0].Where() != "x.md:3" {
		t.Fatalf("findings: %+v", got)
	}
}

func TestRedactReplacesValuesAndKeepsEverythingElse(t *testing.T) {
	gh := "gh" + "p_" + strings.Repeat("Zx9", 12)
	aws := "AK" + "IA" + "Q3XZ7WTPLM2RNB4K"
	in := "curl -H 'Authorization: token " + gh + "'\nexport AWS_ACCESS_KEY_ID=" + aws + "\ngit clone https://bot:" + "s3cr3t" + "passw0rd@example.com/r.git\nplain line"
	got := Redact(in)
	for _, v := range []string{gh, aws, "s3cr3tpassw0rd"} {
		if strings.Contains(got, v) {
			t.Fatalf("%q survived:\n%s", v, got)
		}
	}
	for _, want := range []string{Redacted(GitHubToken), Redacted(AWSKey), Redacted(ConnectionString), "\nplain line", "https://bot:"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q:\n%s", want, got)
		}
	}
	if Redact("nothing secret here, a1b2c3") != "nothing secret here, a1b2c3" {
		t.Fatal("text without a secret is unchanged")
	}
	key := "-----BEGIN " + "RSA PRIVATE KEY-----\nMIIEow\nIBAAKC\n-----END " + "RSA PRIVATE KEY-----\nafter"
	if got := Redact(key); got != Redacted(PrivateKey)+"\nafter" {
		t.Fatalf("a whole key block goes: %q", got)
	}
	if HasSecret("sha256:" + strings.Repeat("ab", 32)) {
		t.Fatal("digests are not redacted")
	}
}

func TestRedactJSONKeepsDocumentsValid(t *testing.T) {
	gh := "gh" + "p_" + strings.Repeat("Zx9", 12)
	doc := []byte(`{"reason":"the command curl -H \"token ` + gh + `\" reaches the network","list":["` + gh + `",1]}` + "\n")
	out := RedactJSON(doc)
	var v map[string]any
	if err := json.Unmarshal(out, &v); err != nil || strings.Contains(string(out), gh) || out[len(out)-1] != '\n' {
		t.Fatalf("%v %s", err, out)
	}
	plain := []byte(`{"ok":true}`)
	if string(RedactJSON(plain)) != string(plain) {
		t.Fatal("a document without a secret comes back byte for byte")
	}
}

// A Windows path written into a JSON record, such as the engine path in kit/adapters.json, is a path like a slash
// path, not a secret, even when one of its folder names is long and random-looking. A random value next to a single
// backslash is still found.
func TestWindowsPathsAreNotSecrets(t *testing.T) {
	folder := "TestAR_AC_01113_DoctorAdapters" + canary("", 12)
	quiet := []string{
		`  "engine": "C:\\Users\\RUNNER~1\\AppData\\Local\\Temp\\` + folder + `\\001\\agentready.exe",`,
		`engine = C:\Users\me\AppData\Local\Temp\` + folder + `\b001\agentready.exe`,
		`  "engine": "\\\\server\\share\\` + folder + `\\agentready.exe",`,
	}
	for _, l := range quiet {
		if got := ScanLine("kit/adapters.json", 5, l); len(got) != 0 {
			t.Errorf("false positive %s on %q", rules(got), l)
		}
	}
	loud := `value = x\` + random40()
	if got := ScanLine("app.go", 1, loud); len(got) != 1 || got[0].Rule != Entropy {
		t.Errorf("a random value beside one backslash is still a secret: %+v", got)
	}
}
