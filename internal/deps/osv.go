package deps

import (
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Advisory is one OSV advisory that affects a locked package: a known vulnerability, or with Malicious a package
// published to do harm.
type Advisory struct {
	ID        string   `json:"id"`
	Summary   string   `json:"summary,omitempty"`
	Aliases   []string `json:"aliases,omitempty"`
	Malicious bool     `json:"malicious,omitempty"`
}

// Record is an OSV advisory record (https://ossf.github.io/osv-schema/), read only as far as matching needs.
type Record struct {
	ID        string   `json:"id"`
	Summary   string   `json:"summary"`
	Details   string   `json:"details"`
	Aliases   []string `json:"aliases"`
	Withdrawn string   `json:"withdrawn"`
	Affected  []struct {
		Package struct {
			Ecosystem string `json:"ecosystem"`
			Name      string `json:"name"`
		} `json:"package"`
		Ranges []struct {
			Type   string              `json:"type"`
			Events []map[string]string `json:"events"`
		} `json:"ranges"`
		Versions []string `json:"versions"`
	} `json:"affected"`
}

// ParseRecord reads one OSV record. A record without an id is an error, never an empty advisory.
func ParseRecord(b []byte) (Record, error) {
	var r Record
	if err := json.Unmarshal(b, &r); err != nil {
		return Record{}, err
	}
	if r.ID == "" {
		return Record{}, errors.New("the OSV record has no id")
	}
	return r, nil
}

// Advisory is what a finding shows of the record: its id, a one-line summary and its aliases.
func (r Record) Advisory() Advisory {
	a := Advisory{ID: r.ID, Summary: r.Summary, Aliases: r.Aliases, Malicious: strings.HasPrefix(r.ID, "MAL-")}
	if a.Summary == "" {
		a.Summary, _, _ = strings.Cut(strings.TrimSpace(r.Details), "\n")
	}
	if len(a.Summary) > 200 {
		a.Summary = a.Summary[:200] + "…"
	}
	return a
}

// Names are the packages the record names, as ecosystem/name keys in the form PackageName gives them.
func (r Record) Names() []string {
	var out []string
	for _, a := range r.Affected {
		out = append(out, a.Package.Ecosystem+"/"+PackageName(a.Package.Ecosystem, a.Package.Name))
	}
	return out
}

var pypiSeparators = regexp.MustCompile(`[-_.]+`)

// PackageName is a package name as its ecosystem compares names: PyPI names normalised as PEP 503 says, Composer and
// RubyGems names folded to lower case.
func PackageName(eco, name string) string {
	switch eco {
	case EcoPyPI:
		return pypiSeparators.ReplaceAllString(strings.ToLower(name), "-")
	case EcoPackagist:
		return strings.ToLower(name)
	}
	return name
}

// osvVersion is the version as OSV writes it: Go modules and Composer packages without their leading v.
func osvVersion(p Package) string {
	if p.Ecosystem == EcoGo || p.Ecosystem == EcoPackagist {
		return strings.TrimPrefix(p.Version, "v")
	}
	return p.Version
}

// semverEcosystem lists the ecosystems whose versions are semantic versions, so that a range is decided by comparing
// versions. Elsewhere only the record's list of affected versions, or a range that covers every version, decides.
var semverEcosystem = map[string]bool{EcoGo: true, EcoNpm: true, EcoCrates: true}

// Affects reports whether the record says the package version is affected. A withdrawn record affects nothing.
func (r Record) Affects(p Package) bool {
	if r.Withdrawn != "" {
		return false
	}
	name, v := PackageName(p.Ecosystem, p.Name), osvVersion(p)
	for _, a := range r.Affected {
		if a.Package.Ecosystem != p.Ecosystem || PackageName(a.Package.Ecosystem, a.Package.Name) != name {
			continue
		}
		if slices.Contains(a.Versions, v) {
			return true
		}
		for _, rg := range a.Ranges {
			switch {
			case rg.Type == "GIT":
				continue
			case everyVersion(rg.Events):
				return true
			case rg.Type == "SEMVER" || semverEcosystem[p.Ecosystem]:
				if inRange(v, rg.Events) {
					return true
				}
			}
		}
	}
	return false
}

// everyVersion reports a range that starts at the first version and never ends, as malicious package records do.
func everyVersion(events []map[string]string) bool {
	all := false
	for _, e := range events {
		if e["introduced"] == "0" {
			all = true
		}
		if e["fixed"] != "" || e["last_affected"] != "" || e["limit"] != "" {
			return false
		}
	}
	return all
}

// inRange evaluates a range's events as the OSV schema does: sorted by version, the last event at or below the
// version decides (a last_affected event only once the version is above it).
func inRange(v string, events []map[string]string) bool {
	if _, ok := parseSemver(v); !ok {
		return false
	}
	type ev struct {
		kind, at string
	}
	var es []ev
	for _, e := range events {
		for _, k := range []string{"introduced", "fixed", "last_affected"} {
			if at, ok := e[k]; ok && at != "" {
				if at != "0" {
					if _, ok := parseSemver(at); !ok {
						return false // a version this comparison cannot read decides nothing either way
					}
				}
				es = append(es, ev{k, at})
			}
		}
	}
	slices.SortStableFunc(es, func(a, b ev) int { return CompareSemver(a.at, b.at) })
	affected := false
	for _, e := range es {
		c := CompareSemver(v, e.at)
		switch e.kind {
		case "introduced":
			if c >= 0 {
				affected = true
			}
		case "fixed":
			if c >= 0 {
				affected = false
			}
		case "last_affected":
			if c > 0 {
				affected = false
			}
		}
	}
	return affected
}

type semver struct {
	core [3]int
	pre  []string
}

var semverRE = regexp.MustCompile(`^v?(\d+)(?:\.(\d+))?(?:\.(\d+))?(?:-([0-9A-Za-z.-]+))?(?:\+[0-9A-Za-z.-]+)?$`)

func parseSemver(s string) (semver, bool) {
	if s == "0" {
		return semver{}, true
	}
	m := semverRE.FindStringSubmatch(s)
	if m == nil {
		return semver{}, false
	}
	var v semver
	for i := 0; i < 3; i++ {
		if m[i+1] != "" {
			v.core[i], _ = strconv.Atoi(m[i+1])
		}
	}
	if m[4] != "" {
		v.pre = strings.Split(m[4], ".")
	}
	return v, true
}

// CompareSemver orders two semantic versions as SemVer 2.0 does (build metadata ignored); "0" is the first version.
// Versions it cannot read sort as equal.
func CompareSemver(a, b string) int {
	x, okx := parseSemver(a)
	y, oky := parseSemver(b)
	if !okx || !oky {
		return 0
	}
	for i := 0; i < 3; i++ {
		if x.core[i] != y.core[i] {
			if x.core[i] < y.core[i] {
				return -1
			}
			return 1
		}
	}
	switch {
	case len(x.pre) == 0 && len(y.pre) == 0:
		return 0
	case len(x.pre) == 0:
		return 1
	case len(y.pre) == 0:
		return -1
	}
	for i := 0; i < len(x.pre) && i < len(y.pre); i++ {
		if c := comparePre(x.pre[i], y.pre[i]); c != 0 {
			return c
		}
	}
	switch {
	case len(x.pre) < len(y.pre):
		return -1
	case len(x.pre) > len(y.pre):
		return 1
	}
	return 0
}

func comparePre(a, b string) int {
	na, ea := strconv.Atoi(a)
	nb, eb := strconv.Atoi(b)
	switch {
	case ea == nil && eb == nil:
		return cmpInt(na, nb)
	case ea == nil:
		return -1
	case eb == nil:
		return 1
	}
	return strings.Compare(a, b)
}

func cmpInt(a, b int) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}
