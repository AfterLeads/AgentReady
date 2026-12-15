package cli

import (
	"flag"
	"strconv"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/memory/secrets"
)

func init() {
	Register(
		&Command{Path: "secrets scan", Summary: "Look for credentials in the vault or the project's files",
			Help: "Reads every file of the vault (default) or, with --project, every tracked and untracked file of the project " +
				"that git does not ignore, and reports each possible secret by rule, file and line with a hash of the value, " +
				"never the value. The allowlist (kit/overrides/secrets-allow.yaml in the vault) and the inline marker " +
				"'agentready:allow-secret <rule>' exempt known test values. Exits 1 when anything is found. Rules: " +
				ruleList() + ".",
			Examples: []string{"agentready secrets scan", "agentready secrets scan --project --json"},
			Who:      WhoAny,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.BoolFlag(fs, "project", "scan the project's files instead of the vault")
			},
			Run: runSecretsScan},
	)
}

func ruleList() string {
	s := ""
	for i, r := range secrets.Rules {
		if i > 0 {
			s += ", "
		}
		s += r.ID
	}
	return s
}

func runSecretsScan(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	scope := "vault"
	if c.Bool("project") {
		scope = "project"
	}
	r, err := e.SecretsScan(scope)
	if err != nil {
		return nil, err
	}
	for _, f := range r.Findings {
		c.Printf("%s  %s  %s\n", f.Rule, f.Where(), f.Hash)
	}
	c.Printf("Scanned %s of the %s: %s, %d allowed by the allowlist\n", core.Count(r.Files, "file"), scope, core.Count(len(r.Findings), "possible secret"), r.Allowed)
	if len(r.Findings) > 0 {
		return r, core.M("AR-E0618", "{n}", strconv.Itoa(len(r.Findings)), "{scope}", scope)
	}
	return r, nil
}
