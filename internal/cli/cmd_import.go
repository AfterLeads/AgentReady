package cli

import (
	"flag"

	"github.com/afterleads/agentready/internal/core"
)

func init() {
	Register(
		&Command{Path: "import repowill", Args: "[folder]", Summary: "Bring a RepoWill project's rules over to config.yaml",
			Help: "Reads the RepoWill rules in <folder>/.repowill/policy.toml (the project root when no folder is given) " +
				"and shows the AgentReady settings they map to: protected branches and paths, branch and commit rules, " +
				"commit identities, gates and the profiles their stages fall in, check exceptions, dependency and docs " +
				"settings. Every setting it does not carry over is listed with the reason. Nothing is written without " +
				"--write, which a human confirms; config.yaml is then rewritten in AgentReady's layout and committed in " +
				"the vault. The RepoWill files are never changed or deleted.",
			Examples: []string{"agentready import repowill", "agentready import repowill ../old-checkout --write"},
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.BoolFlag(fs, "write", "apply the settings to config.yaml (a human confirms)")
			},
			Who: WhoAny,
			Run: runImportRepoWill},
	)
}

func runImportRepoWill(c *Ctx) (any, error) {
	if len(c.Args) > 1 {
		return nil, core.M("AR-E0004", "{arg}", c.Args[1], "{cmd}", "import repowill")
	}
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	dir := ""
	if len(c.Args) == 1 {
		dir = c.Args[0]
	}
	write := c.Bool("write")
	if write {
		plan, err := e.ImportRepoWill(dir, false)
		if err != nil {
			return nil, err
		}
		if len(plan.Changes) > 0 {
			if err := c.HumanChannel("Apply " + core.Count(len(plan.Changes), "setting") + " from " + plan.Source + " to config.yaml (it is rewritten in AgentReady's layout)."); err != nil {
				return nil, err
			}
		}
	}
	r, err := e.ImportRepoWill(dir, write)
	if err != nil {
		return nil, err
	}
	for _, ch := range r.Changes {
		c.Printf("set   %s = %s (from %s)\n", ch.Key, ch.Value, ch.From)
	}
	for _, s := range r.Skipped {
		c.Printf("skip  %s: %s\n", s.From, s.Why)
	}
	for _, n := range r.Next {
		c.Printf("next  %s\n", n)
	}
	switch {
	case len(r.Changes) == 0:
		c.Printf("nothing to change: config.yaml already has every setting %s maps to\n", r.Source)
	case r.Written:
		c.Printf("wrote %s to config.yaml\n", core.Count(len(r.Changes), "setting"))
	default:
		c.Printf("%s to apply; run again with --write to apply them\n", core.Count(len(r.Changes), "setting"))
	}
	return r, nil
}
