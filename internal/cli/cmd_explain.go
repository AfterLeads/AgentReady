package cli

import (
	"strings"

	"github.com/afterleads/agentready/internal/core"
)

func init() {
	Register(
		&Command{Path: "explain", Args: "<code>", Summary: "Show what a message means, why it appears and how to fix it",
			Help: "Every refusal and warning carries a stable code such as AR-E0950. explain prints that message's text " +
				"with its {placeholders}, the reason it appears, what to do and the exit code it gives. The prefix and " +
				"case may be left out: 0950, e0950 and AR-E0950 are the same code. With AGENTREADY_LANG=ar it prints the " +
				"Arabic text; --json carries both.",
			Examples: []string{"agentready explain AR-E0950", "agentready explain 0954 --json"},
			Who:      WhoAny,
			Run:      runExplain},
	)
}

// Explanation is one catalog entry as explain shows it.
type Explanation struct {
	Code     string `json:"code"`
	Category string `json:"category"`
	Exit     int    `json:"exit"`
	What     string `json:"what"`
	Why      string `json:"why"`
	Do       string `json:"do"`
	Arabic   *Texts `json:"ar,omitempty"`
}

// Texts are the three texts of a message in another language.
type Texts struct {
	What string `json:"what"`
	Why  string `json:"why"`
	Do   string `json:"do"`
}

func runExplain(c *Ctx) (any, error) {
	arg, err := c.Arg(0, "<code>")
	if err != nil {
		return nil, err
	}
	if len(c.Args) > 1 {
		return nil, core.M("AR-E0004", "{arg}", c.Args[1], "{cmd}", "explain")
	}
	code, m, ok := lookupCode(arg)
	if !ok {
		if rule, cmd, ok := checkRule(arg); ok {
			c.Printf("%s · a rule of the checks, reported by '%s'\n", rule, cmd)
			c.Printf("what: a finding of a check, not a refusal; the report line that carries it says what is wrong, where, and what to change\n")
			c.Printf("do:   run '%s' again to see the line with its file and line number; %s\n", cmd, checkRuleDo[cmd])
			return map[string]string{"code": rule, "kind": "check rule", "reported_by": cmd}, nil
		}
		return nil, core.M("AR-E0005", "{value}", arg, "{name}", "<code>", "{reason}", "no message has this code",
			"{allowed}", "a code from docs/reference/messages.md, such as AR-E0950")
	}
	x := Explanation{Code: code, Category: string(m.Category), Exit: m.Category.ExitCode(), What: m.What, Why: m.Why, Do: m.Do}
	if ar, ok := core.Translation("ar", code); ok {
		x.Arabic = &Texts{What: ar.What, Why: ar.Why, Do: ar.Do}
	}
	c.Printf("%s · %s (exit %d)\n", x.Code, x.Category, x.Exit)
	if messageLang(c.getenv(LangEnv)) == "ar" && x.Arabic != nil {
		c.Printf("ما حدث: %s\nالسبب: %s\nالحل: %s\n", x.Arabic.What, x.Arabic.Why, x.Arabic.Do)
		return x, nil
	}
	c.Printf("what: %s\n", x.What)
	c.Printf("why:  %s\n", x.Why)
	c.Printf("do:   %s\n", x.Do)
	return x, nil
}

// checkRules maps the prefix of a check rule (CNS-11, PLC-08 …) to the command whose report carries it.
var checkRules = map[string]string{
	"ADR": "agentready lint", "ASM": "agentready lint", "FEA": "agentready lint", "FMT": "agentready lint",
	"INV": "agentready lint", "ITM": "agentready lint", "NFR": "agentready lint", "PRM": "agentready lint",
	"REG": "agentready lint", "REQ": "agentready lint", "RSK": "agentready lint", "SPC": "agentready lint",
	"TSK": "agentready lint", "PLN": "agentready lint", "CNS": "agentready spec check", "SYN": "agentready spec check",
	"CMP": "agentready spec score", "PLC": "agentready plan check", "GRF": "agentready plan check",
	"TRC": "agentready trace", "DRF": "agentready trace",
	"MEM": "agentready memory lint", "KIT": "agentready kit lint", "SEC": "agentready secrets scan",
}

// checkRuleDo says what to do about the findings of each command that reports check rules.
var checkRuleDo = map[string]string{
	"agentready lint":         "fix every error before a plan is proposed",
	"agentready spec check":   "fix every error before a plan is proposed",
	"agentready spec score":   "each rule costs points; the plan needs planning.min_completeness to be proposed",
	"agentready plan check":   "fix every error before a plan is proposed",
	"agentready trace":        "close every gap before a plan is proposed; drift is reported, never a failure",
	"agentready memory lint":  "fix each entry, or replace it with 'agentready memory supersede'",
	"agentready kit lint":     "run 'agentready kit export' to restore the engine's kit",
	"agentready secrets scan": "remove the credential, rotate it, and keep it out of the vault and the commits",
}

// checkRule recognises the code of a check rule, which the message catalog does not hold.
func checkRule(arg string) (string, string, bool) {
	s := strings.ToUpper(strings.TrimSpace(arg))
	prefix, rest, ok := strings.Cut(s, "-")
	if !ok || rest == "" {
		return "", "", false
	}
	cmd, known := checkRules[prefix]
	return s, cmd, known
}

// lookupCode finds a catalog entry from a code written with or without its prefix, in any case.
func lookupCode(arg string) (string, core.Msg, bool) {
	s := strings.ToUpper(strings.TrimSpace(arg))
	s = strings.TrimPrefix(s, "AR-")
	var tries []string
	switch {
	case strings.HasPrefix(s, "E"), strings.HasPrefix(s, "W"):
		tries = []string{"AR-" + s}
	default:
		tries = []string{"AR-E" + s, "AR-W" + s}
	}
	cat := core.Catalog()
	for _, code := range tries {
		if m, ok := cat[code]; ok {
			return code, m, true
		}
	}
	return "", core.Msg{}, false
}
