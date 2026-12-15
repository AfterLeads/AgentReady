// Package review holds the review rules that need no engine: the lens catalog with its checklists, the adversarial
// questions, the selection of required lenses, the finding severities and the verdict rules.
package review

import (
	_ "embed"
	"path"
	"sort"
	"strings"

	"github.com/afterleads/agentready/internal/core"
	"go.yaml.in/yaml/v4"
)

//go:embed lenses.yaml
var lensesYAML []byte

// Lens is one review lens with its checklist.
type Lens struct {
	ID    string   `yaml:"id" json:"id"`
	Title string   `yaml:"title" json:"title"`
	Items []string `yaml:"items" json:"items"`
}

type catalog struct {
	Feature     []Lens   `yaml:"feature"`
	Plan        []Lens   `yaml:"plan"`
	Adversarial []string `yaml:"adversarial"`
}

// cat is the parsed catalog. The embedded file is part of the binary; its tests prove it parses, so an error here
// leaves the catalog empty rather than stopping the program.
var cat, catErr = func() (catalog, error) {
	var c catalog
	err := yaml.Unmarshal(lensesYAML, &c)
	return c, err
}()

// CatalogError reports a broken embedded catalog (tests only).
func CatalogError() error { return catErr }

// Adversarial is the name of the adversarial checklist, answered like a lens.
const Adversarial = "adversarial"

// Kinds of review.
const (
	KindFeature = "feature"
	KindPlan    = "plan"
)

// Verdicts.
const (
	Pass           = "pass"
	RequestChanges = "request_changes"
	Blocked        = "blocked"
)

// Verdicts lists the verdicts in the order they are documented.
var Verdicts = []string{Pass, RequestChanges, Blocked}

// Severities lists the finding severities from the most to the least severe.
var Severities = []string{"blocker", "major", "minor", "nit"}

// Results are the answers to a checklist item.
var Results = []string{"pass", "fail", "na"}

// Finding statuses: open (new), resolved (the implementer named the fixing commit), confirmed (the reviewer accepted
// the resolution), reopened (the reviewer did not), withdrawn (the reviewer took it back).
var FindingStatuses = []string{"open", "resolved", "confirmed", "reopened", "withdrawn"}

// FeatureLenses returns the feature lens catalog.
func FeatureLenses() []Lens { return cat.Feature }

// PlanLenses returns the plan lens catalog.
func PlanLenses() []Lens { return cat.Plan }

// AdversarialQuestions returns the challenge questions of every feature review.
func AdversarialQuestions() []string { return cat.Adversarial }

// LensOf returns a lens of the catalog for a review kind; the adversarial checklist is a lens of feature reviews.
func LensOf(kind, id string) (Lens, bool) {
	list := cat.Feature
	if kind == KindPlan {
		list = cat.Plan
	} else if id == Adversarial {
		return Lens{ID: Adversarial, Title: "Adversarial checklist", Items: cat.Adversarial}, true
	}
	for _, l := range list {
		if l.ID == id {
			return l, true
		}
	}
	return Lens{}, false
}

// LensIDs lists the lens identifiers of a review kind.
func LensIDs(kind string) []string {
	list := cat.Feature
	if kind == KindPlan {
		list = cat.Plan
	}
	out := make([]string, 0, len(list))
	for _, l := range list {
		out = append(out, l.ID)
	}
	return out
}

// Selection is what the required lenses of a feature review are chosen from.
type Selection struct {
	Defaults      []string // review.required_lenses
	Declared      []string // the feature's own lenses
	Risk          string   // the feature's risk: low, medium, high
	Files         []string // the changed files of the review range
	SecurityGlobs []string // review.security_globs
	SpecTypes     []string // the types of the specification items the feature cites (data, api, ui, …)
	Components    []string // path globs of the components the feature declares; empty when it declares none
	AllComponents []string // path globs of every registered component
}

// Reason says why a lens is required.
type Reason struct {
	Lens string `json:"lens"`
	Why  string `json:"why"`
}

// Manifests are the dependency manifests and lock files whose change requires the dependencies lens.
var Manifests = []string{"go.mod", "go.sum", "go.work", "package.json", "package-lock.json", "npm-shrinkwrap.json",
	"yarn.lock", "pnpm-lock.yaml", "bun.lockb", "bun.lock", "Cargo.toml", "Cargo.lock", "pyproject.toml", "poetry.lock",
	"uv.lock", "Pipfile", "Pipfile.lock", "Gemfile", "Gemfile.lock", "composer.json", "composer.lock", "pom.xml",
	"build.gradle", "build.gradle.kts", "settings.gradle", "settings.gradle.kts", "gradle.lockfile", "packages.lock.json",
	"Directory.Packages.props", "mix.exs", "mix.lock", "Package.swift", "Package.resolved", "pubspec.yaml", "pubspec.lock"}

// IsManifest reports whether a path is a dependency manifest or lock file.
func IsManifest(p string) bool {
	base := path.Base(p)
	for _, m := range Manifests {
		if base == m {
			return true
		}
	}
	if strings.HasPrefix(base, "requirements") && strings.HasSuffix(base, ".txt") {
		return true
	}
	return strings.HasSuffix(base, ".csproj") || strings.HasSuffix(base, ".fsproj")
}

// Required returns the required lenses of a feature review in catalog order, each with the reason it is required.
func Required(sel Selection) []Reason {
	why := map[string]string{}
	add := func(l, reason string) {
		if _, ok := why[l]; !ok {
			why[l] = reason
		}
	}
	for _, l := range sel.Defaults {
		add(l, "review.required_lenses")
	}
	for _, l := range sel.Declared {
		add(l, "declared by the feature")
	}
	for _, f := range sel.Files {
		if IsManifest(f) {
			add("dependencies", f+" is a dependency manifest")
			break
		}
	}
	if sel.Risk == "medium" || sel.Risk == "high" {
		add("security", "the feature risk is "+sel.Risk)
	}
	for _, f := range sel.Files {
		if core.GlobAny(sel.SecurityGlobs, f) {
			add("security", f+" matches review.security_globs")
			break
		}
	}
	if len(sel.Components) > 0 {
		for _, f := range sel.Files {
			if core.GlobAny(sel.AllComponents, f) && !core.GlobAny(sel.Components, f) {
				add("architecture", f+" belongs to a component outside the feature")
				break
			}
		}
	}
	for _, t := range sel.SpecTypes {
		switch t {
		case "data", "api", "ui":
			add(t, "the feature cites a "+t+" specification")
		}
	}
	var out []Reason
	for _, l := range LensIDs(KindFeature) {
		if r, ok := why[l]; ok {
			out = append(out, Reason{Lens: l, Why: r})
			delete(why, l)
		}
	}
	rest := make([]string, 0, len(why))
	for l := range why {
		rest = append(rest, l)
	}
	sort.Strings(rest)
	for _, l := range rest { // a lens the catalog does not know; config validation reports it, the review keeps it
		out = append(out, Reason{Lens: l, Why: why[l]})
	}
	return out
}

// Blocking reports whether a finding of this severity and status stops a PASS: an open, reopened or not yet
// confirmed blocker or major finding.
func Blocking(severity, status string) bool {
	return (severity == "blocker" || severity == "major") && (status == "open" || status == "reopened" || status == "resolved")
}

// AnswerOK reports whether a written answer to an adversarial question says something: at least three words.
func AnswerOK(note string) bool { return len(strings.Fields(note)) >= 3 }
