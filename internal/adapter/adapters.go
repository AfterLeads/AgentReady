package adapter

import (
	"bytes"
	"io/fs"
	"path"
	"sort"
	"strings"

	"github.com/afterleads/agentready/internal/guard"
)

// Adapter file modes.
const (
	ModeWhole = "whole" // a file the adapter owns entirely
	ModeBlock = "block" // a marker block inside a file of the user's
)

// The markers that delimit managed content inside a shared file.
const (
	BeginMarker = "<!-- agentready:begin v1 -->"
	EndMarker   = "<!-- agentready:end -->"
)

// File is one file an adapter writes: a project-relative path (forward slashes), its content and its mode. For a
// block, Data is the block's inner text.
type File struct {
	Path string
	Data []byte
	Mode string
	// Alt is where the file goes instead when Path is tracked by git (the engine changes no tracked file).
	Alt string
	// AltData, when set, renders the content for Alt from the tracked file at Path, which the tool reads beneath it, and
	// from what the user's own file at Alt says.
	AltData func(path, alt []byte) []byte
	// Exec marks a script the tool runs itself (Cline's hooks): it is written executable.
	Exec bool
}

// Input is what an adapter renders from.
type Input struct {
	Kit      fs.FS     // the canonical kit (assets)
	Tree     []Command // the engine's command tree
	VaultDir string    // the vault directory relative to the project (".agentready")
	Engine   string    // the engine's absolute path, as hooks call it
	Home     string    // the user folder with the approval key, which the OpenCode plugin pins
	// AgentsMD is true when the pointer block goes into AGENTS.md (privacy.agents_md, decided by the engine).
	AgentsMD bool
	// Rules is the guard's rule table, from which tool permission rules are generated.
	Rules *guard.Rules
	// Roles are the project settings that change rendered agent roles (review.model).
	Roles RoleOptions
	// Constitution is the enforced rule set, one Markdown list line per rule.
	Constitution []string
	// Options are the tool's optional parts the user turned on (adapter install --with), from Tool.Options.
	Options []string
	// PluginFormat is the OpenCode major version the plugin is written for ("1" or "2"), set by the engine only when
	// the plugin's self-test passed; empty leaves the plugin out.
	PluginFormat string
	// OpenCodeMajor is the OpenCode major version opencode.json is written for ("1" or "2"); empty means 2. Version 1
	// does not start with the permission rules of version 2.
	OpenCodeMajor string
}

// With reports whether an optional part is turned on.
func (in Input) With(option string) bool {
	for _, o := range in.Options {
		if o == option {
			return true
		}
	}
	return false
}

// Tool is one agent tool's adapter.
type Tool struct {
	Name    string
	Summary string
	// Matrix is this tool's column of the degradation matrix, in the order of MatrixRows.
	Matrix []string
	Files  func(in Input) ([]File, error)
	// Options are the optional parts a user can turn on with adapter install --with, each with what it adds.
	Options map[string]string
	// ChatOption is the optional part the chat commands need, "" when the adapter always has them. ChatRow says how they
	// work in the tool.
	ChatOption string
}

// ChatRow is this tool's cell of the matrix for the chat commands; "—" when it has none.
func (t *Tool) ChatRow() string {
	for i, row := range MatrixRows {
		if strings.HasPrefix(row, "Chat commands") && i < len(t.Matrix) {
			return t.Matrix[i]
		}
	}
	return "—"
}

var tools = map[string]*Tool{}

// Register adds a tool's adapter.
func Register(t *Tool) { tools[t.Name] = t }

// LookupTool returns a tool's adapter.
func LookupTool(name string) (*Tool, bool) {
	t, ok := tools[name]
	return t, ok
}

// ToolNames lists the tools with an adapter, sorted.
func ToolNames() []string {
	out := make([]string, 0, len(tools))
	for n := range tools {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// MatrixRows are the protections of the degradation matrix.
var MatrixRows = []string{
	"Engine gates (start, done, review, approval, merge)",
	"Git hooks",
	"Always-on pointer",
	"Skills and slash entry points",
	"Reviewer as separate agent",
	"Guard on tool calls",
	"Agent identity attested to the guard",
	"Prompt-hook approval",
	"Chat commands such as /agentready-lazy",
	"Session-start orientation",
	"Automatic checkpoints and command observation",
}

// PointerLines are the three lines of the pointer block.
func PointerLines(vaultDir string) string {
	return "This project uses AgentReady. Before any work, read `" + vaultDir + "/AGENTREADY.md` and follow it.\n" +
		"Use the AgentReady skills (`agentready-context`, `-plan`, `-start`, `-resume`, `-review`) and the `agentready` commands they name.\n" +
		"Never bypass the engine: no direct edits to the vault, no `--no-verify`, no force push, no deleting history.\n"
}

// SkillFiles maps the kit's skills to a tool's skills folder (for example ".agents/skills").
func SkillFiles(in Input, dir string) ([]File, error) {
	all, err := Files(in.Kit, in.Tree, in.VaultDir)
	if err != nil {
		return nil, err
	}
	var out []File
	for _, p := range SortedPaths(all) {
		if strings.HasPrefix(p, "skills/") && path.Base(p) != path.Base(IndexPath) {
			out = append(out, File{Path: dir + "/" + strings.TrimPrefix(p, "skills/"), Data: all[p], Mode: ModeWhole})
		}
	}
	return out, nil
}

func init() {
	Register(&Tool{Name: "generic", Summary: "any tool that reads AGENTS.md (pointer block and skills under .agents/skills/)",
		Matrix: []string{"active", "active", "`AGENTS.md`", "file read", "separate session", "—", "—", "—", "—", "first command", "—"},
		Files:  genericFiles})
}

// eol is the line ending a file uses (CRLF when its first line ends so).
func eol(b []byte) string {
	if i := bytes.IndexByte(b, '\n'); i > 0 && b[i-1] == '\r' {
		return "\r\n"
	}
	return "\n"
}

// blockText is the full marker block for an inner text, in a line ending.
func blockText(inner, nl string) string {
	inner = strings.ReplaceAll(strings.TrimRight(inner, "\n"), "\n", nl)
	return BeginMarker + nl + inner + nl + EndMarker
}

// FindBlock returns the byte range of the marker block in b (from the begin marker to the end of the end marker)
// and its inner text with "\n" line endings.
func FindBlock(b []byte) (start, end int, inner string, ok bool) {
	s := bytes.Index(b, []byte(BeginMarker))
	if s < 0 {
		return 0, 0, "", false
	}
	e := bytes.Index(b[s:], []byte(EndMarker))
	if e < 0 {
		return 0, 0, "", false
	}
	e += s + len(EndMarker)
	in := string(b[s+len(BeginMarker) : e-len(EndMarker)])
	in = strings.ReplaceAll(in, "\r\n", "\n")
	in = strings.TrimPrefix(in, "\n")
	in = strings.TrimSuffix(in, "\n")
	return s, e, in + "\n", true
}

// SetBlock puts the block into b: in place of the existing block, or appended after the user's text. It returns
// the new content and the separator it added before an appended block (recorded so that removal restores the file
// byte for byte). Bytes outside the block are never touched.
func SetBlock(b []byte, inner string) (out []byte, added string) {
	nl := eol(b)
	if s, e, _, ok := FindBlock(b); ok {
		out = append(append(append([]byte{}, b[:s]...), blockText(inner, nl)...), b[e:]...)
		return out, ""
	}
	if len(b) > 0 {
		if !bytes.HasSuffix(b, []byte("\n")) {
			added = nl
		}
		added += nl
	}
	out = append(append([]byte{}, b...), added...)
	out = append(out, blockText(inner, nl)+nl...)
	return out, added
}

// RemoveBlock takes the block out of b, with the separator SetBlock added and the line ending after it.
func RemoveBlock(b []byte, added string) []byte {
	s, e, _, ok := FindBlock(b)
	if !ok {
		return b
	}
	nl := eol(b)
	if bytes.HasPrefix(b[e:], []byte(nl)) {
		e += len(nl)
	} else if bytes.HasPrefix(b[e:], []byte("\n")) {
		e++
	}
	if added != "" && s >= len(added) && string(b[s-len(added):s]) == added {
		s -= len(added)
	}
	return append(append([]byte{}, b[:s]...), b[e:]...)
}
