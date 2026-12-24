package checks

import (
	"strings"
	"testing"
)

const safeWorkflow = `name: ci
on: [push, pull_request]
permissions:
  contents: read
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@11bd71901bbe5b1630ceea73d27597364c9af683
        with:
          persist-credentials: false
      - uses: ./.github/actions/setup
      - run: echo "PR ${{ github.event.pull_request.number }} at ${{ github.sha }}"
      - env:
          TITLE: ${{ github.event.pull_request.title }}
        run: echo "$TITLE"
`

const riskyWorkflow = `name: triage
on:
  pull_request_target:
    types: [opened]
jobs:
  label:
    runs-on: ubuntu-latest
    permissions: write-all
    steps:
      - uses: actions/checkout@v4
        with:
          ref: ${{ github.event.pull_request.head.sha }}
      - run: |
          echo "Title: ${{ github.event.pull_request.title }}"
      - uses: actions/github-script@60a0d83039c74a4aee543508d2ffcb1c3799cdea
        with:
          script: console.log("${{ github.event.comment.body }}")
  other:
    uses: org/repo/.github/workflows/x.yml@main
`

func TestAR_AC_01327_WorkflowsFindsRiskyGitHubActions(t *testing.T) {
	src := mem{".github/workflows/ci.yml": safeWorkflow, ".github/workflows/triage.yaml": riskyWorkflow,
		"docs/example.yml": riskyWorkflow, ".github/workflows/broken.yml": "jobs: [\n"}
	o := defaults()
	o.PinActions = true
	fs := Run(Workflows, src, o)
	var got []string
	for _, f := range fs {
		got = append(got, f.String())
	}
	all := strings.Join(got, "\n")
	for _, want := range []string{
		".github/workflows/broken.yml: unreadable",
		"triage.yaml:8: write-all",
		"triage.yaml:10: unpinned-action: actions/checkout@v4",
		"triage.yaml:10: persist-credentials",
		"triage.yaml:12: untrusted-checkout",
		"triage.yaml:13: script-injection",
		"triage.yaml:17: script-injection",
		"triage.yaml:18: permissions: job other",
		"triage.yaml:19: unpinned-action: org/repo/.github/workflows/x.yml@main",
	} {
		if !strings.Contains(all, want) {
			t.Errorf("missing %q in\n%s", want, all)
		}
	}
	if strings.Contains(all, "ci.yml") || strings.Contains(all, "docs/") {
		t.Errorf("a safe workflow or a file outside .github/workflows was reported:\n%s", all)
	}
	o.PinActions = false
	if all := Run(Workflows, src, o); strings.Contains(findingsText(all), "unpinned-action") {
		t.Errorf("pin_actions off still asks for pins")
	}
}

func findingsText(fs []Finding) string {
	var out []string
	for _, f := range fs {
		out = append(out, f.String())
	}
	return strings.Join(out, "\n")
}

// TestWorkflowsFindsTheWholeEventAndIndexedFields: the whole event in a script (toJSON(github.event)) and fields read
// with an index (github.event['issue']['title']) are as untrusted as a dotted field; event_name and numbers are not.
func TestWorkflowsFindsTheWholeEventAndIndexedFields(t *testing.T) {
	for expr, want := range map[string]bool{
		"toJSON(github.event)":                   true,
		"github.event['issue']['title']":         true,
		`github.event["comment"]["body"]`:        true,
		"github.event.issue.title":               true,
		"github.event_name":                      false,
		"github.event_path":                      false,
		"github.event.pull_request.number":       false,
		"github.event.pull_request.head.sha":     false,
		"github.event.number == 1 && github.sha": false,
	} {
		if got := untrusted(expr); got != want {
			t.Errorf("untrusted(%q) = %v, want %v", expr, got, want)
		}
	}
}
