package main

import (
	"bytes"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/cli"
	"github.com/afterleads/agentready/internal/eventlog"
)

func TestAR_AC_00201_TheGeneratorRefusesAnUndocumentedCommandKeyEventOrSchemaField(t *testing.T) {
	if g := gaps(liveSources()); len(g) > 0 {
		t.Fatalf("the live sources have gaps:\n%s", strings.Join(g, "\n"))
	}
	cases := map[string]func(s *sources){
		"command 'ghost' has no purpose line": func(s *sources) {
			s.commands = append(slices.Clone(s.commands), &cli.Command{Path: "ghost", Examples: []string{"agentready ghost", "agentready ghost -h"}})
		},
		"command 'lonely' needs at least two examples": func(s *sources) {
			s.commands = append(slices.Clone(s.commands), &cli.Command{Path: "lonely", Summary: "Do one thing", Examples: []string{"agentready lonely"}})
		},
		"configuration key git.ghost has no description": func(s *sources) {
			s.undescribed = func() ([]string, []string) { return []string{"git.ghost"}, nil }
		},
		"description for old.key names a key that no longer exists": func(s *sources) {
			s.undescribed = func() ([]string, []string) { return nil, []string{"old.key"} }
		},
		"event type ghost.happened is not documented": func(s *sources) {
			s.reduced = append(slices.Clone(s.reduced), "ghost.happened")
		},
		"event type blank.event has no meaning": func(s *sources) {
			s.documented = append(slices.Clone(s.documented), "blank.event")
			live := s.doc
			s.doc = func(t string) (eventlog.TypeDoc, bool) {
				if t == "blank.event" {
					return eventlog.TypeDoc{}, true
				}
				return live(t)
			}
		},
		"schema field Envelope.ok (docs/reference/schemas/envelope.json) has no description": func(s *sources) {
			s.fields = map[string]string{}
			for k, v := range fieldDescriptions {
				if k != "Envelope.ok" {
					s.fields[k] = v
				}
			}
		},
	}
	for want, spoil := range cases {
		s := liveSources()
		spoil(&s)
		err := completeness(s)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("want a refusal naming %q, got %v", want, err)
		}
	}
}

func TestAR_AC_12051_EveryCommandHasHelpAndTheReferenceIsCurrent(t *testing.T) {
	for _, c := range cli.Commands() {
		var out bytes.Buffer
		args := append(strings.Fields(c.Path), "-h")
		cli.Main(args, cli.IO{Stdin: strings.NewReader(""), Stdout: &out, Stderr: &out,
			IsTTY: func() bool { return false }, Getenv: func(string) string { return "" }})
		help := out.String()
		if !strings.Contains(help, c.Summary) {
			t.Errorf("%s -h does not show its purpose line %q", c.Path, c.Summary)
		}
		if c.Hidden {
			continue
		}
		shown := 0
		for _, e := range c.Examples {
			if strings.Contains(help, e) {
				shown++
			}
		}
		if shown < 2 {
			t.Errorf("%s -h shows %d examples, want at least two", c.Path, shown)
		}
	}
	t.Chdir("../..")
	if err := genCheck(); err != nil {
		t.Fatal(err)
	}
}

func TestEnvelopeSchemaMatchesRealOutput(t *testing.T) {
	var schema struct {
		Properties map[string]any `json:"properties"`
		Required   []string       `json:"required"`
	}
	if err := json.Unmarshal([]byte(schemaGenerator(schemaDocs()[0])()), &schema); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"--json", "version"}, {"--json", "frobnicate"}} {
		var out bytes.Buffer
		cli.Main(args, cli.IO{Stdin: strings.NewReader(""), Stdout: &out, Stderr: os.Stderr,
			IsTTY: func() bool { return false }, Getenv: func(string) string { return "" }})
		var got map[string]any
		if err := json.Unmarshal(out.Bytes(), &got); err != nil {
			t.Fatal(err, out.String())
		}
		for _, k := range schema.Required {
			if _, ok := got[k]; !ok {
				t.Errorf("%v: output lacks required %q", args, k)
			}
		}
		for k := range got {
			if _, ok := schema.Properties[k]; !ok {
				t.Errorf("%v: output has %q, which the schema does not allow", args, k)
			}
		}
	}
}
