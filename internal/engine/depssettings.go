package engine

import (
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/afterleads/agentready/internal/platform"
)

// DepsSetting is how one package manager of the project is set to wait before it installs a new release.
type DepsSetting struct {
	Manager string `json:"manager"`
	Dir     string `json:"dir"`  // the folder of its lockfile, "." for the root
	File    string `json:"file"` // where the setting lives, relative to the project root
	Key     string `json:"key"`
	Value   string `json:"value,omitempty"` // as written; empty when it is not set
	Days    int    `json:"days"`            // the wait in whole days; 0 when not set
	// Status is ok, short (less than deps.min_release_days), missing or fixed-date (uv pinned to a date, which does
	// not move).
	Status string `json:"status"`
	Fix    string `json:"fix,omitempty"` // the line to add, for short and missing
}

// managerOf names the package manager a lockfile belongs to and how its release-age setting is read.
type ageSetting struct {
	manager, file, section, key string
	toDays                      func(string) (int, bool)
	fix                         func(days int) string
}

var (
	plainNumber = regexp.MustCompile(`^\d+$`)
	durationRE  = regexp.MustCompile(`^(\d+)\s*(m|min|mins|minutes?|h|hours?|d|days?|w|weeks?)$`)
	isoDays     = regexp.MustCompile(`^P(\d+)D$`)
)

// durationDays reads a duration such as 7d, "7 days", 1w, 90m or P7D as whole days; bare is the unit of a plain
// number, in seconds.
func durationDays(v string, bare float64) (int, bool) {
	v = strings.ToLower(strings.TrimSpace(strings.Trim(strings.TrimSpace(v), `"'`)))
	if plainNumber.MatchString(v) {
		n, _ := strconv.ParseFloat(v, 64)
		return int(n * bare / 86400), true
	}
	if m := isoDays.FindStringSubmatch(strings.ToUpper(v)); m != nil {
		n, _ := strconv.Atoi(m[1])
		return n, true
	}
	m := durationRE.FindStringSubmatch(v)
	if m == nil {
		return 0, false
	}
	n, _ := strconv.ParseFloat(m[1], 64)
	unit := map[byte]float64{'m': 60, 'h': 3600, 'd': 86400, 'w': 7 * 86400}[m[2][0]]
	return int(n * unit / 86400), true
}

// ageSettingFor is the release-age setting of the package manager that owns the lockfile, if AgentReady knows one.
func ageSettingFor(lock string, data func(string) []byte) (ageSetting, bool) {
	switch path.Base(lock) {
	case "package-lock.json", "npm-shrinkwrap.json":
		return ageSetting{"npm", ".npmrc", "", "min-release-age", func(v string) (int, bool) { return durationDays(v, 86400) },
			func(d int) string { return "min-release-age=" + strconv.Itoa(d) }}, true
	case "pnpm-lock.yaml":
		return ageSetting{"pnpm", "pnpm-workspace.yaml", "", "minimumReleaseAge", func(v string) (int, bool) { return durationDays(v, 60) },
			func(d int) string { return "minimumReleaseAge: " + strconv.Itoa(d*1440) }}, true
	case "yarn.lock":
		if !strings.Contains(string(data(lock)), "__metadata:") {
			return ageSetting{}, false // Yarn classic has no such setting
		}
		return ageSetting{"yarn", ".yarnrc.yml", "", "npmMinimalAgeGate", func(v string) (int, bool) { return durationDays(v, 60) },
			func(d int) string { return `npmMinimalAgeGate: "` + strconv.Itoa(d) + `d"` }}, true
	case "bun.lock", "bun.lockb":
		return ageSetting{"bun", "bunfig.toml", "install", "minimumReleaseAge", func(v string) (int, bool) { return durationDays(v, 1) },
			func(d int) string { return "[install] minimumReleaseAge = " + strconv.Itoa(d*86400) }}, true
	case "uv.lock":
		return ageSetting{"uv", "pyproject.toml", "tool.uv", "exclude-newer", func(v string) (int, bool) { return durationDays(v, 86400) },
			func(d int) string { return `[tool.uv] exclude-newer = "` + strconv.Itoa(d) + ` days"` }}, true
	case "Cargo.lock":
		return ageSetting{"cargo", ".cargo/config.toml", "registry", "global-min-publish-age", func(v string) (int, bool) { return durationDays(v, 86400) },
			func(d int) string { return `[registry] global-min-publish-age = "` + strconv.Itoa(d) + ` days"` }}, true
	}
	return ageSetting{}, false
}

var settingLine = regexp.MustCompile(`^\s*([A-Za-z0-9_.-]+)\s*[:=]\s*(.*?)\s*$`)

// readSetting finds key in a config file: an .npmrc or TOML line (key = value, inside [section] when one is given) or
// a top-level YAML key (key: value).
func readSetting(text, section, key string) (string, bool) {
	cur := ""
	for _, line := range strings.Split(text, "\n") {
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "#") || strings.HasPrefix(t, ";") {
			continue
		}
		if strings.HasPrefix(t, "[") && strings.HasSuffix(t, "]") {
			cur = strings.Trim(t, "[] ")
			continue
		}
		if strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") {
			continue // nested YAML
		}
		m := settingLine.FindStringSubmatch(t)
		if m == nil || m[1] != key || cur != section {
			continue
		}
		v, _, _ := strings.Cut(m[2], " #")
		return strings.TrimSpace(v), true
	}
	return "", false
}

// DepsSettings reports, for each package manager whose lockfile the project has, whether it is set to wait at least
// deps.min_release_days before installing a newly published version: the window in which most malicious releases
// are found and pulled. The settings are read where the package manager reads them: beside the lockfile, or at the
// project root.
func (e *Engine) DepsSettings() ([]DepsSetting, error) {
	files, err := e.Work.LsWorkFiles()
	if err != nil {
		return nil, err
	}
	read := func(rel string) []byte {
		b, _ := platform.ReadFile(e.Work.Dir+"/"+rel, 4<<20)
		return b
	}
	want := e.Cfg.Deps.MinReleaseDays
	seen := map[string]bool{}
	out := []DepsSetting{}
	for _, f := range files {
		if strings.Contains("/"+f, "/node_modules/") {
			continue
		}
		a, ok := ageSettingFor(f, read)
		if !ok {
			continue
		}
		dir := path.Dir(f)
		if seen[a.manager+"\x00"+dir] {
			continue
		}
		seen[a.manager+"\x00"+dir] = true
		s := DepsSetting{Manager: a.manager, Dir: dir, File: path.Join(dir, a.file), Key: a.key, Status: "missing"}
		cands := [][2]string{{path.Join(dir, a.file), a.section}, {a.file, a.section}}
		if a.manager == "uv" {
			cands = append(cands, [2]string{path.Join(dir, "uv.toml"), ""}, [2]string{"uv.toml", ""})
		}
		for _, c := range cands {
			cand := c[0]
			v, found := readSetting(string(read(cand)), c[1], a.key)
			if !found {
				continue
			}
			s.File, s.Value = cand, v
			if days, ok := a.toDays(v); ok {
				s.Days = days
				if days >= want {
					s.Status = "ok"
				} else {
					s.Status = "short"
				}
			} else if _, terr := time.Parse(time.RFC3339, strings.Trim(v, `"'`)); terr == nil && a.manager == "uv" {
				s.Status = "fixed-date"
			} else {
				s.Status = "short"
			}
			break
		}
		if s.Status == "missing" || s.Status == "short" {
			s.Fix = a.fix(want)
		}
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].File+out[i].Manager < out[j].File+out[j].Manager })
	return out, nil
}
