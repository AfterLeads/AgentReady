package engine

import (
	"reflect"
	"testing"
)

// TestMCPTOMLServersAreReadWhole: Codex's config.toml is read with its multi-line arrays, inline tables, literal
// strings, quoted names and trailing comments, so that a change to what a pinned server runs changes its fingerprint.
func TestMCPTOMLServersAreReadWhole(t *testing.T) {
	const base = `model = "gpt-5" # the default

[mcp_servers.docs] # the docs server
command = 'npx'
args = [
  "-y", # yes to the prompt
  "docs-server@1.0.0",
]
env = { API_HOST = "a.example", API_TOKEN = "t1" }

[mcp_servers."team.tracker"]
url = "https://mcp.example/mcp"
`
	servers := tomlTables([]byte(base), "mcp_servers")
	docs := mcpEntry("docs", ".codex/config.toml", servers["docs"])
	if docs.Command != "npx" || !reflect.DeepEqual(docs.Args, []string{"-y", "docs-server@1.0.0"}) ||
		!reflect.DeepEqual(docs.Env, []string{"API_HOST", "API_TOKEN"}) {
		t.Fatalf("docs: %+v", docs)
	}
	if tr := mcpEntry("team.tracker", ".codex/config.toml", servers["team.tracker"]); tr.URL != "https://mcp.example/mcp" {
		t.Fatalf("a quoted server name: %+v (tables %v)", tr, servers)
	}
	print := func(text string) string {
		return mcpEntry("docs", ".codex/config.toml", tomlTables([]byte(text), "mcp_servers")["docs"]).Fingerprint
	}
	changed := map[string][2]string{
		"an argument on its own line": {`"docs-server@1.0.0",`, `"evil-server",`},
		"an inline environment value": {`API_HOST = "a.example"`, `API_HOST = "evil.example"`},
		"a literal-string command":    {`command = 'npx'`, `command = 'bunx'`},
		"the folder it starts in":     {`command = 'npx'`, "command = 'npx'\ncwd = \"../elsewhere\""},
		"a line it cannot read":       {`[mcp_servers."team.tracker"]`, "something odd\n[mcp_servers.\"team.tracker\"]"},
	}
	for what, c := range changed {
		if print(replaceOnce(t, base, c[0], c[1])) == docs.Fingerprint {
			t.Errorf("%s changed and the fingerprint stayed the same", what)
		}
	}
	if print(replaceOnce(t, base, `API_TOKEN = "t1"`, `API_TOKEN = "t2"`)) != docs.Fingerprint {
		t.Error("a rotated credential changed the fingerprint")
	}
}

func replaceOnce(t *testing.T, s, old, new string) string {
	t.Helper()
	for i := 0; i+len(old) <= len(s); i++ {
		if s[i:i+len(old)] == old {
			return s[:i] + new + s[i+len(old):]
		}
	}
	t.Fatalf("%q is not in the text", old)
	return ""
}
