package verify

import (
	"bufio"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// CoverageFormats lists the coverage report formats.
var CoverageFormats = []string{"gocover", "lcov", "cobertura"}

// ParseCoverage returns the line or statement coverage of a report as a percentage. A value that is not a number
// between 0 and 100 (NaN, an infinity, more lines hit than found) is an error, so a broken report never passes a
// threshold.
func ParseCoverage(format string, data []byte) (float64, error) {
	var v float64
	var err error
	switch format {
	case "gocover":
		v, err = ParseGoCover(data)
	case "lcov":
		v, err = ParseLCOV(data)
	case "cobertura":
		v, err = ParseCobertura(data)
	default:
		return 0, fmt.Errorf("unknown coverage format %q", format)
	}
	if err != nil {
		return 0, err
	}
	if math.IsNaN(v) || v < 0 || v > 100 {
		return 0, fmt.Errorf("%s: the coverage %v is not a percentage between 0 and 100", format, v)
	}
	return v, nil
}

// ParseGoCover reads a Go cover profile ("mode:" line, then "file:start,end statements count"). A block listed more
// than once (profiles merged from several packages or runs) counts once, covered when any listing covered it.
func ParseGoCover(data []byte) (float64, error) {
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 64*1024), 16*1024*1024)
	type block struct {
		stmts   int
		covered bool
	}
	blocks := map[string]*block{}
	mode := false
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "mode:") {
			mode = true
			continue
		}
		f := strings.Fields(line)
		if len(f) != 3 {
			return 0, fmt.Errorf("gocover: malformed line %q", line)
		}
		stmts, err1 := strconv.Atoi(f[1])
		count, err2 := strconv.Atoi(f[2])
		if err1 != nil || err2 != nil || stmts < 0 || count < 0 {
			return 0, fmt.Errorf("gocover: malformed line %q", line)
		}
		b := blocks[f[0]]
		if b == nil {
			b = &block{stmts: stmts}
			blocks[f[0]] = b
		}
		b.covered = b.covered || count > 0
	}
	if err := sc.Err(); err != nil {
		return 0, err
	}
	if !mode {
		return 0, errors.New("gocover: no mode line")
	}
	var total, covered int
	for _, b := range blocks {
		total += b.stmts
		if b.covered {
			covered += b.stmts
		}
	}
	return ratio(covered, total), nil
}

// ParseLCOV sums the LH and LF records of every file; a file without them is counted from its DA lines.
func ParseLCOV(data []byte) (float64, error) {
	var total, hit, daTotal, daHit int
	var haveLF, files bool
	flush := func() {
		if !haveLF {
			total += daTotal
			hit += daHit
		}
		daTotal, daHit, haveLF = 0, 0, false
	}
	for _, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(raw)
		key, val, _ := strings.Cut(line, ":")
		switch key {
		case "SF":
			files = true
		case "LF":
			n, err := strconv.Atoi(val)
			if err != nil || n < 0 {
				return 0, fmt.Errorf("lcov: malformed %q", line)
			}
			total += n
			haveLF = true
		case "LH":
			n, err := strconv.Atoi(val)
			if err != nil || n < 0 {
				return 0, fmt.Errorf("lcov: malformed %q", line)
			}
			hit += n
		case "DA":
			parts := strings.Split(val, ",")
			if len(parts) < 2 {
				return 0, fmt.Errorf("lcov: malformed %q", line)
			}
			daTotal++
			if n, err := strconv.Atoi(parts[1]); err == nil && n > 0 {
				daHit++
			}
		}
		if line == "end_of_record" {
			flush()
		}
	}
	flush()
	if !files {
		return 0, errors.New("lcov: no SF record")
	}
	return ratio(hit, total), nil
}

var coberturaRoot = regexp.MustCompile(`(?s)<coverage\b[^>]*>`)

// ParseCobertura reads the root element: lines-covered over lines-valid, or line-rate when those are absent.
func ParseCobertura(data []byte) (float64, error) {
	root := coberturaRoot.Find(data)
	if root == nil {
		return 0, errors.New("cobertura: no coverage element")
	}
	var el struct {
		LineRate     string `xml:"line-rate,attr"`
		LinesCovered string `xml:"lines-covered,attr"`
		LinesValid   string `xml:"lines-valid,attr"`
	}
	if err := xml.Unmarshal(append(bytes.TrimSuffix(root, []byte(">")), []byte("/>")...), &el); err != nil {
		return 0, fmt.Errorf("cobertura: %w", err)
	}
	if c, err1 := strconv.Atoi(el.LinesCovered); err1 == nil && c >= 0 {
		if v, err2 := strconv.Atoi(el.LinesValid); err2 == nil && v >= 0 {
			return ratio(c, v), nil
		}
	}
	r, err := strconv.ParseFloat(el.LineRate, 64)
	if err != nil || math.IsNaN(r) || math.IsInf(r, 0) || r < 0 || r > 1 {
		return 0, errors.New("cobertura: no line-rate between 0 and 1, and no lines-covered and lines-valid")
	}
	return r * 100, nil
}

// ratio is covered/total as a percentage; nothing to cover is full coverage.
func ratio(covered, total int) float64 {
	if total == 0 {
		return 100
	}
	return float64(covered) * 100 / float64(total)
}

var versionRE = regexp.MustCompile(`v?(\d+\.\d+(?:\.\d+)?(?:[-+][0-9A-Za-z.-]+)?)`)

// ExtractVersion returns the first version number in a tool's version output ("go version go1.27.5 linux/amd64"
// gives 1.27.5), or the first line when there is none.
func ExtractVersion(out string) string {
	if m := versionRE.FindStringSubmatch(out); m != nil {
		return m[1]
	}
	line, _, _ := strings.Cut(strings.TrimSpace(out), "\n")
	return strings.TrimSpace(line)
}

// PinMatches reports whether a version satisfies a pin: equal, or the pin is a prefix ending at a dot ("1.27" pins
// every 1.27.x). An empty pin matches anything.
func PinMatches(version, pin string) bool {
	pin = strings.TrimPrefix(strings.TrimSpace(pin), "v")
	version = strings.TrimPrefix(strings.TrimSpace(version), "v")
	if pin == "" {
		return true
	}
	return version == pin || strings.HasPrefix(version, pin+".") || strings.HasPrefix(version, pin+"-") || strings.HasPrefix(version, pin+"+")
}
