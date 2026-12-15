package verify_test

import (
	"reflect"
	"testing"

	"github.com/afterleads/agentready/internal/verify"
)

func TestAR_AC_04301_TheDocumentationGateReportsABrokenRelativeLinkAndAMissingAnchor(t *testing.T) {
	docs := map[string][]byte{
		"README.md": []byte("# AgentReady\n\nSee [the guide](docs/guide.md), [its setup](docs/guide.md#set-up-a-project) and\n" +
			"[a missing part](docs/guide.md#uninstall). [Gone](docs/missing.md) and [up](../outside.md).\n" +
			"[The licence](LICENSE), [the site](https://example.com/x.md), [mail](mailto:a@b.c) and [here](#agentready).\n" +
			"```sh\n[not a link](nowhere.md)\n```\n`[code](nowhere.md)`\n"),
		"docs/guide.md": []byte("# Guide\n\n## Set up a project\n\n## Set up a project\n\n<a id=\"legacy\"></a>\n\n" +
			"Back to [the start](../README.md#agentready), [the repeat](#set-up-a-project-1), [the old name](#legacy),\n" +
			"[an image](img/flow.svg \"Flow\") and [a reference][ref].\n\n[ref]: ./guide.md#nowhere\n"),
	}
	exists := func(p string) bool { return p == "LICENSE" }
	got := verify.DocLinks(docs, exists)
	var lines []string
	for _, b := range got {
		lines = append(lines, b.String())
	}
	want := []string{
		"README.md:4: docs/guide.md#uninstall: no heading or anchor #uninstall in docs/guide.md",
		"README.md:4: docs/missing.md: no file docs/missing.md",
		"README.md:4: ../outside.md: points outside the repository",
		"docs/guide.md:10: img/flow.svg: no file docs/img/flow.svg",
		"docs/guide.md:12: ./guide.md#nowhere: no heading or anchor #nowhere in docs/guide.md",
	}
	if !reflect.DeepEqual(lines, want) {
		t.Fatalf("broken links\n got %q\nwant %q", lines, want)
	}
}

func TestSlugFollowsGitHub(t *testing.T) {
	for in, want := range map[string]string{
		"Set up a project":              "set-up-a-project",
		"`agentready verify` — gates":   "agentready-verify--gates",
		"What's new in 1.2?":            "whats-new-in-12",
		"[Links](x.md) and <b>bold</b>": "links-and-bold",
		"Arabic العربية":                "arabic-العربية",
	} {
		if got := verify.Slug(in); got != want {
			t.Errorf("Slug(%q) = %q, want %q", in, got, want)
		}
	}
}
