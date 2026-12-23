package lazy

import (
	"sort"

	"github.com/afterleads/agentready/internal/detect"
)

// Data says what the product handles. The kickoff interview asks these in plain words ("Will people log in?").
type Data struct {
	Accounts     bool // people sign in
	PersonalData bool // names, emails, addresses, health, anything about a person
	Payments     bool // money moves through the product
	Public       bool // reachable from the internet
	MultiTenant  bool // several customers share one deployment and must never see each other's data
	Uploads      bool // people upload files
}

// BarItem is one production requirement the engine adds to the plan, whether or not the person asked for it.
type BarItem struct {
	ID    string // stable: the requirement and its check are named after it
	Plain string // what it means for the person, in plain words
	Check string // how the engine proves it: a gate, a generated test suite or an evidence kind
	Tier  Tier   // the tier its feature carries at least
}

var bar = map[string]BarItem{
	"secrets":       {"PB-SECRETS", "No password or key is ever stored in the code or its history", "builtin:secrets gate on every commit, plus a history scan", T1},
	"deps-pinned":   {"PB-DEPS", "Every library is a real, pinned, maintained version with no known serious flaw", "look-alike check, licence list, advisory check, lockfile required", T2},
	"tests-ci":      {"PB-CI", "Every change is tested automatically before it can be merged", "a CI workflow running the merge gate profile (a T3 change the person approves once)", T3},
	"access":        {"PB-ACCESS", "Each person sees and changes only what they are allowed to", "an access-matrix suite generated from the roles and resources: every route tried logged out and as another user", T2},
	"tenant":        {"PB-TENANT", "One customer can never reach another customer's data", "the access-matrix suite run across two tenants", T2},
	"input":         {"PB-INPUT", "Whatever people type cannot break or take over the system", "injection and validation tests on every input; property tests from the spec", T2},
	"auth":          {"PB-AUTH", "Sign-in is safe: hashed passwords, limits on guessing, sessions that expire", "auth suite: brute-force limit, session expiry, password storage check", T2},
	"privacy":       {"PB-PRIVACY", "Personal data is listed, kept only as long as needed, and can be exported or deleted", "a data inventory register and export and delete tests", T2},
	"payments":      {"PB-PAY", "Money is never charged twice or lost, and card data never touches our servers", "idempotency tests, a hosted-checkout decision record, webhook signature tests", T3},
	"uploads":       {"PB-UPLOAD", "Uploaded files are size-limited, type-checked and never run", "upload tests with oversized, wrong-type and script files", T2},
	"headers":       {"PB-WEB", "The site sends security headers and safe cookies", "a header and cookie check against the running preview", T1},
	"rate":          {"PB-RATE", "One user or bot cannot overload the service", "a rate-limit test on public endpoints", T1},
	"errors":        {"PB-ERRORS", "Failures are recorded and someone is told, instead of users finding out first", "structured logging, an error-reporting hook and a health endpoint, each with a test", T1},
	"backup":        {"PB-BACKUP", "Data is backed up and a restore has actually been tried", "a backup script and a restore drill run as evidence", T2},
	"migrations":    {"PB-MIGRATE", "Database changes are versioned and can be rolled back", "migration files with a down step, run up and down in the test profile", T2},
	"deploy":        {"PB-DEPLOY", "Releasing and rolling back are one repeatable command each", "a deploy recipe and a rollback recipe, both run against a preview", T3},
	"a11y":          {"PB-A11Y", "People using screen readers or keyboards can use the product", "an accessibility check on every page of the preview", T1},
	"perf":          {"PB-PERF", "Pages and endpoints stay fast under expected load", "a performance budget and a small load test", T1},
	"cli-safe":      {"PB-CLI", "Commands fail clearly, never destroy data silently, and explain themselves", "exit-code and help tests; a confirmation test for destructive commands", T1},
	"api-contract":  {"PB-API", "The API's promises are written down and checked on every change", "a contract spec and a test that the running service matches it", T1},
	"lib-semver":    {"PB-SEMVER", "Public functions do not break for the people who use the library", "an exported-API snapshot compared on every change", T1},
	"infra-plan":    {"PB-INFRA", "Infrastructure changes are previewed and never applied without the person", "plan output as evidence; apply stays a request (cloud pack on)", T3},
	"mobile-store":  {"PB-MOBILE", "The app handles no network, permissions and store rules", "offline and permission-denied tests; a store-policy checklist", T1},
	"data-quality":  {"PB-DATA", "Data pipelines check their inputs and can be re-run safely", "schema checks and an idempotent re-run test", T1},
	"docs-readable": {"PB-DOCS", "Someone new can install, run and recover the product from the docs", "a docs check that runs the documented commands", T0},
}

// ProductionBar lists the production requirements for a project of these types handling this data.
func ProductionBar(types []string, d Data) []BarItem {
	want := map[string]bool{"secrets": true, "deps-pinned": true, "tests-ci": true, "docs-readable": true}
	has := map[string]bool{}
	for _, t := range types {
		has[t] = true
	}
	server := has["api"] || has["website"]
	if server {
		want["input"], want["errors"] = true, true
	}
	if has["website"] {
		want["headers"], want["a11y"], want["perf"] = true, true, true
	}
	if has["api"] {
		want["api-contract"] = true
	}
	if server && d.Public {
		want["rate"], want["deploy"] = true, true
	}
	if has["cli"] {
		want["cli-safe"] = true
	}
	if has["library"] {
		want["lib-semver"] = true
	}
	if has["infrastructure"] {
		want["infra-plan"] = true
	}
	if has["mobile"] {
		want["mobile-store"], want["input"] = true, true
	}
	if has["data"] {
		want["data-quality"] = true
	}
	if d.Accounts {
		want["auth"], want["access"] = true, true
	}
	if d.MultiTenant {
		want["tenant"], want["access"] = true, true
	}
	if d.PersonalData {
		want["privacy"], want["backup"] = true, true
	}
	if d.Payments {
		want["payments"], want["backup"] = true, true
	}
	if d.Uploads {
		want["uploads"] = true
	}
	if d.Accounts || d.PersonalData || d.Payments || d.MultiTenant {
		want["migrations"], want["backup"] = true, true
	}
	var out []BarItem
	for k := range want {
		out = append(out, bar[k])
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Readiness lists what a project lacks before Lazy mode may start: without a build or type check and a unit test
// gate, nothing could stand in for a person's eyes.
func Readiness(r detect.Result, hooksInstalled, pluginInstalled bool) []string {
	var missing []string
	ids := map[string]bool{}
	for _, g := range r.Gates {
		ids[g.ID] = true
	}
	if !ids["build"] && !ids["typecheck"] && !ids["lint"] {
		missing = append(missing, "a build or type check that catches code calling things that do not exist")
	}
	if !ids["unit"] && !ids["test"] {
		missing = append(missing, "a unit test command")
	}
	if !hooksInstalled {
		missing = append(missing, "AgentReady's git hooks (agentready hooks install)")
	}
	if !pluginInstalled {
		missing = append(missing, "the live guard plugin for the agent tool (agentready adapter install <tool> --with plugin)")
	}
	return missing
}
