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
			Help: "Reads every file of the vault (default); with --project, every tracked and untracked file of the project " +
				"that git does not ignore; with --history, every line any commit reachable from HEAD added, so a secret that " +
				"was committed and later removed is still found (each is reported once, at the oldest commit). It reports each possible secret by rule, file and line with a hash of the value, " +
				"never the value. The allowlist (kit/overrides/secrets-allow.yaml in the vault) and the inline marker " +
				"'agentready:allow-secret <rule>' exempt known test values. Exits 1 when anything is found. Rules: " +
				ruleList() + ".",
			Examples: []string{"agentready secrets scan", "agentready secrets scan --project --json", "agentready secrets scan --history"},
			Who:      WhoAny,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.BoolFlag(fs, "project", "scan the project's files instead of the vault")
				c.BoolFlag(fs, "history", "scan every commit of the project's history instead of the vault")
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
	switch {
	case c.Bool("project") && c.Bool("history"):
		return nil, core.M("AR-E0703", "{value}", "--project with --history", "{what}", "flag combination", "{allowed}", "one of --project and --history")
	case c.Bool("project"):
		scope = "project"
	case c.Bool("history"):
		scope = "history"
	}
	r, err := e.SecretsScan(scope)
	if err != nil {
		return nil, err
	}
	for _, f := range r.Findings {
		c.Printf("%s  %s  %s\n", f.Rule, f.Where(), f.Hash)
	}
	read := core.Count(r.Files, "file")
	if scope == "history" {
		read = core.Count(r.Commits, "commit") + " (" + read + ")"
	}
	c.Printf("Scanned %s of the %s: %s, %d allowed by the allowlist\n", read, scope, core.Count(len(r.Findings), "possible secret"), r.Allowed)
	if len(r.Findings) > 0 {
		return r, core.M("AR-E0618", "{n}", strconv.Itoa(len(r.Findings)), "{scope}", scope)
	}
	return r, nil
}
