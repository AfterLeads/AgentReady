package cli

import (
	"flag"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/deps"
	"github.com/afterleads/agentready/internal/engine"
)

func init() {
	Register(
		&Command{Path: "deps check", Summary: "Check the packages the lockfiles pin",
			Help: "Reads every lockfile of the project (go.sum, package-lock.json, yarn.lock, pnpm-lock.yaml, Cargo.lock, " +
				"poetry.lock, uv.lock, composer.lock, Gemfile.lock and requirements files of exact pins) and checks each " +
				"pinned version, offline. Look-alike names of popular packages are always checked. The advisory databases " +
				"that deps.advisories names (local copies of the OSV database: folders of OSV records, or the all.zip files " +
				"OSV publishes per ecosystem) report known vulnerabilities and malicious packages; AgentReady never " +
				"downloads them and sends nothing anywhere. A deps.vex statement silences an advisory that does not affect " +
				"the project. Exits 1 when anything is found.",
			Examples: []string{"agentready deps check", "agentready deps check --json"},
			Who:      WhoAny,
			Run:      runDepsCheck},
		&Command{Path: "deps review", Summary: "Show what changed in the lockfiles and what deserves a look",
			Help: "Compares the packages the lockfiles pin at --base (by default where the work left its target branch) " +
				"with the working tree, and lists every package added, removed, upgraded or downgraded. It names what " +
				"deserves a reviewer's look: a version whose checksum changed (a registry never changes a published " +
				"version), a package from a git repository, plain http, a local file or a host that is not a package " +
				"registry, a package whose source moved, a new or changed version that runs install scripts, and a " +
				"downgrade. Exits 1 for a changed checksum or an unusual or moved source.",
			Examples: []string{"agentready deps review", "agentready deps review --base main --json"},
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "base", "", "the branch, tag or commit to compare with")
			},
			Who: WhoAny,
			Run: runDepsReview},
		&Command{Path: "deps settings", Summary: "Check that each package manager waits before installing new releases",
			Help: "For each package manager whose lockfile the project has (npm, pnpm, Yarn Berry, Bun, uv and Cargo), " +
				"reads the setting that makes it wait before installing a newly published version, and checks that it " +
				"waits at least deps.min_release_days (7 by default). Most malicious releases are found and pulled " +
				"within days, so the wait keeps them out. Each missing or short setting comes with the line to add. " +
				"Exits 1 when any is missing or short; deps.min_release_days: 0 checks nothing.",
			Examples: []string{"agentready deps settings", "agentready deps settings --json"},
			Who:      WhoAny,
			Run:      runDepsSettings},
		&Command{Path: "deps sbom", Summary: "Write a software bill of materials of the locked packages",
			Help: "Writes every package version the lockfiles pin as an SPDX 2.3 or CycloneDX 1.6 JSON document on " +
				"standard output, with each package's purl and, where the lockfile records one, its checksum. The " +
				"same lockfiles give the same document apart from its creation time.",
			Examples: []string{"agentready deps sbom > sbom.spdx.json", "agentready deps sbom --format cyclonedx > sbom.cdx.json"},
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "format", "spdx", "the document format: "+strings.Join(deps.SBOMFormats, ", "))
			},
			Who: WhoAny,
			Run: runDepsSBOM},
	)
}

func runDepsCheck(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	r, err := e.DepsCheck()
	if err != nil {
		return nil, err
	}
	for _, f := range r.Findings {
		c.Printf("%s  %-13s %s %s\n", f.Package.Key(), f.Kind, f.ID, f.Detail)
	}
	for _, f := range r.Silenced {
		c.Printf("%s  %s silenced by deps.vex (%s)\n", f.Package.Key(), f.ID, f.VEX)
	}
	c.Printf("%s in %s: %s\n", core.Count(r.Packages, "package"), core.Count(len(r.Lockfiles), "lockfile"), depsSummary(r))
	if len(r.Advisories) == 0 && r.Packages > 0 {
		c.Printf("no advisory database is set (deps.advisories), so only look-alike names were checked; see docs/dependencies.md\n")
	}
	if n := len(r.Findings); n > 0 {
		return r, core.M("AR-E0984", "{n}", strconv.Itoa(n))
	}
	return r, nil
}

func depsSummary(r *engine.DepsReport) string {
	s := core.Count(len(r.Findings), "finding")
	if len(r.Advisories) > 0 {
		s += ", " + core.Count(r.Records, "advisory") + " read"
	}
	if n := len(r.Silenced); n > 0 {
		s += ", " + strconv.Itoa(n) + " silenced by deps.vex"
	}
	return s
}

func runDepsReview(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	r, err := e.DepsReview(c.String("base"))
	if err != nil {
		return nil, err
	}
	for _, ch := range r.Changes {
		v := ch.To
		switch {
		case ch.Kind == "removed":
			v = ch.From
		case ch.From != "" && ch.From != ch.To:
			v = ch.From + " -> " + ch.To
		}
		line := fmt.Sprintf("%-14s %s/%s %s (%s)", ch.Kind, ch.Ecosystem, ch.Name, v, ch.Lockfile)
		if ch.Detail != "" {
			line += ": " + ch.Detail
		}
		c.Printf("%s\n", line)
	}
	c.Printf("%s since %s, %s\n", core.Count(len(r.Changes), "lockfile change"), shortRef(r.Base), core.Count(r.Risky, "to look at before merging", "to look at before merging"))
	if r.Risky > 0 {
		return r, core.M("AR-E0985", "{n}", strconv.Itoa(r.Risky))
	}
	return r, nil
}

func shortRef(ref string) string {
	if len(ref) == 40 {
		return ref[:12]
	}
	return ref
}

func runDepsSettings(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	if e.Cfg.Deps.MinReleaseDays == 0 {
		c.Printf("deps.min_release_days is 0, so no release-age setting is checked\n")
		return []any{}, nil
	}
	rows, err := e.DepsSettings()
	if err != nil {
		return nil, err
	}
	bad := 0
	for _, s := range rows {
		switch s.Status {
		case "ok":
			c.Printf("ok       %-5s %s: %s = %s (%s)\n", s.Manager, s.File, s.Key, s.Value, core.Count(s.Days, "day"))
		case "fixed-date":
			c.Printf("note     %-5s %s: %s is a fixed date (%s), which does not move as time passes\n", s.Manager, s.File, s.Key, s.Value)
		default:
			bad++
			what := "not set"
			if s.Status == "short" {
				what = s.Value + " is less than " + core.Count(e.Cfg.Deps.MinReleaseDays, "day")
			}
			c.Printf("%-8s %-5s %s: %s %s; add: %s\n", s.Status, s.Manager, s.File, s.Key, what, s.Fix)
		}
	}
	if len(rows) == 0 {
		c.Printf("no lockfile of a package manager with a release-age setting (npm, pnpm, Yarn Berry, Bun, uv, Cargo)\n")
	}
	if bad > 0 {
		return rows, core.M("AR-E0986", "{n}", strconv.Itoa(bad), "{days}", strconv.Itoa(e.Cfg.Deps.MinReleaseDays))
	}
	return rows, nil
}

func runDepsSBOM(c *Ctx) (any, error) {
	format := c.String("format")
	if !slices.Contains(deps.SBOMFormats, format) {
		return nil, core.M("AR-E0703", "{value}", format, "{what}", "SBOM format", "{allowed}", strings.Join(deps.SBOMFormats, ", "))
	}
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	doc, n, err := e.DepsSBOM(format)
	if err != nil {
		return nil, err
	}
	c.Printf("%s", doc)
	return map[string]any{"format": format, "packages": n}, nil
}
