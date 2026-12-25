// Package secrets detects credentials in text. A finding names the rule and the place, never the value: the
// value only appears as a hash, which is what an allowlist entry records.
package secrets

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"math"
	"path"
	"regexp"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v4"
)

// Rule identifiers.
const (
	PrivateKey       = "SEC-PRIVATE-KEY"
	AWSKey           = "SEC-AWS-KEY"
	GitHubToken      = "SEC-GITHUB-TOKEN"
	GenericToken     = "SEC-GENERIC-TOKEN"
	JWT              = "SEC-JWT"
	Assignment       = "SEC-ASSIGNMENT"
	Entropy          = "SEC-ENTROPY"
	ConnectionString = "SEC-CONNECTION-STRING"
)

// Rules lists every rule with what it detects, for help and documentation.
var Rules = []struct{ ID, Detects string }{
	{PrivateKey, "-----BEGIN … PRIVATE KEY----- blocks"},
	{AWSKey, "AWS access key identifiers and secret key assignments"},
	{GitHubToken, "ghp_, gho_, ghu_, ghs_, ghr_ and github_pat_ tokens"},
	{GenericToken, "provider prefixes (sk-, xox[baprs]-, AIza, glpat-) with sufficient length"},
	{JWT, "three base64url segments with a JSON header"},
	{Assignment, "password, passwd, secret, token or api_key assigned a quoted literal of 12 or more characters"},
	{Entropy, "strings of 32 or more characters with high Shannon entropy, outside lockfiles and hashes"},
	{ConnectionString, "URLs with embedded credentials"},
}

// AllowMarker on a line exempts that line from the rule named after it.
const AllowMarker = "agentready:allow-secret"

// EntropyThreshold is the Shannon entropy, in bits per character, above which a long token counts as a secret.
const EntropyThreshold = 4.2

type pattern struct {
	rule  string
	re    *regexp.Regexp
	group int // the submatch that is the value; 0 is the whole match
	check func(string) bool
}

var patterns = []pattern{
	{rule: PrivateKey, re: regexp.MustCompile(`-----BEGIN ((RSA|DSA|EC|OPENSSH|ENCRYPTED|PGP) )?PRIVATE KEY( BLOCK)?-----`)},
	{rule: AWSKey, re: regexp.MustCompile(`\b((AKIA|ASIA|ABIA|ACCA)[0-9A-Z]{16})\b`), group: 1},
	{rule: AWSKey, re: regexp.MustCompile(`(?i)aws_?secret_?access_?key["']?\s*[:=]\s*["']?([A-Za-z0-9/+]{40})\b`), group: 1},
	{rule: GitHubToken, re: regexp.MustCompile(`\b(gh[pousr]_[A-Za-z0-9]{36,255}|github_pat_[A-Za-z0-9_]{22,255})\b`), group: 1},
	{rule: GenericToken, re: regexp.MustCompile(`(?:^|[^A-Za-z0-9])((?:sk-(?:proj-|ant-)?[A-Za-z0-9_-]{20,})|xox[baprs]-[A-Za-z0-9-]{10,}|AIza[0-9A-Za-z_-]{35}|glpat-[A-Za-z0-9_-]{20,})`), group: 1},
	{rule: JWT, re: regexp.MustCompile(`\b(eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,})`), group: 1, check: jwtHeader},
	{rule: Assignment, re: regexp.MustCompile(`(?i)\b(?:password|passwd|pwd|secret|token|api[_-]?key|access[_-]?key|private[_-]?key)["']?\s*(?::=|=|:)\s*["']([^"'\s]{12,})["']`), group: 1, check: notPlaceholder},
	{rule: ConnectionString, re: regexp.MustCompile(`\b[a-zA-Z][a-zA-Z0-9+.-]*://[^\s:/@'"]+:([^\s@/'"]+)@[^\s'"]+`), group: 1, check: notPlaceholder},
}

// constantName is an upper-case identifier such as SEC-PRIVATE-KEY or API_TOKEN_NAME: a name, not a value.
var constantName = regexp.MustCompile(`^[A-Z][A-Z0-9_-]*$`)

var tokenRE = regexp.MustCompile(`[A-Za-z0-9+/=_-]{32,}`)

// winPathRE is a Windows path of three or more parts, with single backslashes or with the doubled ones of JSON and Go
// strings, such as C:\\Users\\me\\AppData\\Local\\Temp\\TestName123\\001. The token pattern stops at a backslash, so
// without this a long folder name inside such a path is scanned alone, where a slash path is skipped whole.
var winPathRE = regexp.MustCompile(`(?:[A-Za-z]:|\\\\)?(?:\\{1,2}[A-Za-z0-9 ._~+=()$#@!-]+){3,}`)

// recordedNameRE finds the names that the engine reads from the computer and writes into its own records: the host and
// the operating-system user of an event, a session or a decision, and the "human:<user>" that answers or validates an
// entry. Build servers, containers and cloud desktops have long names that look random
// (payments-worker-7d9f8b6c5d-x2x4z, or one with a UUID in it). A name has no '/', '+' or '=', as base64 may have.
var recordedNameRE = regexp.MustCompile(`"(?:host|os_user)"\s*:\s*"[^"/+=]*"|\bhuman:[A-Za-z0-9._@-]+`)

// inSpans reports whether the span loc lies inside one of spans.
func inSpans(loc []int, spans [][]int) bool {
	for _, s := range spans {
		if loc[0] >= s[0] && loc[1] <= s[1] {
			return true
		}
	}
	return false
}

// Finding is one detected secret.
type Finding struct {
	Rule string `json:"rule"`
	Path string `json:"path"`
	Line int    `json:"line"`
	Hash string `json:"hash"` // sha256 of the value, for an allowlist entry
	// Commit is, in a history scan, the commit that added the line.
	Commit string `json:"commit,omitempty"`
}

// Where is "path:line", after "commit:" in a history scan.
func (f Finding) Where() string {
	w := f.Path
	if f.Line != 0 {
		w += ":" + itoa(f.Line)
	}
	if f.Commit != "" {
		c := f.Commit
		if len(c) > 12 {
			c = c[:12]
		}
		w = c + ":" + w
	}
	return w
}

// Allow is one allowlist entry: a path (a glob), a rule and the hash of the value.
type Allow struct {
	Path string `yaml:"path" json:"path"`
	Rule string `yaml:"rule" json:"rule"`
	Hash string `yaml:"hash" json:"hash"`
}

// Allowlist is kit/overrides/secrets-allow.yaml.
type Allowlist struct {
	Allow []Allow `yaml:"allow" json:"allow"`
}

// ParseAllowlist reads an allowlist file; empty input is an empty list.
func ParseAllowlist(b []byte) (Allowlist, error) {
	var a Allowlist
	if len(strings.TrimSpace(string(b))) == 0 {
		return a, nil
	}
	err := yaml.Unmarshal(b, &a)
	return a, err
}

// Allows reports whether the list exempts a finding.
func (a Allowlist) Allows(f Finding) bool {
	for _, e := range a.Allow {
		if e.Rule != f.Rule || e.Hash != f.Hash {
			continue
		}
		if ok, _ := path.Match(e.Path, f.Path); ok || e.Path == f.Path {
			return true
		}
	}
	return false
}

// Hash is the allowlist hash of a value.
func Hash(value string) string {
	s := sha256.Sum256([]byte(value))
	return "sha256:" + hex.EncodeToString(s[:])
}

// lockfiles hold hashes that look random by design.
var lockfiles = map[string]bool{"go.sum": true, "package-lock.json": true, "npm-shrinkwrap.json": true, "yarn.lock": true,
	"pnpm-lock.yaml": true, "bun.lock": true, "Cargo.lock": true, "poetry.lock": true, "uv.lock": true, "Pipfile.lock": true,
	"Gemfile.lock": true, "composer.lock": true, "mix.lock": true, "pubspec.lock": true, "packages.lock.json": true, "flake.lock": true}

// IsLockfile reports whether a path is a dependency lockfile.
func IsLockfile(p string) bool {
	b := path.Base(p)
	return lockfiles[b] || strings.HasSuffix(b, ".lock")
}

// ScanLine returns the secrets on one line of path.
func ScanLine(p string, n int, line string) []Finding { return scanLine(p, n, line, false) }

// scanLine is ScanLine; with records set, the line is from the engine's own records, where the entropy rule leaves out
// the names of the computer and its user (recordedNameRE). The rules for known formats still apply to them.
func scanLine(p string, n int, line string, records bool) []Finding {
	if len(line) > 4096 { // minified or generated content: scan the start only
		line = line[:4096]
	}
	var out []Finding
	seen := map[string]bool{}
	add := func(rule, value string) {
		if seen[value] { // one finding per value: the first, most specific rule names it
			return
		}
		seen[value] = true
		if allowedInline(line, rule) {
			return
		}
		out = append(out, Finding{Rule: rule, Path: p, Line: n, Hash: Hash(value)})
	}
	for _, v := range detect(line, !IsLockfile(p), records) {
		add(v.rule, v.value)
	}
	return out
}

type detected struct{ rule, value string }

// detect returns the secret values on one line, most specific rule first. With entropy set, the entropy rule runs
// when no named rule matched; with records set, it leaves out the names the engine recorded.
func detect(line string, entropy, records bool) []detected {
	var out []detected
	for _, pt := range patterns {
		for _, m := range pt.re.FindAllStringSubmatch(line, -1) {
			v := m[pt.group]
			if pt.check != nil && !pt.check(v) {
				continue
			}
			out = append(out, detected{pt.rule, v})
		}
	}
	if len(out) == 0 && entropy {
		known := winPathRE.FindAllStringIndex(line, -1)
		if records {
			known = append(known, recordedNameRE.FindAllStringIndex(line, -1)...)
		}
		for _, loc := range tokenRE.FindAllStringIndex(line, -1) {
			tok := line[loc[0]:loc[1]]
			if highEntropy(tok) && !inSpans(loc, known) {
				out = append(out, detected{Entropy, tok})
			}
		}
	}
	return out
}

// privateKeyBlock is a whole private key block, or its start when the end is missing.
var privateKeyBlock = regexp.MustCompile(`(?s)-----BEGIN ((RSA|DSA|EC|OPENSSH|ENCRYPTED|PGP) )?PRIVATE KEY( BLOCK)?-----.*?(-----END [A-Z ]*PRIVATE KEY( BLOCK)?-----|\z)`)

// Redacted is what a redacted value becomes: the rule that found it, never the value.
func Redacted(rule string) string { return "[redacted " + rule + "]" }

// Redact replaces every secret value in text with Redacted(rule), for text that leaves the program or lands in the
// worklog: hook answers, error messages, recorded commands and gate output (NFR-0010). It applies the named rules
// only: the entropy rule would also take signatures, digests and other random-looking values the program needs, so
// it stays with the scan and the commit guard. Inline allow markers do not apply here. Text without a secret comes
// back unchanged.
func Redact(text string) string {
	text = privateKeyBlock.ReplaceAllString(text, Redacted(PrivateKey))
	lines := strings.Split(text, "\n")
	changed := false
	for i, line := range lines {
		for _, d := range detect(line, false, false) {
			if d.value == "" || !strings.Contains(line, d.value) {
				continue
			}
			line = strings.ReplaceAll(line, d.value, Redacted(d.rule))
			changed = true
		}
		lines[i] = line
	}
	if !changed {
		return text
	}
	return strings.Join(lines, "\n")
}

// HasSecret reports whether text holds a value that Redact would replace.
func HasSecret(text string) bool { return Redact(text) != text }

// Scan returns the secrets in a whole text.
func Scan(p, text string) []Finding { return scan(p, text, false) }

// ScanRecords is Scan for a file of the vault: the names of the computer and its user in the engine's records are no
// secrets, however random they look.
func ScanRecords(p, text string) []Finding { return scan(p, text, true) }

func scan(p, text string, records bool) []Finding {
	var out []Finding
	for i, line := range strings.Split(text, "\n") {
		out = append(out, scanLine(p, i+1, line, records)...)
	}
	return out
}

func allowedInline(line, rule string) bool {
	i := strings.Index(line, AllowMarker)
	if i < 0 {
		return false
	}
	for _, f := range strings.Fields(line[i+len(AllowMarker):]) {
		if strings.Trim(f, ",;*/#-") == rule {
			return true
		}
	}
	return false
}

// highEntropy decides whether a long token looks random. Hexadecimal strings (hashes, object names), slash paths and
// identifiers made of words (CamelCase or snake_case names) are not counted.
func highEntropy(tok string) bool {
	t := strings.Trim(tok, "=")
	if len(t) < 32 || isHex(t) || strings.Count(t, "/") > 2 || wordShare(t) >= 0.5 || sequenceShare(t) >= 0.8 {
		return false
	}
	var lower, upper, digit int
	for _, r := range t {
		switch {
		case r >= 'a' && r <= 'z':
			lower = 1
		case r >= 'A' && r <= 'Z':
			upper = 1
		case r >= '0' && r <= '9':
			digit = 1
		}
	}
	if lower+upper+digit < 2 {
		return false
	}
	return shannon(t) >= EntropyThreshold
}

// wordRE is a word inside an identifier: an optional capital and three or more small letters.
var wordRE = regexp.MustCompile(`[A-Z]?[a-z]{3,}`)

// wordShare is the share of a token's characters that belong to words. Random strings have few; identifiers are
// mostly words.
func wordShare(t string) float64 {
	n := 0
	for _, w := range wordRE.FindAllString(t, -1) {
		n += len(w)
	}
	return float64(n) / float64(len(t))
}

// sequenceShare is the share of a token's characters that stand in runs of four or more consecutive characters
// (abcd, XYZ, 0123…). An alphabet constant such as the base62 or base64 digits is almost entirely such runs; a random
// key has next to none. With the threshold at 0.8, a key of 32 or more random characters glued to the base62
// alphabet still stays below it (62 of 94 characters), so a real key cannot hide behind an alphabet.
func sequenceShare(t string) float64 {
	r := []rune(t)
	in, start := 0, 0
	for i := 1; i <= len(r); i++ {
		if i < len(r) && r[i] == r[i-1]+1 {
			continue
		}
		if i-start >= 4 {
			in += i - start
		}
		start = i
	}
	return float64(in) / float64(len(r))
}

func isHex(s string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool {
		return (r < '0' || r > '9') && (r < 'a' || r > 'f') && (r < 'A' || r > 'F')
	})
}

func shannon(s string) float64 {
	counts := map[rune]int{}
	n := 0
	for _, r := range s {
		counts[r]++
		n++
	}
	h := 0.0
	for _, c := range counts {
		p := float64(c) / float64(n)
		h -= p * math.Log2(p)
	}
	return h
}

func jwtHeader(v string) bool {
	seg, _, _ := strings.Cut(v, ".")
	b, err := base64.RawURLEncoding.DecodeString(seg)
	return err == nil && strings.HasPrefix(strings.TrimSpace(string(b)), "{")
}

// notPlaceholder rejects values that are clearly not real: variables, templates and masks.
func notPlaceholder(v string) bool {
	if constantName.MatchString(v) {
		return false
	}
	l := strings.ToLower(v)
	switch l {
	case "password", "passwd", "pass", "secret", "pwd", "token", "test", "admin", "root", "guest":
		return false // documentation words, not credentials
	}
	switch {
	case strings.ContainsAny(v, "${}<>%"), strings.Contains(l, "****"), strings.Contains(l, "xxxx"),
		strings.Contains(l, "example"), strings.Contains(l, "changeme"), strings.Contains(l, "placeholder"),
		strings.Contains(l, "redacted"), strings.Contains(l, "your-"), strings.Contains(l, "your_"):
		return false
	}
	return true
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

// ScanDiff returns the secrets on the lines a unified diff adds (git diff -U0 with a/ and b/ prefixes). skip, when
// set, leaves out whole files by their path in the diff.
func ScanDiff(diff []byte, skip func(path string) bool) []Finding { return scanDiff(diff, skip, false) }

// ScanRecordsDiff is ScanDiff for a diff of the vault, as ScanRecords is Scan.
func ScanRecordsDiff(diff []byte, skip func(path string) bool) []Finding {
	return scanDiff(diff, skip, true)
}

func scanDiff(diff []byte, skip func(path string) bool, records bool) []Finding {
	var out []Finding
	// left counts the lines the current hunk still adds or keeps: within a hunk an added line whose text starts with
	// "++ " reads "+++ …" and is content, not the next file's header.
	file, line, left, skipping := "", 0, 0, false
	for _, l := range strings.Split(string(diff), "\n") {
		switch {
		case left > 0 && strings.HasPrefix(l, "+"):
			if !skipping {
				out = append(out, scanLine(file, line, l[1:], records)...)
			}
			line++
			left--
		case left > 0 && strings.HasPrefix(l, " "):
			line++
			left--
		case left > 0 && (strings.HasPrefix(l, "-") || strings.HasPrefix(l, "\\")):
		case strings.HasPrefix(l, "+++ "):
			file = strings.TrimPrefix(l, "+++ ")
			if unq, err := strconv.Unquote(file); err == nil {
				file = unq
			}
			file = strings.TrimPrefix(file, "b/")
			skipping = file == "/dev/null" || (skip != nil && skip(file))
		case strings.HasPrefix(l, "@@ "):
			// @@ -a,b +c,d @@
			line, left = 0, 1
			if i := strings.Index(l, " +"); i >= 0 {
				num := l[i+2:]
				if j := strings.IndexByte(num, ' '); j >= 0 {
					num = num[:j]
				}
				start, count, hasCount := strings.Cut(num, ",")
				line, _ = strconv.Atoi(start)
				if hasCount {
					left, _ = strconv.Atoi(count)
				}
			}
		default:
			left = 0
		}
	}
	return out
}

// RedactValue redacts every string of a decoded JSON value (maps, slices and strings; keys included). It reports
// whether anything changed; an unchanged value comes back as it was.
func RedactValue(v any) (any, bool) {
	switch x := v.(type) {
	case string:
		r := Redact(x)
		return r, r != x
	case map[string]any:
		changed := false
		out := make(map[string]any, len(x))
		for k, val := range x {
			rv, c := RedactValue(val)
			rk := Redact(k)
			changed = changed || c || rk != k
			out[rk] = rv
		}
		if !changed {
			return v, false
		}
		return out, true
	case []any:
		changed := false
		out := make([]any, len(x))
		for i, val := range x {
			var c bool
			out[i], c = RedactValue(val)
			changed = changed || c
		}
		if !changed {
			return v, false
		}
		return out, true
	}
	return v, false
}

// RedactJSON redacts the strings of a JSON document and encodes it again; anything that is not JSON is redacted as
// text. A document without a secret comes back byte for byte.
func RedactJSON(b []byte) []byte {
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		return []byte(Redact(string(b)))
	}
	r, changed := RedactValue(v)
	if !changed {
		return b
	}
	out, err := json.Marshal(r)
	if err != nil {
		return []byte(Redact(string(b)))
	}
	if len(b) > 0 && b[len(b)-1] == '\n' {
		out = append(out, '\n')
	}
	return out
}
