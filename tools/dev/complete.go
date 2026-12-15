package main

import (
	"errors"
	"sort"
	"strings"

	"github.com/afterleads/agentready/internal/cli"
	"github.com/afterleads/agentready/internal/config"
	"github.com/afterleads/agentready/internal/eventlog"
	"github.com/afterleads/agentready/internal/state"
)

// sources is what the reference is generated from. Tests replace parts of it to prove that a gap is caught.
type sources struct {
	commands    []*cli.Command
	undescribed func() (missing, stale []string)
	reduced     []string
	documented  []string
	doc         func(string) (eventlog.TypeDoc, bool)
	schemas     []schemaDoc
	fields      map[string]string
}

func liveSources() sources {
	return sources{
		commands:    cli.Commands(),
		undescribed: config.Undocumented,
		reduced:     state.EventTypes(),
		documented:  eventlog.Documented(),
		doc:         eventlog.Doc,
		schemas:     schemaDocs(),
		fields:      fieldDescriptions,
	}
}

// gaps lists everything the generated reference would leave out: a command without a purpose line or two examples,
// a configuration key without a description, an event type that is applied to state but not documented, and a
// field of a generated JSON Schema without a description.
func gaps(s sources) []string {
	var out []string
	for _, c := range s.commands {
		if strings.TrimSpace(c.Summary) == "" {
			out = append(out, "command '"+c.Path+"' has no purpose line")
		}
		if !c.Hidden && len(c.Examples) < 2 {
			out = append(out, "command '"+c.Path+"' needs at least two examples")
		}
	}
	missing, stale := s.undescribed()
	for _, k := range missing {
		out = append(out, "configuration key "+k+" has no description")
	}
	for _, k := range stale {
		out = append(out, "description for "+k+" names a key that no longer exists")
	}
	documented := map[string]bool{}
	for _, t := range s.documented {
		documented[t] = true
		if d, ok := s.doc(t); !ok || strings.TrimSpace(d.Summary) == "" {
			out = append(out, "event type "+t+" has no meaning")
		}
	}
	for _, t := range s.reduced {
		if !documented[t] {
			out = append(out, "event type "+t+" is not documented")
		}
	}
	out = append(out, schemaGaps(s.schemas, s.fields)...)
	sort.Strings(out)
	return out
}

func completeness(s sources) error {
	if g := gaps(s); len(g) > 0 {
		return errors.New("the reference would be incomplete:\n     " + strings.Join(g, "\n     "))
	}
	return nil
}
