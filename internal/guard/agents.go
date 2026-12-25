package guard

import (
	"strings"
)

// agentTool is how one agent tool's command line starts, continues or serves a session.
type agentTool struct {
	resume  string // options that continue a session
	serves  string // subcommands that open the tool's sessions to other programs
	resumes string // subcommands that continue a session
	setup   string // subcommands that change the person's installation or settings
	reads   string // subcommands (or pairs, "mcp list") that only print
	value   string // options that take the next word as their value
	only    string // subcommands that make the program the agent tool, for a name other programs share; "": any
}

var agentTools = map[string]agentTool{
	"opencode": {
		resume: "-s --session -c --continue --attach --server --fork",
		serves: "api service pair serve attach acp web",
		setup:  "plugin mcp upgrade uninstall machine auth reload agent github import",
		reads:  "models stats debug export help version completion db|path auth|list auth|ls mcp|list mcp|ls session|list session|ls agent|list plugin|list",
		value:  "-m --model --agent --format --title --variant --port --hostname --log-level -f --file --dir --command --prompt -p -u -P --password --username",
	},
	"claude": {
		resume: "-c --continue -r --resume --teleport --from-pr", resumes: "attach", serves: "remote-control",
		setup: "mcp plugin plugins config update upgrade install migrate-installer setup-token auth",
		reads: "doctor help mcp|list mcp|get plugin|list plugins|list config|list config|get auth|status agents|list",
		value: "--model --fallback-model --output-format --input-format --system-prompt --append-system-prompt --allowedTools --allowed-tools " +
			"--disallowedTools --disallowed-tools --mcp-config --permission-mode --permission-prompt-tool --add-dir --settings --setting-sources " +
			"--agents --agent --session-id --max-turns --max-budget-usd --json-schema --plugin-dir --betas --effort -n --name",
	},
	"codex": {
		resume: "--last", resumes: "resume fork apply cloud", serves: "app-server mcp-server remote-control exec-server",
		setup: "mcp login logout update upgrade plugin features",
		reads: "help completion doctor mcp|list mcp|get login|status features|list",
		value: "-c --config -m --model -p --profile -C --cd -s --sandbox -a --ask-for-approval -i --image -o --output-last-message --color --output-schema --add-dir --local-provider --enable --disable",
	},
	"gemini": {resume: "-r --resume --session-id", setup: "mcp extensions extension skills hooks update", reads: "help mcp|list extensions|list skills|list",
		value: "-m --model --approval-mode --policy --allowed-mcp-server-names --allowed-tools -e --extensions -o --output-format --include-directories -i --prompt-interactive -p --prompt"},
	"qwen": {resume: "-r --resume --continue --session-id", setup: "mcp extensions auth", reads: "help mcp|list extensions|list",
		value: "-m --model --approval-mode -o --output-format --include-directories -i --prompt-interactive -p --prompt"},
	"cursor-agent": {resume: "--resume --continue", resumes: "resume", serves: "worker acp", setup: "login logout update upgrade mcp install-shell-integration",
		reads: "help status whoami models about ls mcp|list mcp|list-tools", value: "--model -m --output-format --api-key -H --header --workspace --mode --sandbox"},
	"copilot": {resume: "--resume --continue --session-id --connect", serves: "acp", setup: "login logout update plugin mcp", reads: "help version mcp|list plugin|list",
		value: "--model --agent --add-dir --allow-tool --deny-tool --log-level --log-dir --additional-mcp-config -p --prompt -i --interactive --output-format --config-dir"},
	"aider": {resume: "--restore-chat-history", value: "--model --message -m --message-file -f --file --read --edit-format --config --env-file"},
	"amp": {resume: "--continue", resumes: "threads thread t", serves: "acp", setup: "login logout mcp update permissions skill",
		reads: "help version usage mcp|list threads|list", value: "-m --mode --model -l --label"},
	"goose": {resume: "-r --resume --session-id", resumes: "", serves: "acp web mcp serve server", setup: "configure update recipe schedule",
		reads: "help info version session|list", only: "run session web project projects recipe schedule configure acp mcp info serve server",
		value: "-i --instructions -t --text -n --name --recipe --params --provider --model --system --max-turns"},
	"crush": {resume: "-s --session -C --continue", serves: "server", setup: "login update-providers", reads: "help models projects logs dirs schema stats session|list",
		value: "-c --cwd -D --data-dir -m --model --small-model -H --host"},
	"cline":    {resume: "--continue -T --taskId", serves: "--acp", setup: "auth config update mcp", reads: "help version history", value: "-m --model -c --cwd -t --timeout -P --provider"},
	"kiro-cli": {resume: "-r --resume --resume-id --resume-picker", serves: "acp", setup: "login logout update mcp settings integrations agent", reads: "help version whoami doctor diagnostic mcp|list", value: "--agent --model --trust-tools"},
	"kiro":     {resume: "-r --resume", only: "chat", value: "--agent --model"},
	"droid":    {resume: "-s --session-id --resume", serves: "daemon", setup: "mcp plugin update", reads: "help mcp|list", value: "-m --model -o --output-format -r --reasoning-effort --auto -f --file --cwd --enabled-tools --disabled-tools"},
	"auggie":   {resume: "-c --continue -r --resume", resumes: "session", serves: "--acp --mcp", setup: "login logout mcp upgrade", reads: "help version token mcp|list session|list", value: "-m --model -i --instruction -if --instruction-file -w --workspace-root --rules"},
}

// agentAliases are other names the same tools are started by, their npm packages among them.
var agentAliases = map[string]string{"claude-code": "claude", "opencode-ai": "opencode", "opencode2": "opencode", "gemini-cli": "gemini", "qwen-code": "qwen",
	"aider-chat": "aider", "goose-cli": "goose", "kiro-cli-chat": "kiro-cli", "copilot-cli": "copilot", "claude-local": "claude"}

// agentToolName returns the agent tool a program name stands for, or "".
func agentToolName(prog string) string {
	if i := strings.IndexByte(prog, '@'); i > 0 {
		prog = prog[:i] // npx opencode-ai@latest
	}
	prog = strings.TrimSuffix(strings.TrimSuffix(prog, ".js"), ".mjs")
	if a := agentAliases[prog]; a != "" {
		prog = a
	}
	if _, ok := agentTools[prog]; ok {
		return prog
	}
	return ""
}

// What a command line does with an agent tool.
const (
	agentNone     = ""
	agentDecision = "agent-decision" // it hands text to an agent session or a window that decides something
	agentService  = "agent-service"  // it opens or talks to the tool's own service
	agentResume   = "agent-resume"   // it continues a session
	agentRun      = "agent-run"      // it starts another session
	agentSetup    = "agent-setup"    // it changes the person's installation
)

// chatDecision matches text that decides something when it reaches an agent tool as the person's message: an approval,
// or one of AgentReady's own chat commands. "/agentready-plan" and the other skills decide nothing.
var chatDecision = newPattern(`(?i)(?:^|[^a-z0-9_])(?:approve|deny)\s+AR-(?:APR|RQ)-[0-9]|(?:^|[^a-z0-9_])agentready[-:](?:lazy|approve|deny|answer|checkpoint|resolve|waive|hint|trust|accept|pin)\b`)

// decides reports whether a text reads as the person's decision.
func decides(t string) bool {
	l := strings.ToLower(t)
	return (strings.Contains(l, "ar-apr-") || strings.Contains(l, "ar-rq-") || strings.Contains(l, engineName)) && chatDecision.MatchString(t)
}

// typists type into another program's window, where the text counts as the person's.
var typists = set("tmux", "screen", "zellij", "xdotool", "ydotool", "wtype", "dotool", "osascript", "expect", "kitty", "wezterm", "curl", "wget", "http", "httpie",
	"xh", "nc", "ncat", "socat", "websocat", "wscat", "invoke-restmethod", "invoke-webrequest", "ssh", "script", "unbuffer", "dtach")

// codeTypes matches inline code that can hand text to another program or its service.
var codeTypes = newPattern(`(?i)\b(pty|tmux|screen|opencode|claude|codex|gemini|copilot|cursor|requests|urllib\w*|http\w*|fetch|socket|subprocess|spawn\w*|exec\w*|system|popen|keystroke|TIOCSTI|pexpect)\b`)

// agentUse classifies what a command does with an agent tool.
func agentUse(s Segment) string {
	text := func(words ...[]string) string {
		var b strings.Builder
		for _, ws := range words {
			for _, w := range ws {
				b.WriteString(w)
				b.WriteByte(' ')
			}
			b.WriteByte('\n')
		}
		if fed, ok := fedText(&s); ok {
			b.WriteString(fed)
		}
		return b.String()
	}
	name := agentToolName(s.Program)
	args := s.argv
	if args == nil {
		args = s.Args
	}
	if s.Program == "cursor" && len(args) > 0 && args[0] == "agent" {
		name, args = "cursor-agent", args[1:]
	}
	if s.Program == "gh" && len(args) > 0 && args[0] == "copilot" {
		name, args = "copilot", args[1:]
	}
	if name == "" {
		if (typists[s.Program] || strings.Contains(s.Program, "sendkeys")) && decides(text(s.argv, s.Values, s.blocks)) {
			return agentDecision
		}
		if s.Code != "" && decides(s.Code) && codeTypes.MatchString(s.Code) {
			return agentDecision
		}
		return agentNone
	}
	t := agentTools[name]
	list := func(l string) []string { return strings.Fields(l) }
	value := set(list(t.value)...)
	var pos, flags []string
	for i := 0; i < len(args); i++ {
		w := args[i]
		if w == "--" {
			pos = append(pos, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(w, "-") || w == "-" {
			pos = append(pos, w)
			continue
		}
		f, _, has := strings.Cut(w, "=")
		flags = append(flags, f)
		if !has && value[f] {
			i++
		}
	}
	first, second := "", ""
	if len(pos) > 0 {
		first = pos[0]
	}
	if len(pos) > 1 {
		second = pos[1]
	}
	if t.only != "" && !contains(list(t.only), first) {
		return agentNone // another program of that name
	}
	if name == "copilot" && contains([]string{"app", "env", "svc", "job", "task", "pipeline", "deploy", "secret", "storage"}, first) {
		return agentNone // AWS Copilot
	}
	if decides(text(args)) {
		return agentDecision
	}
	if contains(flags, "--help") || contains(flags, "--version") {
		return agentNone
	}
	if contains(list(t.serves), first) {
		return agentService
	}
	for _, f := range flags {
		if contains(list(t.serves), f) {
			return agentService
		}
	}
	for _, f := range flags {
		if f == "-h" || f == "-v" && name != "goose" || f == "-V" {
			return agentNone
		}
	}
	reads := list(t.reads)
	if contains(reads, first+"|"+second) || contains(reads, first) && first != "" {
		return agentNone
	}
	if contains(list(t.setup), first) || name == "opencode" && first == "session" {
		return agentSetup
	}
	for _, f := range flags {
		if contains(list(t.resume), f) {
			return agentResume
		}
		// An option with its value attached: "-sses_1".
		if len(f) > 2 && f[1] != '-' && contains(list(t.resume), f[:2]) && !value[f[:2]] && name == "opencode" {
			return agentResume
		}
	}
	if contains(list(t.resumes), first) || first == "exec" && (second == "resume" || second == "fork") || name == "goose" && second == "resume" {
		return agentResume
	}
	return agentRun
}

// agentFolder returns the folder an agent tool is told to work in, or "".
func agentFolder(s Segment) string {
	name := agentToolName(s.Program)
	if s.Program == "cursor" {
		name = "cursor-agent"
	}
	names := map[string][]string{"opencode": {"--dir"}, "codex": {"-C", "--cd"}, "cursor-agent": {"--workspace"}, "crush": {"-c", "--cwd"}, "cline": {"-c", "--cwd"},
		"droid": {"--cwd"}, "auggie": {"-w", "--workspace-root"}}[name]
	for i, a := range s.argv {
		for _, n := range names {
			if a == n && i+1 < len(s.argv) {
				return s.argv[i+1]
			}
			if v, ok := strings.CutPrefix(a, n+"="); ok {
				return v
			}
		}
	}
	return ""
}
