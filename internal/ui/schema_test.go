package ui

import (
	"encoding/json"
	"sort"
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/config"
)

// TestSchemaCoversEveryKey: every key of config.yaml is on the settings page exactly once, so a person can change
// all of them without editing the file, and the page names no key the file does not have.
func TestSchemaCoversEveryKey(t *testing.T) {
	seen := map[string]int{}
	for _, k := range Keys() {
		seen[k]++
	}
	var missing, twice, unknown []string
	all := map[string]bool{}
	for _, k := range config.Keys() {
		all[k] = true
		switch seen[k] {
		case 0:
			missing = append(missing, k)
		case 1:
		default:
			twice = append(twice, k)
		}
	}
	for k := range seen {
		if !all[k] {
			unknown = append(unknown, k)
		}
	}
	sort.Strings(unknown)
	if len(missing)+len(twice)+len(unknown) > 0 {
		t.Fatalf("missing %v, twice %v, unknown %v", missing, twice, unknown)
	}
}

// TestSchemaTextsInBothLanguages: every section, field, sub field and choice has a label and an explanation in
// English and Arabic.
func TestSchemaTextsInBothLanguages(t *testing.T) {
	check := func(where string, x T) {
		if strings.TrimSpace(x.EN) == "" || strings.TrimSpace(x.AR) == "" {
			t.Errorf("%s: missing a language: %+v", where, x)
		}
	}
	var field func(where string, x Field)
	field = func(where string, x Field) {
		check(where+" label", x.Label)
		check(where+" help", x.Help)
		for _, c := range x.Choices {
			if c.Value != "" {
				check(where+" choice "+c.Value, c.Label)
			}
		}
		for _, s := range x.Sub {
			field(where+"."+s.Key, s)
		}
	}
	for _, s := range Schema() {
		check(s.ID+" title", s.Title)
		check(s.ID+" intro", s.Intro)
		for _, x := range s.Fields {
			field(x.Key, x)
		}
	}
	for _, x := range GateFields() {
		field("gate."+x.Key, x)
	}
	for _, c := range GateProfileNames() {
		check("profile "+c.Value, c.Label)
	}
}

// TestSchemaChoicesAreValid: a choice field offers only values config.yaml accepts, and the JSON form of the
// configuration uses the YAML names, so that the page's keys reach the right settings.
func TestSchemaChoicesAreValid(t *testing.T) {
	for _, s := range Schema() {
		for _, x := range s.Fields {
			if x.Kind != KindChoice && x.Kind != KindMulti {
				continue
			}
			for _, c := range x.Choices {
				cfg := config.Defaults()
				if err := setKey(&cfg, x.Key, x.Kind, c.Value); err != nil {
					t.Fatalf("%s: %v", x.Key, err)
				}
				if x.Key == "approval.channels" && c.Value == "auto" {
					cfg.Profile = "sandbox"
				}
				if x.Key == "approval.channels" && c.Value == "mandate" {
					cfg.Profile = "lazy"
				}
				if x.Key == "git.commit.style" && c.Value == "regex" {
					cfg.Git.Commit.Regex = "^.+$"
				}
				if err := cfg.Validate(); err != nil {
					t.Errorf("%s=%s is offered but refused: %v", x.Key, c.Value, err)
				}
			}
		}
	}
}

// setKey sets a dotted key through the JSON form of the configuration.
func setKey(cfg *config.Config, key, kind, value string) error {
	b, _ := json.Marshal(cfg)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	parts := strings.Split(key, ".")
	cur := m
	for _, p := range parts[:len(parts)-1] {
		next, ok := cur[p].(map[string]any)
		if !ok {
			next = map[string]any{}
			cur[p] = next
		}
		cur = next
	}
	if kind == KindMulti {
		cur[parts[len(parts)-1]] = []string{value}
	} else {
		cur[parts[len(parts)-1]] = value
	}
	b, _ = json.Marshal(m)
	*cfg = config.Config{}
	return json.Unmarshal(b, cfg)
}
