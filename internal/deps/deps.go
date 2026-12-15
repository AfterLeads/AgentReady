// Package deps reads dependency manifests and names lockfiles: which direct dependencies a change to a
// manifest adds or changes, so that the pre-commit hook can require a dependency record for each.
package deps

import (
	"encoding/json"
	"path"
	"regexp"
	"sort"
	"strings"
)

// Dep is one direct dependency as a manifest declares it.
type Dep struct {
	Name    string `json:"name"`
	Version string `json:"version"` // as written, for example ^4.17.21, v1.2.3 or >=2.0; empty when the manifest gives none
}

// String is name@version, or the name alone.
func (d Dep) String() string {
	if d.Version == "" {
		return d.Name
	}
	return d.Name + "@" + d.Version
}

// Kind of a file for the dependency policy.
type Kind int

const (
	// None is not a manifest or lockfile.
	None Kind = iota
	// Manifest is a manifest AgentReady reads.
	Manifest
	// Opaque is a manifest AgentReady cannot read; a change needs a record of its exact content.
	Opaque
	// Lockfile is a lockfile; it may change with its manifest.
	Lockfile
)

var lockfiles = map[string]string{
	"go.sum": "go.mod", "package-lock.json": "package.json", "npm-shrinkwrap.json": "package.json", "yarn.lock": "package.json",
	"pnpm-lock.yaml": "package.json", "bun.lock": "package.json", "bun.lockb": "package.json", "Cargo.lock": "Cargo.toml",
	"poetry.lock": "pyproject.toml", "uv.lock": "pyproject.toml", "pdm.lock": "pyproject.toml", "Pipfile.lock": "Pipfile",
	"composer.lock": "composer.json", "Gemfile.lock": "Gemfile", "packages.lock.json": "", "gradle.lockfile": "",
}

var opaque = map[string]bool{"Pipfile": true, "Gemfile": true, "pom.xml": true, "build.gradle": true, "build.gradle.kts": true,
	"packages.config": true, "Directory.Packages.props": true, "mix.exs": true, "pubspec.yaml": true, "Package.swift": true}

var requirements = regexp.MustCompile(`^requirements([-_.][A-Za-z0-9_.-]*)?\.txt$`)

// Classify says what a path is for the dependency policy. Paths use forward slashes.
func Classify(p string) Kind {
	base := path.Base(p)
	switch {
	case base == "go.mod" || base == "package.json" || base == "Cargo.toml" || base == "pyproject.toml" || base == "composer.json" ||
		requirements.MatchString(base):
		return Manifest
	case opaque[base] || strings.HasSuffix(base, ".csproj") || strings.HasSuffix(base, ".fsproj") || strings.HasSuffix(base, ".gemspec"):
		return Opaque
	}
	if _, ok := lockfiles[base]; ok {
		return Lockfile
	}
	return None
}

// ManifestOf names the manifest that a lockfile belongs to, in the same directory; empty when there is none to name.
func ManifestOf(lock string) string {
	m := lockfiles[path.Base(lock)]
	if m == "" {
		return ""
	}
	if dir := path.Dir(lock); dir != "." {
		return dir + "/" + m
	}
	return m
}

// Parse reads the direct dependencies of a manifest. An empty manifest has none.
func Parse(name string, data []byte) ([]Dep, error) {
	if len(strings.TrimSpace(string(data))) == 0 {
		return nil, nil
	}
	base := path.Base(name)
	var out map[string]string
	var err error
	switch {
	case base == "go.mod":
		out = parseGoMod(string(data))
	case base == "package.json":
		out, err = parseJSON(data, "dependencies", "devDependencies", "optionalDependencies", "peerDependencies")
	case base == "composer.json":
		out, err = parseJSON(data, "require", "require-dev")
	case base == "Cargo.toml":
		out = parseTOMLTables(string(data), func(section string) bool {
			return section == "dependencies" || section == "dev-dependencies" || section == "build-dependencies" ||
				section == "workspace.dependencies" || (strings.HasPrefix(section, "target.") && strings.HasSuffix(section, "dependencies"))
		})
	case base == "pyproject.toml":
		out = parsePyProject(string(data))
	case requirements.MatchString(base):
		out = parseRequirements(string(data))
	default:
		return nil, errUnreadable(base)
	}
	if err != nil {
		return nil, err
	}
	list := make([]Dep, 0, len(out))
	for n, v := range out {
		list = append(list, Dep{Name: n, Version: v})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	return list, nil
}

// Changed lists the dependencies of after that are new or whose version differs from before. Removals need nothing.
func Changed(before, after []Dep) []Dep {
	old := map[string]string{}
	for _, d := range before {
		old[d.Name] = d.Version
	}
	var out []Dep
	for _, d := range after {
		if v, ok := old[d.Name]; !ok || v != d.Version {
			out = append(out, d)
		}
	}
	return out
}

// Normalize makes a version comparable across spellings: no leading v, =, ^ or ~ and no spaces.
func Normalize(v string) string {
	v = strings.ReplaceAll(strings.TrimSpace(v), " ", "")
	return strings.TrimLeft(v, "v=^~")
}

// Covers reports whether a pre-approved entry (name or name@version, matched without case for the name) covers d.
func Covers(entry string, d Dep) bool {
	name, ver, hasVer := strings.Cut(strings.TrimSpace(entry), "@")
	if strings.HasPrefix(entry, "@") { // a scoped npm package: @scope/name[@version]
		rest := entry[1:]
		n, v, ok := strings.Cut(rest, "@")
		name, ver, hasVer = "@"+n, v, ok
	}
	if !strings.EqualFold(name, d.Name) {
		return false
	}
	return !hasVer || ver == "*" || Normalize(ver) == Normalize(d.Version)
}

type unreadable string

func (u unreadable) Error() string { return string(u) + " is not a manifest AgentReady reads" }

func errUnreadable(base string) error { return unreadable(base) }

var goRequire = regexp.MustCompile(`^\s*(?:require\s+)?([^\s()]+)\s+(v[^\s]+)`)

func parseGoMod(s string) map[string]string {
	out := map[string]string{}
	block := false
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(strings.SplitN(line, "//", 2)[0])
		switch {
		case line == "":
			continue
		case strings.HasPrefix(line, "require") && strings.HasSuffix(line, "("):
			block = true
			continue
		case block && line == ")":
			block = false
			continue
		}
		if block || strings.HasPrefix(line, "require ") {
			if m := goRequire.FindStringSubmatch(line); m != nil {
				out[m[1]] = m[2]
			}
		}
	}
	return out
}

func parseJSON(data []byte, keys ...string) (map[string]string, error) {
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, k := range keys {
		raw, ok := doc[k]
		if !ok {
			continue
		}
		var m map[string]string
		if err := json.Unmarshal(raw, &m); err != nil {
			return nil, err
		}
		for n, v := range m {
			if n == "php" || strings.HasPrefix(n, "ext-") && k != "dependencies" { // composer platform requirements
				continue
			}
			out[n] = v
		}
	}
	return out, nil
}

var (
	tomlSection = regexp.MustCompile(`^\[\s*([^\]]+?)\s*\]$`)
	tomlKey     = regexp.MustCompile(`^([A-Za-z0-9_.-]+|"[^"]+")\s*=\s*(.+)$`)
	tomlVersion = regexp.MustCompile(`version\s*=\s*"([^"]*)"`)
	tomlString  = regexp.MustCompile(`^"([^"]*)"`)
)

func parseTOMLTables(s string, want func(string) bool) map[string]string {
	out := map[string]string{}
	in := false
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if m := tomlSection.FindStringSubmatch(line); m != nil {
			in = want(strings.Trim(m[1], "[] "))
			continue
		}
		if !in {
			continue
		}
		m := tomlKey.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		name, val := strings.Trim(m[1], `"`), strings.TrimSpace(m[2])
		if v := tomlString.FindStringSubmatch(val); v != nil {
			out[name] = v[1]
		} else if v := tomlVersion.FindStringSubmatch(val); v != nil {
			out[name] = v[1]
		} else {
			out[name] = "" // a path or git dependency without a version
		}
	}
	return out
}

var pep508 = regexp.MustCompile(`^\s*([A-Za-z0-9][A-Za-z0-9._-]*)(?:\[[^\]]*\])?\s*(.*)$`)

// requirement splits one PEP 508 line into a normalised name and its version specifier.
func requirement(line string) (string, string, bool) {
	line = strings.TrimSpace(strings.SplitN(line, "#", 2)[0])
	line = strings.TrimSpace(strings.SplitN(line, ";", 2)[0]) // environment markers
	if line == "" || strings.HasPrefix(line, "-") || strings.Contains(line, "://") {
		return "", "", false
	}
	m := pep508.FindStringSubmatch(line)
	if m == nil {
		return "", "", false
	}
	return strings.ToLower(strings.NewReplacer("_", "-", ".", "-").Replace(m[1])), strings.TrimSpace(m[2]), true
}

func parseRequirements(s string) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(s, "\n") {
		if n, v, ok := requirement(line); ok {
			out[n] = v
		}
	}
	return out
}

var quoted = regexp.MustCompile(`"([^"]+)"|'([^']+)'`)

func parsePyProject(s string) map[string]string {
	out := parseTOMLTables(s, func(section string) bool {
		return section == "tool.poetry.dependencies" || section == "tool.poetry.dev-dependencies" ||
			(strings.HasPrefix(section, "tool.poetry.group.") && strings.HasSuffix(section, ".dependencies"))
	})
	delete(out, "python")
	// PEP 621: dependencies = [ … ] in [project], and the lists of [project.optional-dependencies].
	section, inList := "", false
	for _, line := range strings.Split(s, "\n") {
		t := strings.TrimSpace(line)
		if m := tomlSection.FindStringSubmatch(t); m != nil {
			section, inList = m[1], false
			continue
		}
		listed := (section == "project" && strings.HasPrefix(t, "dependencies")) || section == "project.optional-dependencies" ||
			section == "dependency-groups"
		if !inList && listed && strings.Contains(t, "=") && strings.Contains(t, "[") {
			inList = true
			t = t[strings.Index(t, "[")+1:]
		}
		if !inList {
			continue
		}
		end := strings.Contains(t, "]") && !strings.Contains(t, "[")
		for _, q := range quoted.FindAllStringSubmatch(t, -1) {
			item := q[1]
			if item == "" {
				item = q[2]
			}
			if n, v, ok := requirement(item); ok {
				out[n] = v
			}
		}
		if end || (strings.HasSuffix(t, "]") && strings.Count(t, "]") > strings.Count(t, "[")) {
			inList = false
		}
	}
	return out
}
