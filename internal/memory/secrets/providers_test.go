package secrets

import (
	"strings"
	"testing"
)

// The sample values are put together at run time, so no complete credential-shaped string sits in the source.
func TestAR_AC_01328_ProviderRulesNameTheService(t *testing.T) {
	hex := func(n int) string { return strings.Repeat("a1b2c3d4", n)[:n] }
	alnum := func(n int) string { return strings.Repeat("Ab3dEf7hIj", n)[:n] }
	cases := map[string]string{
		"SEC-SLACK-WEBHOOK":       "url: https://hooks.slack.com/" + "services/T000/B000/" + alnum(24),
		"SEC-STRIPE-KEY":          `key = "sk_` + `live_` + alnum(24) + `"`,
		"SEC-GOOGLE-OAUTH-SECRET": "client_secret: GOCSPX" + "-" + alnum(28),
		"SEC-NPM-TOKEN":           "//registry.npmjs.org/:_authToken=npm" + "_" + alnum(36),
		"SEC-HUGGINGFACE-TOKEN":   "HF=hf" + "_" + strings.Repeat("abcdefghijklmnopq", 2),
		"SEC-SENDGRID-KEY":        "SG" + "." + alnum(22) + "." + alnum(43),
		"SEC-SHOPIFY-TOKEN":       "shpat" + "_" + hex(32),
		"SEC-DIGITALOCEAN-TOKEN":  "dop" + "_v1_" + hex(64),
		"SEC-DOCKER-TOKEN":        "dckr" + "_pat_" + alnum(27),
		"SEC-AZURE-STORAGE-KEY":   "DefaultEndpointsProtocol=https;AccountName=x;AccountKey=" + alnum(86) + "==",
		"SEC-VAULT-TOKEN":         "VAULT_TOKEN=hvs" + "." + alnum(24),
		"SEC-GITLAB-TOKEN":        "token: glptt" + "-" + alnum(20),
		"SEC-DATABRICKS-TOKEN":    "dapi" + hex(32),
		"SEC-LINEAR-KEY":          "lin" + "_api_" + alnum(40),
	}
	for rule, line := range cases {
		fs := ScanLine("config.txt", 1, line)
		if len(fs) != 1 || fs[0].Rule != rule {
			t.Errorf("%s: %+v", rule, fs)
		}
		if !strings.Contains(Redact(line), Redacted(rule)) {
			t.Errorf("%s is not redacted: %s", rule, Redact(line))
		}
	}
	if fs := ScanLine("a.txt", 1, "sk_test_"+alnum(24)); len(fs) != 0 && fs[0].Rule == "SEC-STRIPE-KEY" {
		t.Errorf("a Stripe test key is not a live key: %+v", fs)
	}
	found := false
	for _, r := range Rules {
		found = found || r.ID == "SEC-SLACK-WEBHOOK"
	}
	if !found {
		t.Error("the provider rules are not listed in Rules")
	}
	f := Finding{Rule: "SEC-NPM-TOKEN", Path: "a.txt", Line: 3, Commit: "0123456789abcdef0123"}
	if f.Where() != "0123456789ab:a.txt:3" {
		t.Errorf("history place: %s", f.Where())
	}
}
