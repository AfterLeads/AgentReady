package guard

import (
	"fmt"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v4"
)

// Decisions.
const (
	Allow   = "allow"
	Ask     = "ask"
	Deny    = "deny"
	Network = "network" // a rule decision only: resolved by guard.network
)

// Rule is one entry of the rule table.
type Rule struct {
	ID          string   `yaml:"id" json:"id"`
	Category    string   `yaml:"category" json:"category"`
	Match       Match    `yaml:"match" json:"match"`
	Decision    string   `yaml:"decision" json:"decision"`
	Reason      string   `yaml:"reason" json:"reason,omitempty"`
	Alternative string   `yaml:"alternative" json:"alternative,omitempty"`
	Tags        []string `yaml:"tags" json:"tags,omitempty"`
	// Pack names the opt-in group the rule belongs to (guard.packs); a rule without one always applies.
	Pack string `yaml:"pack" json:"pack,omitempty"`

	program, any, all, none, env, fedBy []*regexp.Regexp
	sub                                 [][]*regexp.Regexp
	code                                []*regexp.Regexp
}

// Match is the condition of a rule; every field given must hold.
type Match struct {
	Program []string `yaml:"program" json:"program,omitempty"`
	Sub     []string `yaml:"sub" json:"sub,omitempty"`
	Any     []string `yaml:"any" json:"any,omitempty"`
	All     []string `yaml:"all" json:"all,omitempty"`
	None    []string `yaml:"none" json:"none,omitempty"`
	Env     []string `yaml:"env" json:"env,omitempty"`
	FedBy   []string `yaml:"fed_by" json:"fed_by,omitempty"`
	Code    []string `yaml:"code" json:"code,omitempty"`
	Dialect []string `yaml:"dialect" json:"dialect,omitempty"`
	MinPos  int      `yaml:"min_pos" json:"min_pos,omitempty"`
	MaxPos  int      `yaml:"max_pos" json:"max_pos,omitempty"`
	When    string   `yaml:"when" json:"when,omitempty"`
}

// Rules is a loaded rule table.
type Rules struct {
	Version int     `yaml:"version"`
	List    []*Rule `yaml:"rules"`
}

var whens = map[string]bool{"push-protected": true, "merge-protected": true, "protected-ref": true, "path-checkout": true, "forge-write": true, "packages": true,
	"lookalike-packages": true, "hidden-command": true, "computed-call": true, "carries-engine": true, agentDecision: true, agentService: true, agentResume: true,
	agentRun: true, agentSetup: true, "agent-window": true, "piped-code": true}

// Packs are the opt-in rule groups guard.packs can turn on: destructive commands against cloud resources, databases
// and containers. They are off by default because the same programs have harmless uses a project may rely on.
var Packs = []string{"cloud", "containers", "database"}

// LoadRules parses and checks a rule table.
func LoadRules(data []byte) (*Rules, error) {
	var r Rules
	dec := yaml.NewDecoder(strings.NewReader(string(data)))
	dec.KnownFields(true)
	if err := dec.Decode(&r); err != nil {
		return nil, fmt.Errorf("guard rules: %w", err)
	}
	if r.Version != 1 {
		return nil, fmt.Errorf("guard rules: version %d is not supported", r.Version)
	}
	seen := map[string]bool{}
	for _, x := range r.List {
		switch {
		case x.ID == "" || seen[x.ID]:
			return nil, fmt.Errorf("guard rules: rule id %q is empty or repeated", x.ID)
		case x.Category == "":
			return nil, fmt.Errorf("guard rules: %s has no category", x.ID)
		case x.Decision != Allow && x.Decision != Ask && x.Decision != Deny && x.Decision != Network:
			return nil, fmt.Errorf("guard rules: %s has decision %q", x.ID, x.Decision)
		case x.Decision == Deny && x.Reason == "":
			return nil, fmt.Errorf("guard rules: %s denies without a reason", x.ID)
		case x.Match.When != "" && !whens[x.Match.When]:
			return nil, fmt.Errorf("guard rules: %s has unknown check %q", x.ID, x.Match.When)
		case x.Pack != "" && !contains(Packs, x.Pack):
			return nil, fmt.Errorf("guard rules: %s has unknown pack %q", x.ID, x.Pack)
		}
		seen[x.ID] = true
		var err error
		comp := func(ps []string) []*regexp.Regexp {
			var out []*regexp.Regexp
			for _, p := range ps {
				re, e := compilePattern(p)
				if e != nil && err == nil {
					err = fmt.Errorf("guard rules: %s: pattern %q: %w", x.ID, p, e)
				}
				out = append(out, re)
			}
			return out
		}
		x.program, x.any, x.all, x.none = comp(x.Match.Program), comp(x.Match.Any), comp(x.Match.All), comp(x.Match.None)
		x.env, x.fedBy = comp(x.Match.Env), comp(x.Match.FedBy)
		for _, s := range x.Match.Sub {
			x.sub = append(x.sub, comp(strings.Fields(s)))
		}
		for _, c := range x.Match.Code {
			re, e := regexp.Compile(c)
			if e != nil && err == nil {
				err = fmt.Errorf("guard rules: %s: code %q: %w", x.ID, c, e)
			}
			x.code = append(x.code, re)
		}
		if err != nil {
			return nil, err
		}
	}
	return &r, nil
}

// compilePattern turns a glob ("*", "?", "[…]", "{a,b}") or an "re:" expression into an anchored expression.
func compilePattern(p string) (*regexp.Regexp, error) {
	if strings.HasPrefix(p, "re:") {
		return regexp.Compile(p[3:])
	}
	var b strings.Builder
	b.WriteString("^")
	depth := 0
	for i := 0; i < len(p); i++ {
		switch c := p[i]; c {
		case '*':
			b.WriteString(".*")
		case '?':
			b.WriteString(".")
		case '[':
			end := strings.IndexByte(p[i:], ']')
			if end < 0 {
				b.WriteString(`\[`) // a lone "[" is the test command
				continue
			}
			b.WriteString(p[i : i+end+1])
			i += end
		case '{':
			depth++
			b.WriteString("(?:")
		case '}':
			if depth == 0 {
				return nil, fmt.Errorf("unmatched }")
			}
			depth--
			b.WriteString(")")
		case ',':
			if depth > 0 {
				b.WriteString("|")
			} else {
				b.WriteString(",")
			}
		default:
			b.WriteString(regexp.QuoteMeta(string(c)))
		}
	}
	if depth != 0 {
		return nil, fmt.Errorf("unclosed {")
	}
	b.WriteString("$")
	return regexp.Compile(b.String())
}

// matchWord reports whether a word or its last path element matches one of the patterns.
func matchWord(res []*regexp.Regexp, w string) bool {
	base := w
	if i := strings.LastIndexAny(w, `/\`); i >= 0 && i < len(w)-1 {
		base = w[i+1:]
	}
	for _, re := range res {
		if re.MatchString(w) || (base != w && re.MatchString(base)) {
			return true
		}
	}
	return false
}

func anyWord(res []*regexp.Regexp, ws []string) bool {
	for _, w := range ws {
		if matchWord(res, w) {
			return true
		}
	}
	return false
}

// optionWords are the arguments without those that look like options but stand after a "--", where they name files:
// "git clean -f -- -n" is no dry run.
func optionWords(args []string) []string {
	for i, a := range args {
		if a != "--" {
			continue
		}
		out := args[:i:i]
		for _, w := range args[i+1:] {
			if !strings.HasPrefix(w, "-") {
				out = append(out, w)
			}
		}
		return out
	}
	return args
}

// matches reports whether the rule matches a segment; checks computes the named checks.
func (x *Rule) matches(s Segment, checks func(name string, s Segment) bool) bool {
	m := x.Match
	if len(m.Dialect) > 0 && !contains(m.Dialect, string(s.Dialect)) {
		return false
	}
	if len(x.program) > 0 && !matchProgram(x.program, s.Program) {
		return false
	}
	if len(x.env) > 0 && !anyWord(x.env, s.Env) {
		return false
	}
	if len(x.program) == 0 && len(x.env) == 0 && m.When == "" {
		return false
	}
	pos := s.Positional()
	if m.MinPos > 0 && len(pos) < m.MinPos || m.MaxPos > 0 && len(pos) > m.MaxPos {
		return false
	}
	if len(x.sub) > 0 {
		ok := false
		for _, words := range x.sub {
			if len(pos) >= len(words) {
				hit := true
				for i, re := range words {
					if !re.MatchString(pos[i]) {
						hit = false
						break
					}
				}
				if hit {
					ok = true
					break
				}
			}
		}
		if !ok {
			return false
		}
	}
	if len(x.any) > 0 && !anyWord(x.any, s.Args) {
		return false
	}
	for _, re := range x.all {
		if !anyWord([]*regexp.Regexp{re}, s.Args) {
			return false
		}
	}
	if len(x.none) > 0 && anyWord(x.none, optionWords(s.Args)) {
		return false
	}
	if len(x.fedBy) > 0 && !anyWord(x.fedBy, s.FedBy) {
		return false
	}
	if len(x.code) > 0 {
		hit := false
		for _, re := range x.code {
			if s.Code != "" && re.MatchString(s.Code) {
				hit = true
				break
			}
		}
		if !hit {
			return false
		}
	}
	if m.When != "" && (checks == nil || !checks(m.When, s)) {
		return false
	}
	return true
}

func matchProgram(res []*regexp.Regexp, p string) bool {
	for _, re := range res {
		if re.MatchString(p) {
			return true
		}
	}
	return false
}

func contains(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

func (x *Rule) hasTag(t string) bool { return contains(x.Tags, t) }
