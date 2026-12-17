package cli

import (
	"flag"
	"fmt"
	"strings"
	"time"

	"github.com/afterleads/agentready/internal/brand"
	"github.com/afterleads/agentready/internal/config"
	"github.com/afterleads/agentready/internal/engine"
	"github.com/afterleads/agentready/internal/gitx"
	"github.com/afterleads/agentready/internal/verify"
)

func init() {
	Register(
		&Command{Path: "verify", Summary: "Run the project's gates and store the run",
			Help: "Runs the gates of a profile (task by default) or the gates named with --gate, one after another, each with its " +
				"timeout. Reads test reports (JUnit XML, go test -json, TAP) to find the acceptance criteria that passing tests " +
				"name, and coverage reports (Go cover profile, LCOV, Cobertura) for thresholds and the no-decrease ratchet. " +
				"The run is stored with its logs; a run on a tree with uncommitted changes is recorded but is not evidence. " +
				"A passing run of every configured gate on a clean tree becomes the branch's last known good. A gate with " +
				"inputs reuses its last passing result while the files its inputs match, its settings and the engine are " +
				"unchanged; failures always run again and --fresh runs every gate. Exits 1 when a gate fails.",
			Examples: []string{"agentready verify", "agentready verify --profile feature --feature AR-FEAT-0001", "agentready verify --gate unit --gate lint --json", "agentready verify --review AR-REV-0001"},
			Who:      WhoBoth, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "profile", "", "gate profile: task, feature, merge or phase (default task)")
				c.MultiFlag(fs, "gate", "run this gate (repeatable) instead of a profile")
				c.StrFlag(fs, "task", "", "task the run is evidence for (default: the one this session holds)")
				c.StrFlag(fs, "feature", "", "feature the run is evidence for")
				c.StrFlag(fs, "review", "", "the review this reviewer session runs the verification for (profile feature by default)")
				c.BoolFlag(fs, "fresh", "run every gate, reusing no earlier result")
			},
			Run: runVerify},
		&Command{Path: "env check", Summary: "Compare the configured tools with their pinned versions",
			Help: "Runs the version command of every tool in env.tools and compares the version with its pin. A pin such as 1.27 " +
				"accepts every 1.27.x. Exits 1 when a tool differs from its pin or cannot report a version.",
			Examples: []string{"agentready env check", "agentready env check --json"},
			Who:      WhoAny,
			Run:      runEnvCheck},
	)
	StatusHook = append(StatusHook, func(e *engine.Engine, d *StatusData) {
		if d.Branch != "" {
			d.LastKnownGood = gitx.ShortOid(e.State.LastKnownGood[d.Branch])
		}
	})
}

func runVerify(c *Ctx) (any, error) {
	e, err := mutating(c)
	if err != nil {
		return nil, err
	}
	o := engine.VerifyOptions{Profile: c.String("profile"), Gates: c.List("gate"), Task: c.String("task"), Feature: c.String("feature"), Review: c.String("review"), Progress: gateProgress(c), Fresh: c.Bool("fresh")}
	rec, verr := e.Verify(o)
	if rec == nil {
		return nil, verr
	}
	printRun(c, rec)
	return rec, verr
}

// gateProgress tells the person at the terminal which gate runs.
func gateProgress(c *Ctx) func(config.Gate, *engine.GateResult) {
	if c.G.JSON || c.G.Quiet {
		return nil
	}
	return func(g config.Gate, res *engine.GateResult) {
		if res == nil {
			fmt.Fprintf(c.IO.Stderr, "agentready: running %s: %s\n", g.ID, g.Run)
		}
	}
}

// printRun prints a verification run: one line per gate, the criteria, tool pins and where the logs are.
func printRun(c *Ctx, rec *engine.VerifyRecord) {
	state := "clean"
	if rec.Dirty {
		state = "dirty"
	}
	c.Printf("%s · profile %s · %s · %s tree · %s\n", rec.ID, rec.Profile, strings.ToUpper(rec.Result), state, duration(rec.DurationMS))
	width := 4
	for _, g := range rec.Gates {
		width = max(width, len(g.ID))
	}
	for _, g := range rec.Gates {
		line := fmt.Sprintf("  %-*s  %-7s %7s  %s", width, g.ID, strings.ToUpper(g.Result), duration(g.DurationMS), g.Summary)
		if g.Flaky {
			line += " · FLAKY (differs from " + g.FlakyWith + ")"
		}
		c.Println(line)
		for i, t := range g.Failing {
			if i == 5 {
				c.Printf("      … and %d more failing tests\n", len(g.Failing)-5)
				break
			}
			c.Printf("      failing: %s\n", t)
		}
	}
	if len(rec.Criteria.Covered) > 0 {
		c.Printf("Criteria covered: %s\n", strings.Join(rec.Criteria.Covered, ", "))
	}
	if len(rec.Criteria.Failing) > 0 {
		c.Printf("Criteria failing: %s\n", strings.Join(rec.Criteria.Failing, ", "))
	}
	for _, t := range rec.Tools {
		if !t.Matches {
			c.Printf("Tool     : %s %s differs from the pin %s ('agentready env check')\n", t.Name, orDash(t.Version), t.Pin)
		}
	}
	switch {
	case rec.Dirty:
		c.Printf("Note     : the tree has %d uncommitted files, so this run is information, not evidence; commit and verify again\n", len(rec.DirtyFiles))
	case rec.LastKnownGood:
		c.Printf("Last known good: %s on %s\n", gitx.ShortOid(rec.Head), rec.Branch)
	case rec.Result == verify.Pass && !rec.Full:
		c.Printf("Note     : not every configured gate ran, so the last known good is unchanged\n")
	}
	c.Printf("Logs     : %s/%s/\n", brand.VaultDir, rec.Dir)
}

func runEnvCheck(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	tools, cerr := e.EnvCheck()
	if len(tools) == 0 {
		c.Println("No tools are pinned: list them in env.tools of config.yaml ({name, version_cmd, pin}).")
	}
	for _, t := range tools {
		mark := "ok"
		if !t.Matches {
			mark = "DIFFERS"
		}
		v := t.Version
		if t.Error != "" {
			v = "(" + t.Error + ")"
		}
		c.Printf("  %-8s %-16s %-14s pin %s\n", mark, t.Name, v, orDash(t.Pin))
	}
	return map[string]any{"tools": tools}, cerr
}

func duration(ms int64) string {
	d := time.Duration(ms) * time.Millisecond
	if d < time.Second {
		return fmt.Sprintf("%dms", ms)
	}
	return d.Round(100 * time.Millisecond).String()
}
