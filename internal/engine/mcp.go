package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/eventlog"
	"github.com/afterleads/agentready/internal/guard"
)

// MCP servers the project's agent tools start. An agent tool runs whatever its MCP settings name, so a server added
// or changed in a settings file is code the agents run with the project's access. The inventory lists every server
// the project's settings name, with a fingerprint of how it starts; a human pins the ones they checked, and with
// guard.require_mcp_pins on, a tool call to a server that is not pinned, or changed since, is denied.

// mcpSources are the project files that name MCP servers, with the key that holds them.
var mcpSources = []struct{ path, key string }{
	{".mcp.json", "mcpServers"},
	{".cursor/mcp.json", "mcpServers"},
	{".roo/mcp.json", "mcpServers"},
	{".gemini/settings.json", "mcpServers"},
	{".vscode/mcp.json", "servers"},
	{"opencode.json", "mcp"},
	{".opencode/opencode.json", "mcp"},
	{".codex/config.toml", "mcp_servers"},
}

// MCPServer is one server a settings file names.
type MCPServer struct {
	Name        string   `json:"name"`
	Source      string   `json:"source"`
	Command     string   `json:"command,omitempty"`
	Args        []string `json:"args,omitempty"`
	URL         string   `json:"url,omitempty"`
	Env         []string `json:"env,omitempty"` // variable names only
	Fingerprint string   `json:"fingerprint"`
	// Pin is "pinned", "changed" (pinned with another fingerprint) or "not pinned".
	Pin string `json:"pin"`
}

// MCPPin is a human's record that a server was checked.
type MCPPin struct {
	Fingerprint string `json:"fingerprint"`
	Source      string `json:"source"`
	Pinned      string `json:"pinned"`
}

const mcpPinsFile = "state/mcp-pins.json"

// secretName is an environment variable or header whose value is a credential: its value is left out of the
// fingerprint, so that rotating a token needs no new pin.
var secretName = regexp.MustCompile(`(?i)(token|secret|password|passwd|key|auth|credential|cookie)`)

// mcpEntry turns one settings entry into a server.
func mcpEntry(name, source string, m map[string]any) MCPServer {
	s := MCPServer{Name: name, Source: source}
	switch c := m["command"].(type) {
	case string:
		s.Command = c
	case []any: // OpenCode: the command and its arguments in one list
		for i, x := range c {
			if v, ok := x.(string); ok {
				if i == 0 {
					s.Command = v
				} else {
					s.Args = append(s.Args, v)
				}
			}
		}
	}
	s.Args = append(s.Args, anyList(m["args"])...)
	for _, k := range []string{"url", "httpUrl", "serverUrl"} {
		if u, ok := m[k].(string); ok && u != "" {
			s.URL = u
			break
		}
	}
	print := map[string]any{"command": s.Command, "args": s.Args, "url": s.URL, "type": m["type"]}
	// What else decides what runs counts too, where a settings file gives it: the folder it starts in, and the
	// lines of a TOML table that could not be read.
	for _, k := range []string{"cwd", "unread"} {
		if v, ok := m[k]; ok {
			print[k] = v
		}
	}
	for _, part := range []string{"env", "environment", "headers", "http_headers"} {
		vals, ok := m[part].(map[string]any)
		if !ok {
			continue
		}
		kept := map[string]any{}
		for k, v := range vals {
			if part != "headers" {
				s.Env = append(s.Env, k)
			}
			if secretName.MatchString(k) {
				kept[k] = "(secret)"
			} else {
				kept[k] = v
			}
		}
		print[part] = kept
	}
	sort.Strings(s.Env)
	b, _ := json.Marshal(print) // map keys marshal sorted
	sum := sha256.Sum256(b)
	s.Fingerprint = hex.EncodeToString(sum[:8])
	return s
}

func anyList(v any) []string {
	xs, _ := v.([]any)
	var out []string
	for _, x := range xs {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// MCPServers lists the servers the project's settings name, sorted by name and source, with their pin state.
// A settings file that cannot be read is reported, not skipped.
func (e *Engine) MCPServers() ([]MCPServer, error) {
	pins, err := e.mcpPins()
	if err != nil {
		return nil, err
	}
	var out []MCPServer
	for _, src := range mcpSources {
		b, err := os.ReadFile(filepath.Join(e.V.Root, filepath.FromSlash(src.path)))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, core.M("AR-E0122", "{path}", src.path, "{reason}", err.Error())
		}
		var servers map[string]map[string]any
		if strings.HasSuffix(src.path, ".toml") {
			servers = tomlTables(b, src.key)
		} else {
			var doc map[string]any
			if err := json.Unmarshal(stripJSONComments(b), &doc); err != nil {
				return nil, core.M("AR-E0122", "{path}", src.path, "{reason}", "it is not valid JSON: "+err.Error())
			}
			servers = map[string]map[string]any{}
			if all, ok := doc[src.key].(map[string]any); ok {
				for n, v := range all {
					if m, ok := v.(map[string]any); ok {
						servers[n] = m
					}
				}
			}
		}
		for n, m := range servers {
			s := mcpEntry(n, src.path, m)
			switch p, ok := pins[pinKey(s)]; {
			case !ok:
				s.Pin = "not pinned"
			case p.Fingerprint != s.Fingerprint:
				s.Pin = "changed"
			default:
				s.Pin = "pinned"
			}
			out = append(out, s)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].Source < out[j].Source
	})
	return out, nil
}

func pinKey(s MCPServer) string { return s.Source + "#" + s.Name }

func (e *Engine) mcpPins() (map[string]MCPPin, error) {
	pins := map[string]MCPPin{}
	b, err := os.ReadFile(e.V.Path(filepath.FromSlash(mcpPinsFile)))
	if errors.Is(err, fs.ErrNotExist) {
		return pins, nil
	}
	if err == nil {
		err = json.Unmarshal(b, &pins)
	}
	if err != nil {
		return nil, core.M("AR-E0122", "{path}", mcpPinsFile, "{reason}", err.Error())
	}
	return pins, nil
}

// PinMCP records the named servers (all of them when names is empty) as checked, with their fingerprints. A name the
// settings do not have is refused.
func (e *Engine) PinMCP(names []string) ([]MCPServer, error) {
	var pinned []MCPServer
	err := e.Mutate("mcp pin", func(t *Tx) error {
		servers, err := e.MCPServers()
		if err != nil {
			return err
		}
		pins, err := e.mcpPins()
		if err != nil {
			return err
		}
		want := map[string]bool{}
		for _, n := range names {
			want[n] = true
		}
		for _, s := range servers {
			if len(names) == 0 || want[s.Name] {
				delete(want, s.Name)
				pins[pinKey(s)] = MCPPin{Fingerprint: s.Fingerprint, Source: s.Source, Pinned: e.Stamp()}
				s.Pin = "pinned"
				pinned = append(pinned, s)
			}
		}
		if len(want) > 0 {
			var missing []string
			for n := range want {
				missing = append(missing, n)
			}
			sort.Strings(missing)
			return core.M("AR-E0939", "{what}", "MCP server "+strings.Join(missing, ", "), "{why}", "no MCP settings file of the project names it",
				"{do}", "run 'agentready mcp list' to see the servers by name")
		}
		if len(pinned) == 0 {
			return nil
		}
		if err := e.V.WriteJSON(mcpPinsFile, pins); err != nil {
			return err
		}
		var list []string
		for _, s := range pinned {
			list = append(list, s.Name+" ("+s.Source+")")
		}
		if err := t.Emit(eventlog.Event{Type: "mcp.pinned", Data: map[string]any{"servers": list}}); err != nil {
			return err
		}
		t.Commit("mcp: pinned " + strings.Join(list, ", "))
		return nil
	})
	return pinned, err
}

// mcpCheck decides a tool call to an MCP server when guard.require_mcp_pins is on: a server that no project settings
// file names, that is not pinned, or that changed since it was pinned is denied. It returns nil for a call that is
// not to an MCP server, and for every call when the setting is off.
func (e *Engine) mcpCheck(call guard.Call) *guard.Decision {
	if !e.Cfg.Guard.RequireMCPPins || call.Kind != guard.KindOther {
		return nil
	}
	server, byStart := "", ""
	switch {
	case strings.HasPrefix(call.Name, "mcp__"):
		server, _, _ = strings.Cut(strings.TrimPrefix(call.Name, "mcp__"), "__")
	case strings.HasPrefix(call.Name, "MCP:"): // Cursor names the server by how it starts
		byStart = call.Command
	default:
		return nil
	}
	// Claude Code and Codex write a server's name into the tool's name with every character but letters, digits, _
	// and - replaced by _ (Cline's translation keeps it as it is), and a name may itself hold "__": every server
	// whose name the call can start with is the server.
	named := func(s MCPServer) bool {
		return server != "" && (strings.HasPrefix(call.Name, "mcp__"+mcpToolName(s.Name)+"__") || strings.HasPrefix(call.Name, "mcp__"+s.Name+"__"))
	}
	deny := func(reason string) *guard.Decision {
		return &guard.Decision{Decision: guard.Deny, Rule: "GR-MCP-01", Category: "mcp", Reason: reason,
			Alternative: "ask the human to check the server and run 'agentready mcp pin'"}
	}
	servers, err := e.MCPServers()
	if err != nil {
		return deny("the MCP settings cannot be read (" + err.Error() + ")")
	}
	found := false
	for _, s := range servers {
		if named(s) || (byStart != "" && (s.URL == byStart || strings.TrimSpace(s.Command+" "+strings.Join(s.Args, " ")) == byStart || s.Command == byStart)) {
			found = true
			if s.Pin != "pinned" {
				return deny("the MCP server " + s.Name + " (" + s.Source + ") is " + s.Pin + "; guard.require_mcp_pins allows only pinned servers")
			}
		}
	}
	if !found {
		name := server
		if name == "" {
			name = byStart
		}
		return deny("the MCP server " + name + " is not named in the project's settings, so it cannot be pinned; guard.require_mcp_pins allows only pinned servers")
	}
	return nil
}

// mcpToolName is a server's name as it appears in the names of its tools: characters other than letters, digits, _
// and - become _.
func mcpToolName(name string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-' {
			return r
		}
		return '_'
	}, name)
}

// tomlTables reads the [key.<name>] tables of a TOML file (Codex's config.toml): strings, arrays (also over several
// lines), inline tables and sub-tables such as [key.<name>.env]. Only what MCP settings use is read; a line it cannot
// read is kept as written under "unread", so that a change to it still changes the server's fingerprint.
func tomlTables(b []byte, key string) map[string]map[string]any {
	out := map[string]map[string]any{}
	var cur map[string]any
	lines := strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n")
	for i := 0; i < len(lines); i++ {
		line := strings.TrimSpace(lines[i])
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") {
			cur = nil
			if strings.HasPrefix(line, "[[") {
				continue
			}
			end := tomlClose(line, 1, ']')
			if end < 0 {
				continue
			}
			parts := tomlKey(line[1:end])
			if len(parts) < 2 || parts[0] != key {
				continue
			}
			name := parts[1]
			if out[name] == nil {
				out[name] = map[string]any{}
			}
			cur = out[name]
			for _, p := range parts[2:] {
				next, ok := cur[p].(map[string]any)
				if !ok {
					next = map[string]any{}
					cur[p] = next
				}
				cur = next
			}
			continue
		}
		if cur == nil {
			continue
		}
		eq := tomlClose(line, 0, '=')
		if eq < 0 {
			tomlUnread(cur, line)
			continue
		}
		k, v := tomlKey(line[:eq]), strings.TrimSpace(line[eq+1:])
		// An array may go on over the next lines until its brackets close.
		for strings.HasPrefix(v, "[") && tomlClose(tomlStrip(v), 1, ']') < 0 && i+1 < len(lines) {
			i++
			v += "\n" + strings.TrimSpace(lines[i])
		}
		val, rest, ok := tomlValue(strings.TrimSpace(v))
		if rest = strings.TrimSpace(rest); !ok || len(k) == 0 || (rest != "" && !strings.HasPrefix(rest, "#")) {
			tomlUnread(cur, line)
			continue
		}
		dst := cur
		for _, p := range k[:len(k)-1] {
			next, ok := dst[p].(map[string]any)
			if !ok {
				next = map[string]any{}
				dst[p] = next
			}
			dst = next
		}
		dst[k[len(k)-1]] = val
	}
	return out
}

func tomlUnread(m map[string]any, line string) {
	xs, _ := m["unread"].([]any)
	m["unread"] = append(xs, line)
}

// tomlKey splits a dotted key (a.b, "a.b".c) into its parts.
func tomlKey(s string) []string {
	var out []string
	for s = strings.TrimSpace(s); s != ""; {
		var part string
		switch s[0] {
		case '"', '\'':
			v, rest, ok := tomlValue(s)
			str, isStr := v.(string)
			if !ok || !isStr {
				return nil
			}
			part, s = str, strings.TrimSpace(rest)
		default:
			j := strings.IndexByte(s, '.')
			if j < 0 {
				j = len(s)
			}
			part, s = strings.TrimSpace(s[:j]), s[j:]
		}
		out = append(out, part)
		if s = strings.TrimSpace(s); s != "" {
			if s[0] != '.' {
				return nil
			}
			s = strings.TrimSpace(s[1:])
		}
	}
	return out
}

// tomlClose returns the index of the first c at or after from that is outside strings and nested brackets, or -1.
func tomlClose(s string, from int, c byte) int {
	depth := 0
	for i := from; i < len(s); i++ {
		switch ch := s[i]; {
		case ch == '"' || ch == '\'':
			_, rest, ok := tomlValue(s[i:])
			if !ok {
				return -1
			}
			i = len(s) - len(rest) - 1
		case ch == c && depth == 0:
			return i
		case ch == '[' || ch == '{':
			depth++
		case ch == ']' || ch == '}':
			depth--
		case ch == '#':
			return -1
		}
	}
	return -1
}

// tomlStrip takes the comments out of a multi-line value, outside strings.
func tomlStrip(s string) string {
	var b strings.Builder
	for _, l := range strings.Split(s, "\n") {
		for i := 0; i < len(l); i++ {
			if l[i] == '"' || l[i] == '\'' {
				if _, rest, ok := tomlValue(l[i:]); ok {
					b.WriteString(l[i : len(l)-len(rest)])
					i = len(l) - len(rest) - 1
					continue
				}
			}
			if l[i] == '#' {
				break
			}
			b.WriteByte(l[i])
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// tomlValue reads one value at the start of s: a basic or literal string, an array, an inline table, or a bare
// value (a number, a boolean) kept as its text. It returns the rest of s.
func tomlValue(s string) (any, string, bool) {
	if s == "" {
		return nil, s, false
	}
	switch s[0] {
	case '"':
		if strings.HasPrefix(s, `"""`) {
			end := strings.Index(s[3:], `"""`)
			if end < 0 {
				return nil, s, false
			}
			v, err := strconv.Unquote(`"` + strings.ReplaceAll(strings.TrimPrefix(s[3:3+end], "\n"), "\n", `\n`) + `"`)
			return v, s[6+end:], err == nil
		}
		for i := 1; i < len(s); i++ {
			switch s[i] {
			case '\\':
				i++
			case '"':
				v, err := strconv.Unquote(s[:i+1])
				return v, s[i+1:], err == nil
			}
		}
		return nil, s, false
	case '\'':
		if strings.HasPrefix(s, "'''") {
			end := strings.Index(s[3:], "'''")
			if end < 0 {
				return nil, s, false
			}
			return strings.TrimPrefix(s[3:3+end], "\n"), s[6+end:], true
		}
		end := strings.IndexByte(s[1:], '\'')
		if end < 0 {
			return nil, s, false
		}
		return s[1 : 1+end], s[2+end:], true
	case '[':
		xs := []any{}
		rest := s[1:]
		for {
			rest = tomlSkip(rest)
			if strings.HasPrefix(rest, "]") {
				return xs, rest[1:], true
			}
			v, r, ok := tomlValue(rest)
			if !ok {
				return nil, s, false
			}
			xs = append(xs, v)
			rest = tomlSkip(r)
			if strings.HasPrefix(rest, ",") {
				rest = rest[1:]
			} else if !strings.HasPrefix(rest, "]") {
				return nil, s, false
			}
		}
	case '{':
		m := map[string]any{}
		rest := strings.TrimSpace(s[1:])
		for {
			if strings.HasPrefix(rest, "}") {
				return m, rest[1:], true
			}
			eq := tomlClose(rest, 0, '=')
			if eq < 0 {
				return nil, s, false
			}
			k := tomlKey(rest[:eq])
			v, r, ok := tomlValue(strings.TrimSpace(rest[eq+1:]))
			if !ok || len(k) == 0 {
				return nil, s, false
			}
			dst := m
			for _, p := range k[:len(k)-1] {
				next, ok := dst[p].(map[string]any)
				if !ok {
					next = map[string]any{}
					dst[p] = next
				}
				dst = next
			}
			dst[k[len(k)-1]] = v
			rest = strings.TrimSpace(r)
			if strings.HasPrefix(rest, ",") {
				rest = strings.TrimSpace(rest[1:])
			} else if !strings.HasPrefix(rest, "}") {
				return nil, s, false
			}
		}
	}
	end := strings.IndexAny(s, " \t,]}#\n")
	if end < 0 {
		end = len(s)
	}
	if end == 0 {
		return nil, s, false
	}
	return s[:end], s[end:], true
}

// tomlSkip skips white space, line ends and comments inside an array.
func tomlSkip(s string) string {
	for {
		s = strings.TrimLeft(s, " \t\r\n")
		if !strings.HasPrefix(s, "#") {
			return s
		}
		if i := strings.IndexByte(s, '\n'); i >= 0 {
			s = s[i+1:]
		} else {
			return ""
		}
	}
}

// stripJSONComments takes // and /* */ comments out of JSON with comments (VS Code's settings), outside strings.
func stripJSONComments(b []byte) []byte {
	var out []byte
	inStr, esc := false, false
	for i := 0; i < len(b); i++ {
		c := b[i]
		if inStr {
			out = append(out, c)
			switch {
			case esc:
				esc = false
			case c == '\\':
				esc = true
			case c == '"':
				inStr = false
			}
			continue
		}
		if c == '"' {
			inStr = true
		} else if c == '/' && i+1 < len(b) && b[i+1] == '/' {
			for i < len(b) && b[i] != '\n' {
				i++
			}
		} else if c == '/' && i+1 < len(b) && b[i+1] == '*' {
			i += 2
			for i+1 < len(b) && (b[i] != '*' || b[i+1] != '/') {
				i++
			}
			i++
			continue
		}
		if i < len(b) {
			out = append(out, b[i])
		}
	}
	return out
}

func init() {
	DoctorChecks = append(DoctorChecks, func(e *Engine, _ bool) []Check {
		servers, err := e.MCPServers()
		if err != nil {
			return []Check{{Name: "mcp", Result: "warn", Detail: err.Error(), Do: "fix the MCP settings file"}}
		}
		if len(servers) == 0 {
			return nil
		}
		var open []string
		for _, s := range servers {
			if s.Pin != "pinned" {
				open = append(open, s.Name+" ("+s.Pin+")")
			}
		}
		if len(open) == 0 {
			return []Check{{Name: "mcp", Result: "ok", Detail: core.Count(len(servers), "MCP server") + ", all pinned"}}
		}
		c := Check{Name: "mcp", Result: "warn", Detail: "not pinned: " + strings.Join(open, ", "),
			Do: "check each server, then run 'agentready mcp pin' in your own terminal"}
		if !e.Cfg.Guard.RequireMCPPins {
			c.Detail += "; guard.require_mcp_pins is off, so agents may call them"
		}
		return []Check{c}
	})
}
