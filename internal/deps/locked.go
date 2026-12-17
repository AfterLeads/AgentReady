package deps

import (
	"bufio"
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"

	"go.yaml.in/yaml/v4"
)

// Ecosystems as OSV names them.
const (
	EcoGo        = "Go"
	EcoNpm       = "npm"
	EcoCrates    = "crates.io"
	EcoPyPI      = "PyPI"
	EcoPackagist = "Packagist"
	EcoRubyGems  = "RubyGems"
)

// LookalikeEcosystem is the look-alike list an OSV ecosystem's names are checked against; empty when there is none.
func LookalikeEcosystem(eco string) string {
	return map[string]string{EcoNpm: Npm, EcoPyPI: PyPI, EcoCrates: Cargo}[eco]
}

// Package is one package version a lockfile pins.
type Package struct {
	Ecosystem string `json:"ecosystem"`
	Name      string `json:"name"`
	Version   string `json:"version"`
	Lockfile  string `json:"lockfile"`
	// Hash is the checksum the lockfile records for the version (integrity, checksum or go.sum hash), when it has one.
	Hash string `json:"hash,omitempty"`
	// Source is where the version comes from when the lockfile says (a registry URL, a git or tarball URL).
	Source string `json:"source,omitempty"`
	// Scripts reports that the version runs install scripts (npm hasInstallScript, pnpm requiresBuild).
	Scripts bool `json:"scripts,omitempty"`
}

// meta is what a lockfile records beside the name and version.
type meta struct {
	hash, source string
	scripts      bool
}

// Key names the package version across lockfiles: ecosystem/name@version.
func (p Package) Key() string { return p.Ecosystem + "/" + p.Name + "@" + p.Version }

// Lockfiles are the lockfiles ParseLock reads.
var Lockfiles = []string{"go.sum", "package-lock.json", "npm-shrinkwrap.json", "yarn.lock", "pnpm-lock.yaml", "Cargo.lock",
	"poetry.lock", "uv.lock", "composer.lock", "Gemfile.lock"}

// IsReadableLock reports whether ParseLock reads the file (a lockfile above, or a requirements file of exact pins).
func IsReadableLock(p string) bool {
	base := path.Base(p)
	for _, l := range Lockfiles {
		if base == l {
			return true
		}
	}
	return requirements.MatchString(base)
}

// ParseLock reads the package versions a lockfile pins, sorted and without repeats. Local and workspace packages,
// which no registry publishes, are left out.
func ParseLock(name string, data []byte) ([]Package, error) {
	base := path.Base(name)
	var out []Package
	var err error
	addm := func(eco, n, v string, m meta) {
		if n != "" && v != "" {
			out = append(out, Package{Ecosystem: eco, Name: n, Version: v, Lockfile: name, Hash: m.hash, Source: m.source, Scripts: m.scripts})
		}
	}
	add := func(eco, n, v string) { addm(eco, n, v, meta{}) }
	switch {
	case base == "go.sum":
		for _, line := range strings.Split(string(data), "\n") {
			f := strings.Fields(line)
			if len(f) == 3 && !strings.HasSuffix(f[1], "/go.mod") {
				addm(EcoGo, f[0], f[1], meta{hash: f[2]})
			}
		}
	case base == "package-lock.json" || base == "npm-shrinkwrap.json":
		err = npmLock(data, func(n, v string, m meta) { addm(EcoNpm, n, v, m) })
	case base == "yarn.lock":
		yarnLock(string(data), func(n, v string, m meta) { addm(EcoNpm, n, v, m) })
	case base == "pnpm-lock.yaml":
		err = pnpmLock(data, func(n, v string, m meta) { addm(EcoNpm, n, v, m) })
	case base == "Cargo.lock" || base == "poetry.lock" || base == "uv.lock":
		eco := EcoPyPI
		if base == "Cargo.lock" {
			eco = EcoCrates
		}
		for _, p := range tomlPackages(string(data)) {
			// A crate without a source, or a uv package from a folder, is the project's own.
			src := p["source"]
			if (base == "Cargo.lock" && src == "") || (base == "uv.lock" && strings.ContainsAny(src, "{") &&
				(strings.Contains(src, "editable") || strings.Contains(src, "virtual") || strings.Contains(src, "directory"))) {
				continue
			}
			addm(eco, p["name"], p["version"], meta{hash: p["checksum"], source: inlineSource(src)})
		}
	case base == "composer.lock":
		var c struct {
			Packages    []composerPackage `json:"packages"`
			PackagesDev []composerPackage `json:"packages-dev"`
		}
		if err = json.Unmarshal(data, &c); err == nil {
			for _, p := range append(c.Packages, c.PackagesDev...) {
				m := meta{hash: p.Dist.Shasum, source: p.Dist.URL}
				if m.hash == "" {
					m.hash = p.Dist.Reference
				}
				addm(EcoPackagist, p.Name, p.Version, m)
			}
		}
	case base == "Gemfile.lock":
		gemLock(string(data), func(n, v string) { add(EcoRubyGems, n, v) })
	case requirements.MatchString(base):
		for _, line := range strings.Split(string(data), "\n") {
			line = strings.TrimSpace(strings.SplitN(line, "#", 2)[0])
			if n, v, ok := strings.Cut(line, "=="); ok && !strings.ContainsAny(v, ",;<>") {
				n = strings.TrimSpace(strings.SplitN(n, "[", 2)[0])
				add(EcoPyPI, strings.ToLower(n), strings.TrimSpace(v))
			}
		}
	default:
		return nil, fmt.Errorf("%s is not a lockfile AgentReady reads", base)
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key() < out[j].Key() })
	return dedupe(out), nil
}

func dedupe(xs []Package) []Package {
	var out []Package
	for i, x := range xs {
		if i == 0 || x.Key() != xs[i-1].Key() {
			out = append(out, x)
		}
	}
	return out
}

type composerPackage struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Dist    struct {
		URL       string `json:"url"`
		Reference string `json:"reference"`
		Shasum    string `json:"shasum"`
	} `json:"dist"`
}

func npmLock(data []byte, add func(n, v string, m meta)) error {
	var l struct {
		Packages map[string]struct {
			Name             string `json:"name"`
			Version          string `json:"version"`
			Link             bool   `json:"link"`
			Resolved         string `json:"resolved"`
			Integrity        string `json:"integrity"`
			HasInstallScript bool   `json:"hasInstallScript"`
		} `json:"packages"`
		Dependencies map[string]json.RawMessage `json:"dependencies"`
	}
	if err := json.Unmarshal(data, &l); err != nil {
		return err
	}
	if len(l.Packages) > 0 {
		for k, p := range l.Packages {
			i := strings.LastIndex(k, "node_modules/")
			if k == "" || p.Link || i < 0 {
				continue // the project itself, a workspace link, or a workspace folder
			}
			n := k[i+len("node_modules/"):]
			if p.Name != "" {
				n = p.Name // an alias installs one package under another name
			}
			add(n, p.Version, meta{hash: p.Integrity, source: p.Resolved, scripts: p.HasInstallScript})
		}
		return nil
	}
	var walk func(map[string]json.RawMessage) error
	walk = func(m map[string]json.RawMessage) error {
		for n, raw := range m {
			var d struct {
				Version      string                     `json:"version"`
				Resolved     string                     `json:"resolved"`
				Integrity    string                     `json:"integrity"`
				Dependencies map[string]json.RawMessage `json:"dependencies"`
			}
			if err := json.Unmarshal(raw, &d); err != nil {
				return err
			}
			if !strings.HasPrefix(d.Version, "file:") {
				add(n, d.Version, meta{hash: d.Integrity, source: d.Resolved})
			}
			if err := walk(d.Dependencies); err != nil {
				return err
			}
		}
		return nil
	}
	return walk(l.Dependencies)
}

var (
	yarnVersion = regexp.MustCompile(`^\s+version:?\s+"?([^"\s]+)"?\s*$`)
	yarnField   = regexp.MustCompile(`^\s+(resolved|integrity|checksum|resolution):?\s+"?([^"\s]+)"?\s*$`)
)

func yarnLock(s string, add func(n, v string, m meta)) {
	name, version := "", ""
	var m meta
	flush := func() {
		if name != "" && version != "" && !strings.Contains(version, ":") { // workspace:, file: and link: are the project's own
			add(name, version, m)
		}
		name, version, m = "", "", meta{}
	}
	for _, line := range strings.Split(s, "\n") {
		switch {
		case line == "" || strings.HasPrefix(line, "#"):
		case !strings.HasPrefix(line, " ") && strings.HasSuffix(strings.TrimSpace(line), ":"):
			flush()
			spec := strings.Trim(strings.TrimSpace(strings.SplitN(strings.TrimSuffix(strings.TrimSpace(line), ":"), ",", 2)[0]), `"`)
			local := strings.Contains(spec, "@workspace:") || strings.Contains(spec, "@link:") || strings.Contains(spec, "@file:") ||
				strings.Contains(spec, "@portal:")
			if spec != "__metadata" && !local {
				if i := strings.LastIndex(spec, "@"); i > 0 {
					name = spec[:i]
				}
			}
		case name != "":
			if v := yarnVersion.FindStringSubmatch(line); v != nil && version == "" {
				version = v[1]
			} else if f := yarnField.FindStringSubmatch(line); f != nil {
				switch f[1] {
				case "resolved":
					m.source, _, _ = strings.Cut(f[2], "#")
				case "integrity", "checksum":
					m.hash = f[2]
				}
			}
		}
	}
	flush()
}

func pnpmLock(data []byte, add func(n, v string, m meta)) error {
	var l struct {
		Packages map[string]struct {
			Resolution struct {
				Integrity string `yaml:"integrity"`
				Tarball   string `yaml:"tarball"`
				Repo      string `yaml:"repo"`
			} `yaml:"resolution"`
			RequiresBuild bool `yaml:"requiresBuild"`
		} `yaml:"packages"`
	}
	if err := yaml.Unmarshal(data, &l); err != nil {
		return err
	}
	for k, p := range l.Packages {
		k = strings.TrimPrefix(k, "/")
		if i := strings.Index(k, "("); i > 0 {
			k = k[:i] // peer dependency suffix
		}
		i := strings.LastIndex(k, "@")
		if i <= 0 {
			continue
		}
		n, v := k[:i], k[i+1:]
		if strings.HasPrefix(v, "link:") || strings.HasPrefix(v, "file:") {
			continue
		}
		src := p.Resolution.Tarball
		if src == "" {
			src = p.Resolution.Repo
		}
		add(n, v, meta{hash: p.Resolution.Integrity, source: src, scripts: p.RequiresBuild})
	}
	return nil
}

var inlineKey = regexp.MustCompile(`(\w+)\s*=\s*"([^"]*)"`)

// inlineSource turns uv's inline source table ({ registry = "…" }, { git = "…" }) into a URL in the form other
// lockfiles use; any other source is returned as written.
func inlineSource(src string) string {
	if !strings.HasPrefix(src, "{") {
		return src
	}
	for _, m := range inlineKey.FindAllStringSubmatch(src, -1) {
		switch m[1] {
		case "registry", "url":
			return m[2]
		case "git":
			return "git+" + m[2]
		case "path", "editable", "directory", "virtual":
			return "file:" + m[2]
		}
	}
	return src
}

// tomlPackages reads the [[package]] tables of a TOML lockfile, with each key's value as written (strings
// unquoted, inline tables as text).
func tomlPackages(s string) []map[string]string {
	var out []map[string]string
	var cur map[string]string
	sc := bufio.NewScanner(strings.NewReader(s))
	sc.Buffer(make([]byte, 0, 64<<10), 4<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		switch {
		case line == "[[package]]":
			cur = map[string]string{}
			out = append(out, cur)
		case strings.HasPrefix(line, "["):
			cur = nil
		case cur != nil:
			if k, v, ok := strings.Cut(line, "="); ok {
				cur[strings.TrimSpace(k)] = strings.Trim(strings.TrimSpace(v), `"`)
			}
		}
	}
	return out
}

func gemLock(s string, add func(n, v string)) {
	section, specs := "", false
	for _, line := range strings.Split(s, "\n") {
		if line != "" && !strings.HasPrefix(line, " ") {
			section, specs = strings.TrimSpace(line), false
			continue
		}
		if strings.TrimSpace(line) == "specs:" {
			specs = section == "GEM"
			continue
		}
		if !specs || !strings.HasPrefix(line, "    ") || strings.HasPrefix(line, "     ") {
			continue
		}
		n, v, ok := strings.Cut(strings.TrimSpace(line), " (")
		if ok {
			add(n, strings.TrimSuffix(v, ")"))
		}
	}
}
