package deps

import (
	"reflect"
	"testing"
)

func TestClassify(t *testing.T) {
	for p, want := range map[string]Kind{
		"go.mod": Manifest, "web/package.json": Manifest, "requirements-dev.txt": Manifest, "requirements.txt": Manifest,
		"pyproject.toml": Manifest, "Cargo.toml": Manifest, "composer.json": Manifest,
		"go.sum": Lockfile, "web/yarn.lock": Lockfile, "Cargo.lock": Lockfile, "uv.lock": Lockfile,
		"Gemfile": Opaque, "pom.xml": Opaque, "app/app.csproj": Opaque, "build.gradle.kts": Opaque,
		"README.md": None, "requirements.md": None, "src/package.go": None,
	} {
		if got := Classify(p); got != want {
			t.Errorf("Classify(%s) = %d, want %d", p, got, want)
		}
	}
	if ManifestOf("web/yarn.lock") != "web/package.json" || ManifestOf("go.sum") != "go.mod" || ManifestOf("gradle.lockfile") != "" {
		t.Fatal("ManifestOf")
	}
}

func names(ds []Dep) []string {
	out := []string{}
	for _, d := range ds {
		out = append(out, d.String())
	}
	return out
}

func TestParse(t *testing.T) {
	cases := []struct {
		file, body string
		want       []string
	}{
		{"go.mod", "module x\n\ngo 1.27\n\nrequire (\n\tgolang.org/x/term v0.38.0\n\tgo.yaml.in/yaml/v4 v4.0.0 // indirect\n)\nrequire golang.org/x/sys v0.39.0\n",
			[]string{"go.yaml.in/yaml/v4@v4.0.0", "golang.org/x/sys@v0.39.0", "golang.org/x/term@v0.38.0"}},
		{"package.json", `{"dependencies":{"react":"^19.2.0"},"devDependencies":{"@types/node":"~24.0.0"}}`,
			[]string{"@types/node@~24.0.0", "react@^19.2.0"}},
		{"composer.json", `{"require":{"php":">=8.3","monolog/monolog":"^3.0"}}`, []string{"monolog/monolog@^3.0"}},
		{"Cargo.toml", "[package]\nname = \"x\"\nversion = \"0.1.0\"\n\n[dependencies]\nserde = { version = \"1.0\", features = [\"derive\"] }\nanyhow = \"1\"\nlocal = { path = \"../local\" }\n\n[dev-dependencies]\ninsta = \"1.40\"\n",
			[]string{"anyhow@1", "insta@1.40", "local", "serde@1.0"}},
		{"requirements.txt", "# pinned\nDjango==5.2.1\nrequests[socks]>=2.32 ; python_version >= '3.10'\n-r base.txt\nhttps://example.com/x.whl\nPyYAML\n",
			[]string{"django@==5.2.1", "pyyaml", "requests@>=2.32"}},
		{"pyproject.toml", "[project]\nname = \"x\"\ndependencies = [\n  \"httpx>=0.28\",\n  'rich',\n]\n\n[project.optional-dependencies]\ndev = [\"pytest>=8\"]\n\n[tool.poetry.dependencies]\npython = \"^3.12\"\nclick = \"^8.1\"\n",
			[]string{"click@^8.1", "httpx@>=0.28", "pytest@>=8", "rich"}},
	}
	for _, c := range cases {
		got, err := Parse(c.file, []byte(c.body))
		if err != nil {
			t.Fatalf("%s: %v", c.file, err)
		}
		if !reflect.DeepEqual(names(got), c.want) {
			t.Errorf("%s: %v, want %v", c.file, names(got), c.want)
		}
	}
	if _, err := Parse("package.json", []byte("{not json")); err == nil {
		t.Fatal("broken JSON is an error")
	}
	if _, err := Parse("Gemfile", []byte("gem 'rails'")); err == nil {
		t.Fatal("an opaque manifest cannot be parsed")
	}
}

func TestChangedAndCovers(t *testing.T) {
	before := []Dep{{"a", "1.0"}, {"b", "2.0"}, {"gone", "1"}}
	after := []Dep{{"a", "1.0"}, {"b", "2.1"}, {"c", "3"}}
	if got := names(Changed(before, after)); !reflect.DeepEqual(got, []string{"b@2.1", "c@3"}) {
		t.Fatalf("Changed: %v", got)
	}
	d := Dep{"@scope/pkg", "^1.2.3"}
	for entry, want := range map[string]bool{"@scope/pkg": true, "@scope/pkg@1.2.3": true, "@scope/pkg@1.2.4": false, "@scope/pkg@*": true, "pkg": false} {
		if Covers(entry, d) != want {
			t.Errorf("Covers(%s) != %v", entry, want)
		}
	}
	if !Covers("Django@5.2.1", Dep{"django", "==5.2.1"}) || !Covers("x@v1.0", Dep{"x", "1.0"}) {
		t.Fatal("Covers normalises")
	}
}
