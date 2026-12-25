package brand

import (
	"runtime/debug"
	"testing"
)

// The release archives carry an injected version. 'go install' injects none, so the tag it built counts there.
func TestVersionOf(t *testing.T) {
	const pseudo = "v1.0.2-0.20261223163304-56b1a1bb1d27"
	for _, c := range []struct{ injected, path, built, want string }{
		{devVersion, module, "v1.1.0", "1.1.0"},                // go install …@latest, or a build at the tag
		{"1.1.0", module, "v1.0.0", "1.1.0"},                   // a release archive
		{devVersion, module, pseudo, devVersion},               // go install …@main
		{devVersion, module, "v1.1.0+dirty", devVersion},       // the tag with local changes
		{devVersion, module, "v1.1.0-rc.1", devVersion},        // a candidate
		{devVersion, module, "(devel)", devVersion},            // go run
		{devVersion, "example.com/else", "v3.0.0", devVersion}, // built into another program
	} {
		info := &debug.BuildInfo{Main: debug.Module{Path: c.path, Version: c.built}}
		if got := versionOf(c.injected, info); got != c.want {
			t.Errorf("%s built as %s@%s: %s, want %s", c.injected, c.path, c.built, got, c.want)
		}
	}
}
