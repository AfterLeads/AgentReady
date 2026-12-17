package deps

import (
	"strings"
	"testing"
)

// TestAR_AC_01340_LockfilesNameThePinnedVersions: every lockfile AgentReady reads gives the package versions it pins,
// without the project's own packages and without repeats.
func TestAR_AC_01340_LockfilesNameThePinnedVersions(t *testing.T) {
	cases := map[string]struct {
		data string
		want []string
	}{
		"go.sum": {"golang.org/x/term v0.20.0 h1:a=\ngolang.org/x/term v0.20.0/go.mod h1:b=\nexample.com/m v1.0.0/go.mod h1:c=\n",
			[]string{"Go/golang.org/x/term@v0.20.0"}},
		"package-lock.json": {`{"lockfileVersion":3,"packages":{"":{"name":"app"},"node_modules/lodash":{"version":"4.17.21"},
			"node_modules/a/node_modules/@scope/b":{"version":"1.0.0"},"node_modules/alias":{"name":"real","version":"2.0.0"},
			"node_modules/local":{"link":true},"packages/ws":{"version":"0.0.1"}}}`,
			[]string{"npm/@scope/b@1.0.0", "npm/lodash@4.17.21", "npm/real@2.0.0"}},
		"npm-shrinkwrap.json": {`{"lockfileVersion":1,"dependencies":{"left-pad":{"version":"1.3.0","dependencies":{"x":{"version":"0.1.0"}}},"own":{"version":"file:../own"}}}`,
			[]string{"npm/left-pad@1.3.0", "npm/x@0.1.0"}},
		"yarn.lock": {"# yarn lockfile v1\n\n\"@babel/core@^7.0.0\", \"@babel/core@^7.1.0\":\n  version \"7.24.0\"\n  resolved \"https://r/x\"\n\nlodash@^4.0.0:\n  version \"4.17.21\"\n\nmine@workspace:.:\n  version: 0.0.0-use.local\n\n\"ms@npm:2.1.3\":\n  version: 2.1.3\n",
			[]string{"npm/@babel/core@7.24.0", "npm/lodash@4.17.21", "npm/ms@2.1.3"}},
		"pnpm-lock.yaml": {"lockfileVersion: '9.0'\npackages:\n  lodash@4.17.21:\n    resolution: {integrity: x}\n  '@types/node@20.1.0':\n    resolution: {integrity: y}\n  /old@1.0.0(react@18.0.0):\n    resolution: {integrity: z}\n",
			[]string{"npm/@types/node@20.1.0", "npm/lodash@4.17.21", "npm/old@1.0.0"}},
		"Cargo.lock": {"[[package]]\nname = \"mine\"\nversion = \"0.1.0\"\n\n[[package]]\nname = \"serde\"\nversion = \"1.0.200\"\nsource = \"registry+https://github.com/rust-lang/crates.io-index\"\n",
			[]string{"crates.io/serde@1.0.200"}},
		"poetry.lock": {"[[package]]\nname = \"requests\"\nversion = \"2.31.0\"\n\n[package.extras]\nsocks = [\"x\"]\n\n[metadata]\nlock-version = \"2.0\"\n",
			[]string{"PyPI/requests@2.31.0"}},
		"uv.lock": {"version = 1\n[[package]]\nname = \"app\"\nversion = \"0.1.0\"\nsource = { editable = \".\" }\n\n[[package]]\nname = \"idna\"\nversion = \"3.7\"\nsource = { registry = \"https://pypi.org/simple\" }\n",
			[]string{"PyPI/idna@3.7"}},
		"composer.lock": {`{"packages":[{"name":"monolog/monolog","version":"3.5.0"}],"packages-dev":[{"name":"phpunit/phpunit","version":"10.5.0"}]}`,
			[]string{"Packagist/monolog/monolog@3.5.0", "Packagist/phpunit/phpunit@10.5.0"}},
		"Gemfile.lock": {"GIT\n  remote: x\n  specs:\n    ownlib (0.1.0)\n\nGEM\n  remote: https://rubygems.org/\n  specs:\n    rack (3.0.8)\n    rails (7.1.0)\n      rack (>= 2.2)\n\nPLATFORMS\n  ruby\n",
			[]string{"RubyGems/rack@3.0.8", "RubyGems/rails@7.1.0"}},
		"requirements.txt": {"Django==5.0.1  # web\nrequests>=2\nflask[async]==3.0.0\nx==1.0,<2\n",
			[]string{"PyPI/django@5.0.1", "PyPI/flask@3.0.0"}},
	}
	for name, c := range cases {
		pkgs, err := ParseLock("sub/"+name, []byte(c.data))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		var got []string
		for _, p := range pkgs {
			got = append(got, p.Key())
			if p.Lockfile != "sub/"+name {
				t.Errorf("%s: lockfile %q", name, p.Lockfile)
			}
		}
		if strings.Join(got, " ") != strings.Join(c.want, " ") {
			t.Errorf("%s: got %v, want %v", name, got, c.want)
		}
		if !IsReadableLock("sub/" + name) {
			t.Errorf("%s is not readable", name)
		}
	}
	if IsReadableLock("package.json") {
		t.Error("a manifest is a lockfile")
	}
	if _, err := ParseLock("package-lock.json", []byte("{")); err == nil {
		t.Error("a broken lockfile parsed")
	}
	if _, err := ParseLock("pnpm-lock.yaml", []byte("packages: [")); err == nil {
		t.Error("a broken pnpm lockfile parsed")
	}
	if _, err := ParseLock("Pipfile", nil); err == nil {
		t.Error("an unknown file parsed")
	}
	if LookalikeEcosystem(EcoNpm) != Npm || LookalikeEcosystem(EcoGo) != "" {
		t.Error("look-alike ecosystems")
	}
}
