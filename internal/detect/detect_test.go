package detect

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, dir string, files map[string]string) {
	for p, text := range files {
		full := filepath.Join(dir, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func ids(r Result) string {
	var out []string
	for _, g := range r.Gates {
		out = append(out, g.ID+"="+g.Run)
	}
	return strings.Join(out, ";")
}

func TestDetectSignatures(t *testing.T) {
	cases := []struct {
		name  string
		files map[string]string
		lang  string
		typ   string
		gates []string
	}{
		{"go cli", map[string]string{"go.mod": "module x\n", "cmd/x/main.go": "package main"}, "go", "cli", []string{"build=go build ./...", "unit=go test"}},
		{"go library", map[string]string{"go.mod": "module x\n", "x.go": "package x"}, "go", "library", []string{"lint=go vet ./..."}},
		{"pnpm web", map[string]string{"package.json": `{"scripts":{"build":"vite build","test":"vitest","lint":"eslint ."},"devDependencies":{"typescript":"5"}}`, "pnpm-lock.yaml": "", "vite.config.ts": ""}, "typescript", "website", []string{"build=pnpm run build", "unit=pnpm run test", "lint=pnpm run lint"}},
		{"npm cli", map[string]string{"package.json": `{"bin":{"x":"x.js"},"scripts":{"test":"node --test"}}`}, "javascript", "cli", []string{"unit=npm run test"}},
		{"python", map[string]string{"pyproject.toml": "[tool.ruff]\n[project.scripts]\nx='x:main'\n"}, "python", "cli", []string{"unit=pytest", "lint=ruff check ."}},
		{"rust workspace", map[string]string{"Cargo.toml": "[workspace]\n"}, "rust", "monorepo", []string{"build=cargo build"}},
		{"maven", map[string]string{"pom.xml": "<project/>"}, "java", "library", []string{"unit=mvn -q test"}},
		{"gradle", map[string]string{"build.gradle.kts": ""}, "java", "library", []string{"unit=./gradlew test"}},
		{"dotnet", map[string]string{"app.csproj": "<Project/>"}, "csharp", "library", []string{"build=dotnet build"}},
		{"infra", map[string]string{"main.tf": "", "Dockerfile": ""}, "", "infrastructure", nil},
		{"docs", map[string]string{"README.md": "# x"}, "", "documentation", nil},
		{"api", map[string]string{"openapi.yaml": "", "go.mod": "module x\n"}, "go", "api", nil},
		{"mobile", map[string]string{"pubspec.yaml": ""}, "", "mobile", nil},
		{"data", map[string]string{"dvc.yaml": ""}, "", "data", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			write(t, dir, c.files)
			r := Detect(dir)
			if c.lang != "" && !strings.Contains(strings.Join(r.Languages, ","), c.lang) {
				t.Errorf("languages %v, want %s", r.Languages, c.lang)
			}
			if !strings.Contains(strings.Join(r.Types, ","), c.typ) {
				t.Errorf("types %v, want %s", r.Types, c.typ)
			}
			for _, g := range c.gates {
				if !strings.Contains(ids(r), g) {
					t.Errorf("gates %s, want %s", ids(r), g)
				}
			}
			for _, g := range r.Gates {
				if !g.Confirm {
					t.Errorf("gate %s must be marked for confirmation", g.ID)
				}
			}
		})
	}
}

func TestDetectToolsAndAgentConfiguration(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{".github/workflows/ci.yml": "", ".husky/pre-commit": "", "CLAUDE.md": "", "AGENTS.md": ""})
	r := Detect(dir)
	if !r.CI || r.HookManager != "husky" || len(r.AgentConfig) != 2 {
		t.Fatalf("%+v", r)
	}
	for _, hm := range []struct{ file, want string }{{"lefthook.yml", "lefthook"}, {".pre-commit-config.yaml", "pre-commit"}} {
		d := t.TempDir()
		write(t, d, map[string]string{hm.file: ""})
		if got := Detect(d).HookManager; got != hm.want {
			t.Errorf("%s: %s", hm.file, got)
		}
	}
}

func TestProfilesKeepSlowGatesOutOfTasks(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{"package.json": `{"scripts":{"build":"b","test":"t","test:e2e":"e"}}`})
	p := Profiles(Detect(dir).Gates)
	if strings.Contains(strings.Join(p.Task, ","), "e2e") || !strings.Contains(strings.Join(p.Merge, ","), "e2e") {
		t.Fatalf("%+v", p)
	}
}

// TestDetectInAFolderWhoseNameLooksLikeAPattern: a project folder named with [ ] is not read as a glob pattern, so the
// signatures that match by pattern (*.csproj, cmd/*/main.go) still find their files.
func TestDetectInAFolderWhoseNameLooksLikeAPattern(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "app [v2]")
	write(t, dir, map[string]string{"app.csproj": "<Project/>", "go.mod": "module x\n",
		"cmd/srv/main.go": "package main\nfunc main() { http.ListenAndServe(\":80\", nil) }\n"})
	r := Detect(dir)
	if !strings.Contains(strings.Join(r.Languages, ","), "csharp") {
		t.Errorf("*.csproj not found: languages %v", r.Languages)
	}
	if !strings.Contains(strings.Join(r.Types, ","), "api") {
		t.Errorf("cmd/*/main.go with a server not found: types %v", r.Types)
	}
}
