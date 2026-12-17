package config

import (
	"strings"
	"testing"
)

// TestAR_AC_01336_EveryCheckAndLimitSettingIsValidated: a setting outside its allowed values or ranges is refused with
// a message that names it: identities, approval channels, completeness, commit limits, docs coupling and review
// days, check exceptions, file sizes, placeholders, the commit regex and gate timeouts.
func TestAR_AC_01336_EveryCheckAndLimitSettingIsValidated(t *testing.T) {
	for _, c := range []struct {
		name string
		edit func(*Config)
	}{
		{"identity", func(c *Config) { c.Git.Commit.Identity.Allowed = []string{"Ann <ann@example.com"} }},
		{"identity", func(c *Config) { c.Git.Commit.Identity.Allowed = []string{"<ann@example.com>"} }},
		{"identity", func(c *Config) { c.Git.Commit.Identity.Allowed = []string{"ann@"} }},
		{"approval.channels", func(c *Config) { c.Approval.Channels = []string{"email"} }},
		{"planning.min_completeness", func(c *Config) { c.Planning.MinCompleteness = 101 }},
		{"git.commit.atomic", func(c *Config) { c.Git.Commit.Atomic.MaxFiles = -1 }},
		{"docs.stale_days", func(c *Config) { c.Docs.StaleDays = -1 }},
		{"docs.coupling[0]", func(c *Config) { c.Docs.Coupling = []Coupling{{When: []string{"src/**"}}} }},
		{"until is not a date", func(c *Config) {
			c.Checks.Exceptions = []CheckException{{Check: "builtin:files", Paths: []string{"a"}, Until: "soon", Reason: "big fixture"}}
		}},
		{"needs paths and a reason", func(c *Config) {
			c.Checks.Exceptions = []CheckException{{Check: "builtin:files", Until: "2027-01-01", Reason: "big fixture"}}
		}},
		{"checks.files.max_kb", func(c *Config) { c.Checks.Files.MaxKB = -1 }},
		{"dod.placeholders", func(c *Config) { c.DoD.Placeholders = []string{"("} }},
		{"git.commit.regex", func(c *Config) { c.Git.Commit.Style, c.Git.Commit.Regex = "regex", "" }},
		{"deps.min_release_days", func(c *Config) { c.Deps.MinReleaseDays = -1 }},
		{"timeout_seconds", func(c *Config) {
			if len(c.Gates) == 0 {
				c.Gates = []Gate{{ID: "g", Run: "true"}}
			}
			c.Gates[0].Timeout = -5
		}},
	} {
		cfg := Defaults()
		c.edit(&cfg)
		err := cfg.Validate()
		if err == nil || !strings.Contains(err.Error(), c.name) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
}
