package secrets

import "regexp"

// Provider rules: credentials whose format a service fixes, so a match is a secret with few false alarms. They run
// before the generic rules, so a value is named by its provider.
var providers = []struct {
	id, detects, re string
}{
	{"SEC-SLACK-WEBHOOK", "Slack incoming webhook and workflow URLs", `(https://hooks\.slack\.com/(?:services|workflows|triggers)/[A-Za-z0-9+/_-]{20,})`},
	{"SEC-DISCORD-WEBHOOK", "Discord webhook URLs", `(https://(?:ptb\.|canary\.)?discord(?:app)?\.com/api/webhooks/[0-9]+/[A-Za-z0-9_-]{60,})`},
	{"SEC-STRIPE-KEY", "Stripe live secret and restricted keys (sk_live_, rk_live_)", `\b((?:sk|rk)_live_[A-Za-z0-9]{20,})`},
	{"SEC-GOOGLE-OAUTH-SECRET", "Google OAuth client secrets (GOCSPX-)", `\b(GOCSPX-[A-Za-z0-9_-]{28})`},
	{"SEC-NPM-TOKEN", "npm access tokens (npm_)", `\b(npm_[A-Za-z0-9]{36})\b`},
	{"SEC-PYPI-TOKEN", "PyPI upload tokens (pypi-)", `\b(pypi-AgEIcHlwaS5vcmc[A-Za-z0-9_-]{50,})`},
	{"SEC-HUGGINGFACE-TOKEN", "Hugging Face access tokens (hf_)", `\b(hf_[A-Za-z]{34})\b`},
	{"SEC-SENDGRID-KEY", "SendGrid API keys (SG.)", `\b(SG\.[A-Za-z0-9_-]{22}\.[A-Za-z0-9_-]{43})\b`},
	{"SEC-TWILIO-KEY", "Twilio API key identifiers (SK)", `\b(SK[0-9a-f]{32})\b`},
	{"SEC-SHOPIFY-TOKEN", "Shopify access tokens and shared secrets (shpat_, shpca_, shppa_, shpss_)", `\b(shp(?:at|ca|pa|ss)_[a-fA-F0-9]{32})\b`},
	{"SEC-DIGITALOCEAN-TOKEN", "DigitalOcean tokens (dop_v1_, doo_v1_, dor_v1_)", `\b(do[opr]_v1_[a-f0-9]{64})\b`},
	{"SEC-DOCKER-TOKEN", "Docker Hub personal access tokens (dckr_pat_)", `\b(dckr_pat_[A-Za-z0-9_-]{27,})`},
	{"SEC-AZURE-STORAGE-KEY", "Azure storage account keys in connection strings (AccountKey=)", `AccountKey=([A-Za-z0-9+/]{86}==)`},
	{"SEC-VAULT-TOKEN", "HashiCorp Vault service and batch tokens (hvs., hvb.)", `\b(hv[sb]\.[A-Za-z0-9_-]{24,})`},
	{"SEC-GITLAB-TOKEN", "GitLab tokens (glpat-, glptt-, gldt-, glrt-, glcbt-, glsoat-, glffct-, glagent-)", `\b(gl(?:pat|ptt|dt|rt|cbt|soat|ffct|agent)-[A-Za-z0-9_-]{20,})`},
	{"SEC-TELEGRAM-TOKEN", "Telegram bot tokens", `\b([0-9]{8,10}:AA[A-Za-z0-9_-]{33})\b`},
	{"SEC-MAILGUN-KEY", "Mailgun API keys (key-)", `\b(key-[0-9a-f]{32})\b`},
	{"SEC-DATABRICKS-TOKEN", "Databricks access tokens (dapi)", `\b(dapi[0-9a-f]{32}(?:-[0-9])?)\b`},
	{"SEC-POSTMAN-KEY", "Postman API keys (PMAK-)", `\b(PMAK-[0-9a-f]{24}-[0-9a-f]{34})\b`},
	{"SEC-LINEAR-KEY", "Linear API keys (lin_api_)", `\b(lin_api_[A-Za-z0-9]{40})\b`},
	{"SEC-SENTRY-TOKEN", "Sentry auth tokens (sntrys_, sntryu_)", `\b(sntry[su]_[A-Za-z0-9_=+/-]{40,})`},
	{"SEC-GRAFANA-TOKEN", "Grafana cloud and service account tokens (glc_, glsa_)", `\b(gl(?:c|sa)_[A-Za-z0-9_+/=-]{32,})`},
	{"SEC-NOTION-TOKEN", "Notion integration tokens (ntn_)", `\b(ntn_[0-9]{11}[A-Za-z0-9]{35})\b`},
	{"SEC-ATLASSIAN-TOKEN", "Atlassian API tokens (ATATT)", `\b(ATATT3[A-Za-z0-9_=-]{180,})`},
}

func init() {
	ps := make([]pattern, 0, len(providers)+len(patterns))
	general := 0
	for general < len(patterns) && (patterns[general].rule == PrivateKey || patterns[general].rule == AWSKey || patterns[general].rule == GitHubToken) {
		general++
	}
	ps = append(ps, patterns[:general]...)
	for _, p := range providers {
		ps = append(ps, pattern{rule: p.id, re: regexp.MustCompile(p.re), group: 1})
		Rules = append(Rules, struct{ ID, Detects string }{p.id, p.detects})
	}
	patterns = append(ps, patterns[general:]...)
}
