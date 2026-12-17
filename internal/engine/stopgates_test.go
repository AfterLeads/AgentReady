package engine

import "testing"

func TestPluginFormatFollowsOpenCodesMajorVersion(t *testing.T) {
	for in, want := range map[string]string{
		"1.14.2\n":         "1",
		"opencode 0.15.3":  "",
		"v2.0.1":           "2",
		"opencode 3.1.0\n": "2",
		"":                 "",
		"unknown":          "",
	} {
		if got := pluginFormat(in); got != want {
			t.Errorf("pluginFormat(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLogTailKeepsTheLastLines(t *testing.T) {
	if got := logTail("a\r\n\r\nb\nc  \n", 2); got != "    b\n    c" {
		t.Fatalf("%q", got)
	}
}
