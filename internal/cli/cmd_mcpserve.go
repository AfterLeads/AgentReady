package cli

import (
	"bufio"
	"bytes"
	"encoding/json"
	"strings"

	"github.com/afterleads/agentready/internal/brand"
	"github.com/afterleads/agentready/internal/core"
)

func init() {
	Register(
		&Command{Path: "mcp serve", Summary: "Serve AgentReady to an agent tool over MCP (standard input and output)",
			Help: "Speaks the Model Context Protocol over standard input and output, one JSON-RPC message per line; it opens " +
				"no port. Its tools are read-only views (status, next, feature status, merge preview, overlap, undo list, " +
				"explain, request list) and filing a request for a human to decide. Each tool runs the matching command " +
				"with --json and returns its result, so every rule, role and refusal of that command holds. Add it to an " +
				"agent tool's MCP settings with the command 'agentready mcp serve', for example: claude mcp add agentready -- " +
				"agentready mcp serve.",
			Examples: []string{"agentready mcp serve", "agentready mcp serve --vault ../shop/.agentready"},
			Who:      WhoAny, Run: runMCPServe},
	)
}

// mcpTool is one tool the server offers: its schema and the command line it runs.
type mcpTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	args        func(in map[string]any) ([]string, error)
}

func mcpSchema(props map[string]any, required ...string) map[string]any {
	s := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

var mcpStr = map[string]any{"type": "string"}

// mcpArg reads a required string argument; a value that starts with "-" is refused, so no argument becomes a flag.
func mcpArg(in map[string]any, name string) (string, error) {
	v, _ := in[name].(string)
	v = strings.TrimSpace(v)
	if v == "" {
		return "", core.M("AR-E0002", "{arg}", name, "{cmd}", "mcp serve")
	}
	if strings.HasPrefix(v, "-") {
		return "", core.M("AR-E0005", "{value}", v, "{name}", name, "{reason}", "a value may not start with -", "{allowed}", "an identifier, a path or a code")
	}
	return v, nil
}

func mcpList(in map[string]any, name string) ([]string, error) {
	raw, _ := in[name].([]any)
	var out []string
	for _, x := range raw {
		s, _ := x.(string)
		v, err := mcpArg(map[string]any{name: s}, name)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	if len(out) == 0 {
		return nil, core.M("AR-E0002", "{arg}", name, "{cmd}", "mcp serve")
	}
	return out, nil
}

func fixed(args ...string) func(map[string]any) ([]string, error) {
	return func(map[string]any) ([]string, error) { return args, nil }
}

func withArg(name string, args ...string) func(map[string]any) ([]string, error) {
	return func(in map[string]any) ([]string, error) {
		v, err := mcpArg(in, name)
		if err != nil {
			return nil, err
		}
		return append(append([]string{}, args...), v), nil
	}
}

// mcpTools are the tools 'mcp serve' offers; nothing else can be run through it.
var mcpTools = []mcpTool{
	{Name: "status", Description: "The project's state: active work, what waits for a human, what is blocked and the next step.",
		InputSchema: mcpSchema(map[string]any{}), args: fixed("status")},
	{Name: "next", Description: "Ready work in order, with the reason for everything else.",
		InputSchema: mcpSchema(map[string]any{}), args: fixed("next")},
	{Name: "feature_status", Description: "A feature's merge prerequisites, conflicts and overlaps.",
		InputSchema: mcpSchema(map[string]any{"feature": mcpStr}, "feature"), args: withArg("feature", "feature", "status")},
	{Name: "merge_preview", Description: "What merging a feature would bring in and what still blocks it; changes nothing.",
		InputSchema: mcpSchema(map[string]any{"feature": mcpStr}, "feature"),
		args: func(in map[string]any) ([]string, error) {
			v, err := mcpArg(in, "feature")
			return []string{"merge", v, "--preview"}, err
		}},
	{Name: "overlap", Description: "Features in flight that change the same files.",
		InputSchema: mcpSchema(map[string]any{}), args: fixed("overlap")},
	{Name: "undo_list", Description: "Recent changes that can be undone, and whether each can be undone now.",
		InputSchema: mcpSchema(map[string]any{}), args: fixed("undo", "--list")},
	{Name: "explain", Description: "What an AgentReady message code means, why it appears and how to fix it.",
		InputSchema: mcpSchema(map[string]any{"code": mcpStr}, "code"), args: withArg("code", "explain")},
	{Name: "request_list", Description: "The requests filed for a human, with the status that holds now.",
		InputSchema: mcpSchema(map[string]any{}), args: fixed("request", "list")},
	{Name: "request", Description: "File a request for a human to decide: delete-file, delete-branch, delete-tag or scope " +
		"(targets are paths, a branch, a tag or path patterns), or command (targets are the argument vector). Nothing runs " +
		"before a human approves it.",
		InputSchema: mcpSchema(map[string]any{
			"kind":    map[string]any{"type": "string", "enum": []string{"delete-file", "delete-branch", "delete-tag", "scope", "command"}},
			"targets": map[string]any{"type": "array", "items": mcpStr},
			"reason":  mcpStr,
			"feature": mcpStr,
		}, "kind", "targets", "reason"),
		args: func(in map[string]any) ([]string, error) {
			kind, _ := in["kind"].(string)
			reason, _ := in["reason"].(string)
			if strings.TrimSpace(reason) == "" {
				return nil, core.M("AR-E0002", "{arg}", "reason", "{cmd}", "mcp serve")
			}
			switch kind {
			case "command":
				raw, _ := in["targets"].([]any)
				argv := []string{"request", "command", "--reason", reason, "--"}
				for _, x := range raw {
					s, _ := x.(string)
					argv = append(argv, s)
				}
				if len(argv) == 5 {
					return nil, core.M("AR-E0002", "{arg}", "targets", "{cmd}", "mcp serve")
				}
				return argv, nil
			case "delete-file", "delete-branch", "delete-tag", "scope":
				targets, err := mcpList(in, "targets")
				if err != nil {
					return nil, err
				}
				argv := append(append([]string{"request", kind}, targets...), "--reason", reason)
				if f, _ := in["feature"].(string); f != "" && kind == "scope" {
					v, err := mcpArg(in, "feature")
					if err != nil {
						return nil, err
					}
					argv = append(argv, "--feature", v)
				}
				return argv, nil
			}
			return nil, core.M("AR-E0005", "{value}", kind, "{name}", "kind", "{reason}", "the server files only these kinds",
				"{allowed}", "delete-file, delete-branch, delete-tag, scope, command")
		}},
}

type rpcMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func runMCPServe(c *Ctx) (any, error) {
	if len(c.Args) > 0 {
		return nil, core.M("AR-E0004", "{arg}", c.Args[0], "{cmd}", "mcp serve")
	}
	in := bufio.NewScanner(c.IO.Stdin)
	in.Buffer(make([]byte, 0, 64*1024), 16<<20)
	enc := json.NewEncoder(c.IO.Stdout)
	reply := func(id json.RawMessage, result any, rerr *rpcError) {
		m := map[string]any{"jsonrpc": "2.0", "id": id}
		if rerr != nil {
			m["error"] = rerr
		} else {
			m["result"] = result
		}
		_ = enc.Encode(m)
	}
	for in.Scan() {
		line := bytes.TrimSpace(in.Bytes())
		if len(line) == 0 {
			continue
		}
		var msg rpcMessage
		if err := json.Unmarshal(line, &msg); err != nil {
			reply(json.RawMessage("null"), nil, &rpcError{Code: -32700, Message: "parse error: " + err.Error()})
			continue
		}
		notification := len(msg.ID) == 0 || string(msg.ID) == "null"
		result, rerr := c.mcpHandle(msg)
		if notification {
			continue
		}
		reply(msg.ID, result, rerr)
	}
	return nil, in.Err()
}

// mcpHandle answers one request.
func (c *Ctx) mcpHandle(msg rpcMessage) (any, *rpcError) {
	switch msg.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(msg.Params, &p)
		version := p.ProtocolVersion
		if version == "" {
			version = "2025-06-18"
		}
		return map[string]any{"protocolVersion": version, "capabilities": map[string]any{"tools": map[string]any{}},
			"serverInfo": map[string]any{"name": "agentready", "version": brand.Version},
			"instructions": "AgentReady keeps the project's plan, rules and evidence. Read status first; file a request when " +
				"an action needs a human."}, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		return map[string]any{"tools": mcpTools}, nil
	case "tools/call":
		var p struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		if err := json.Unmarshal(msg.Params, &p); err != nil {
			return nil, &rpcError{Code: -32602, Message: "invalid params: " + err.Error()}
		}
		for _, t := range mcpTools {
			if t.Name != p.Name {
				continue
			}
			args, err := t.args(orMap(p.Arguments))
			if err != nil {
				return mcpText(core.As(err).Error(), true), nil
			}
			text, code := c.mcpRun(args)
			return mcpText(text, code != 0), nil
		}
		return nil, &rpcError{Code: -32602, Message: "unknown tool " + p.Name}
	}
	if strings.HasPrefix(msg.Method, "notifications/") {
		return nil, nil
	}
	return nil, &rpcError{Code: -32601, Message: "method not found: " + msg.Method}
}

// mcpRun runs one command with --json in this process, never at an interactive terminal, and returns its output.
func (c *Ctx) mcpRun(args []string) (string, int) {
	var out, errb bytes.Buffer
	io := IO{Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errb, IsTTY: func() bool { return false },
		Getenv: c.IO.Getenv, Cwd: c.IO.Cwd, Clock: c.IO.Clock}
	// The server's own --vault and --session hold for every command it runs.
	global := []string{"--json"}
	if c.G.Vault != "" {
		global = append(global, "--vault", c.G.Vault)
	}
	if c.G.Session != "" {
		global = append(global, "--session", c.G.Session)
	}
	code := Main(append(global, args...), io)
	text := strings.TrimSpace(out.String())
	if text == "" {
		text = strings.TrimSpace(errb.String())
	}
	return text, code
}

func mcpText(text string, isError bool) map[string]any {
	return map[string]any{"content": []map[string]any{{"type": "text", "text": text}}, "isError": isError}
}

func orMap(m map[string]any) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	return m
}
