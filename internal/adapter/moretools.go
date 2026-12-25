package adapter

import (
	"strconv"
	"strings"

	"github.com/afterleads/agentready/internal/chatcmd"
)

// The adapters of Gemini CLI, GitHub Copilot, Cline and Windsurf. Their hook formats were checked against each
// tool's documentation in December 2026; a tool without hooks gets its rules file, and its skills as files to read.
const (
	ToolGemini   = "gemini"
	ToolCopilot  = "copilot"
	ToolCline    = "cline"
	ToolWindsurf = "windsurf"
)

// skillsNote tells a tool without native skills where the skill files are.
const skillsNote = "The skills are the files `.agents/skills/<name>/SKILL.md`; read the one a step names and follow it.\n"

// rulesWithSkills is the rules text plus the note on where the skills are.
func rulesWithSkills(in Input) []byte {
	return append(ClaudeRules(in), "\n"+skillsNote...)
}

// geminiHookEvents are the Gemini CLI hooks the adapter wires, with the normalised event, the tool matcher and the
// timeout in milliseconds. AfterAgent with a "deny" makes Gemini carry on with the reason, which is how the stop gates
// send their failures back.
var geminiHookEvents = []struct {
	native, event, matcher string
	timeoutMS              int
}{
	{"SessionStart", "session-start", "", 30000},
	{"BeforeAgent", "user-prompt", "", 30000},
	{"BeforeTool", "pre-tool", ".*", 30000},
	{"AfterTool", "post-tool", ".*", 30000},
	{"AfterAgent", "stop", "", 600000},
	{"PreCompress", "pre-compact", "", 30000},
	{"SessionEnd", "session-end", "", 30000},
}

// GeminiSettings is the part of .gemini/settings.json the adapter owns: its hooks.
func GeminiSettings(in Input) []byte {
	hooks := &node{kind: 'o'}
	for _, h := range geminiHookEvents {
		cmd := &node{kind: 'o'}
		cmd.set("type", jsonString("command"))
		cmd.set("name", jsonString("agentready"))
		cmd.set("command", jsonString(HookCommand(in.Engine, ToolGemini, h.event, h.event == "pre-tool")))
		cmd.set("timeout", &node{kind: 's', raw: []byte(strconv.Itoa(h.timeoutMS))})
		group := &node{kind: 'o'}
		if h.matcher != "" {
			group.set("matcher", jsonString(h.matcher))
		}
		group.set("hooks", &node{kind: 'a', arr: []*node{cmd}})
		hooks.set(h.native, &node{kind: 'a', arr: []*node{group}})
	}
	root := &node{kind: 'o'}
	root.set("hooks", hooks)
	return root.bytes()
}

// copilotHookEvents are the GitHub Copilot hooks the adapter wires (coding agent and Copilot CLI).
var copilotHookEvents = []struct{ native, event string }{
	{"sessionStart", "session-start"},
	{"userPromptSubmitted", "user-prompt"},
	{"preToolUse", "pre-tool"},
	{"postToolUse", "post-tool"},
	{"sessionEnd", "session-end"},
}

// copilotDeny is what a Copilot pre-tool hook prints when the engine cannot be started at all.
const copilotDeny = `{"permissionDecision":"deny","permissionDecisionReason":"AgentReady: the hook could not run, so the call is denied; run agentready doctor"}`

// CopilotHooks is .github/hooks/agentready.json: each hook in a bash and a PowerShell form, so it runs on every
// platform. A pre-tool hook that cannot start the engine at all prints a denial; when the engine runs, its own
// answer and exit code stand.
func CopilotHooks(in Input) []byte {
	engine := quotedEngine(in.Engine)
	hooks := &node{kind: 'o'}
	for _, h := range copilotHookEvents {
		args := " hook agent --tool " + ToolCopilot + " --event " + h.event
		bash, ps := engine+args, "& "+engine+args
		if h.event == "pre-tool" {
			bash = notStarted(bash, copilotDeny)
			ps = "try { " + ps + " } catch { '" + copilotDeny + "'; exit 2 }; exit $LASTEXITCODE"
		}
		cmd := &node{kind: 'o'}
		cmd.set("type", jsonString("command"))
		cmd.set("bash", jsonString(bash))
		cmd.set("powershell", jsonString(ps))
		cmd.set("timeoutSec", &node{kind: 's', raw: []byte("30")})
		hooks.set(h.native, &node{kind: 'a', arr: []*node{cmd}})
	}
	root := &node{kind: 'o'}
	root.set("version", &node{kind: 's', raw: []byte("1")})
	root.set("hooks", hooks)
	return root.bytes()
}

// notStarted runs a POSIX command and, when the shell could not start it (exit code 126 or 127), prints the
// fallback answer and exits 2.
func notStarted(cmd, fallback string) string {
	return cmd + "; s=$?; if [ $s -ge 126 ]; then echo '" + fallback + "'; exit 2; fi; exit $s"
}

// CopilotInstructions is .github/instructions/agentready.instructions.md, which Copilot applies to every file. A
// file of its own leaves the project's copilot-instructions.md alone.
func CopilotInstructions(in Input) []byte {
	return append([]byte("---\napplyTo: \"**\"\n---\n"), ClaudeRules(in)...)
}

// clineHooks are Cline's hook scripts, named after its events; Cline runs them on macOS and Linux.
var clineHooks = []struct{ native, event string }{
	{"TaskStart", "session-start"},
	{"TaskResume", "session-start"},
	{"UserPromptSubmit", "user-prompt"},
	{"PreToolUse", "pre-tool"},
	{"PostToolUse", "post-tool"},
}

// ClineHook is one hook script. Cline reads a JSON answer from every hook; when the engine cannot be started at
// all, a pre-tool hook cancels the call and the others let the task go on.
func ClineHook(in Input, event string) []byte {
	fallback := `{"cancel":false}`
	if event == "pre-tool" {
		fallback = `{"cancel":true,"errorMessage":"AgentReady: the hook could not run, so the call is cancelled; run agentready doctor"}`
	}
	return []byte("#!/bin/sh\n# written by AgentReady; 'agentready adapter remove cline' takes it out\n# " + fileLicence + "\n" +
		notStarted(quotedEngine(in.Engine)+" hook agent --tool "+ToolCline+" --event "+event, fallback) + "\n")
}

// quotedEngine is the engine's path in double quotes, with forward slashes.
func quotedEngine(engine string) string {
	return strconv.Quote(strings.ReplaceAll(engine, `\`, "/"))
}

// WindsurfRules is the always-on Windsurf rule.
func WindsurfRules(in Input) []byte {
	return append([]byte("---\ntrigger: always_on\n---\n\n"), rulesWithSkills(in)...)
}

func init() {
	Register(&Tool{Name: ToolGemini, Summary: "Gemini CLI (GEMINI.md block, skills in .agents/skills, hooks in .gemini/settings.json)",
		Matrix: []string{"active", "active", "`GEMINI.md`", "native", "separate session", "hook", "—", "deny only", "yes", "hook", "hooks"},
		Files: func(in Input) ([]File, error) {
			files, err := SkillFiles(in, ".agents/skills")
			if err != nil {
				return nil, err
			}
			for _, c := range chatcmd.Commands {
				files = append(files, File{Path: ".gemini/commands/" + c.Full() + ".toml", Data: geminiChatCommand(c), Mode: ModeWhole})
			}
			return append(files,
				File{Path: "GEMINI.md", Data: []byte(PointerLines(in.VaultDir)), Mode: ModeBlock},
				File{Path: ".gemini/settings.json", Data: GeminiSettings(in), Mode: ModeJSON}), nil
		}})
	Register(&Tool{Name: ToolCopilot, Summary: "GitHub Copilot (instructions, skills and hooks under .github/)",
		Matrix: []string{"active", "active", "instructions file", "native", "separate session", "hook", "—", "yes", "typed as a message, the agent passes the answer on", "instructions file", "hooks"},
		Files: func(in Input) ([]File, error) {
			files, err := SkillFiles(in, ".github/skills")
			if err != nil {
				return nil, err
			}
			return append(files,
				File{Path: ".github/instructions/agentready.instructions.md", Data: CopilotInstructions(in), Mode: ModeWhole},
				File{Path: ".github/hooks/agentready.json", Data: CopilotHooks(in), Mode: ModeWhole}), nil
		}})
	Register(&Tool{Name: ToolCline, Summary: "Cline (rule and hook scripts in .clinerules/, skills in .agents/skills)",
		Matrix: []string{"active", "active", "rules file", "file read", "separate session", "hook (macOS, Linux)", "—", "deny only (macOS, Linux)", "typed as a message (macOS, Linux)", "hook (macOS, Linux)", "hooks (macOS, Linux)"},
		Files: func(in Input) ([]File, error) {
			files, err := SkillFiles(in, ".agents/skills")
			if err != nil {
				return nil, err
			}
			files = append(files, File{Path: ".clinerules/agentready.md", Data: rulesWithSkills(in), Mode: ModeWhole})
			for _, h := range clineHooks {
				files = append(files, File{Path: ".clinerules/hooks/" + h.native, Data: ClineHook(in, h.event), Mode: ModeWhole, Exec: true})
			}
			return files, nil
		}})
	Register(&Tool{Name: ToolWindsurf, Summary: "Windsurf (always-on rule in .windsurf/rules, skills in .agents/skills)",
		Matrix: []string{"active", "active", "rules file", "file read", "separate session", "—", "—", "—", "—", "first command", "—"},
		Files: func(in Input) ([]File, error) {
			files, err := SkillFiles(in, ".agents/skills")
			if err != nil {
				return nil, err
			}
			return append(files, File{Path: ".windsurf/rules/agentready.md", Data: WindsurfRules(in), Mode: ModeWhole}), nil
		}})
}
