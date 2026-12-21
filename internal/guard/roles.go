package guard

import "strings"

// Command classes of the role matrix (column "Who").
const (
	classRead    = "read"    // any role
	classAny     = "any"     // implementer and reviewer; the explorer only for session, stop and help
	classCheck   = "check"   // verify, run, evidence: implementer and reviewer
	classReview  = "review"  // the review itself: reviewer only
	classFile    = "file"    // filing a request or a memory note: implementer and reviewer
	classHuman   = "human"   // the human channel: no agent
	classWork    = "work"    // everything else: implementer only
	classSession = "session" // session start/end, stop, help: every role
)

var readSubs = map[string]bool{"get": true, "validate": true, "explain": true, "score": true, "check": true, "list": true,
	"show": true, "diff": true, "status": true, "search": true, "lint": true, "stats": true, "candidates": true,
	"verify": true, "scan": true}

// engineClass classifies an agentready command by its positional words and flags.
func engineClass(s Segment) string {
	pos := s.Positional()
	if len(pos) == 0 {
		return classSession // bare "agentready" or --help
	}
	cmd, sub := pos[0], ""
	if len(pos) > 1 {
		sub = pos[1]
	}
	has := func(f string) bool { return contains(s.Args, f) }
	switch cmd {
	case "approve", "deny", "resolve", "uninstall", "key", "hook":
		return classHuman
	case "version", "detect", "status", "context", "next", "lint", "trace", "impact", "explain":
		return classRead
	case "help":
		return classSession
	case "stop":
		if has("--clear") {
			return classHuman
		}
		return classSession
	case "session":
		if readSubs[sub] {
			return classRead
		}
		return classSession
	case "doctor", "resume":
		if has("--fix") {
			return classAny
		}
		if cmd == "resume" && !has("--check") {
			return classAny
		}
		return classRead
	case "run", "verify", "evidence":
		if cmd == "evidence" && sub == "list" {
			return classRead
		}
		return classCheck
	case "review":
		switch sub {
		case "start", "finding", "checklist", "submit":
			return classReview
		case "request":
			return classWork
		}
		return classRead
	case "finding":
		if sub == "resolve" {
			return classWork
		}
		return classRead
	case "request":
		switch {
		case sub == "run":
			return classWork
		case readSubs[sub]:
			return classRead
		}
		return classFile
	case "memory":
		switch {
		case sub == "note":
			return classFile
		case readSubs[sub]:
			return classRead
		}
		return classWork
	case "question":
		if sub == "answer" {
			return classAny
		}
	case "adapter":
		if sub == "remove" {
			return classHuman
		}
		if readSubs[sub] {
			return classRead
		}
		return classAny
	case "vault":
		if sub == "import" {
			return classHuman
		}
		return classRead
	case "hooks":
		if has("--replace") {
			return classHuman
		}
		if readSubs[sub] {
			return classRead
		}
		return classAny
	case "init", "kit", "env", "log", "report", "secrets", "config":
		if readSubs[sub] || cmd == "log" || cmd == "report" || cmd == "env" {
			return classRead
		}
		return classAny
	}
	if readSubs[sub] {
		return classRead
	}
	return classWork
}

// engineRole applies the role matrix to an agentready command; ok is false with the denial when the role may not
// run it. An unknown role (the tool does not attest the agent and no session role is known) is left to the engine,
// which checks the session's role itself.
func engineRole(role string, s Segment) (Decision, bool) {
	class := engineClass(s)
	if class == classHuman {
		return Decision{}, true // the self-protection rules deny these with their own reason
	}
	if role == "" {
		return Decision{}, true
	}
	allowed := map[string][]string{
		Implementer: {classRead, classAny, classCheck, classFile, classWork, classSession},
		Reviewer:    {classRead, classAny, classCheck, classReview, classFile, classSession},
		Explorer:    {classRead, classSession},
	}[role]
	if contains(allowed, class) {
		return Decision{}, true
	}
	cmd := "agentready " + strings.Join(firstN(s.Positional(), 2), " ")
	d := roleDenial(role, "run '"+cmd+"'")
	d.Segment = s.Text
	switch class {
	case classReview:
		d.Alternative = "only the reviewer agent runs the review; start it as the reviewer role"
	case classWork:
		d.Alternative = "only the implementer changes the work; report what you found"
	}
	return d, false
}

func firstN(xs []string, n int) []string {
	if len(xs) > n {
		return xs[:n]
	}
	return xs
}
