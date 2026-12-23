package items

import (
	"errors"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v4"
)

// Editing keeps the comments and the layout of a YAML file: the file is read as a node tree, changed in place and
// written back with the vault's style (two-space indentation, indented sequences, no line wrapping).

func dumpNode(n *yaml.Node) ([]byte, error) {
	return yaml.Dump(n, yaml.WithIndent(2), yaml.WithCompactSeqIndent(false), yaml.WithLineWidth(-1))
}

func loadNode(data []byte) (*yaml.Node, error) {
	var doc yaml.Node
	if err := yaml.Load(data, &doc); err != nil {
		return nil, err
	}
	return &doc, nil
}

// root returns the top node of a document; an empty document becomes the given kind.
func root(doc *yaml.Node, kind yaml.Kind) *yaml.Node {
	if doc.Kind == yaml.DocumentNode && len(doc.Content) == 1 {
		return doc.Content[0]
	}
	n := &yaml.Node{Kind: kind}
	if kind == yaml.SequenceNode {
		n.Tag = "!!seq"
	} else {
		n.Tag = "!!map"
	}
	doc.Kind = yaml.DocumentNode
	doc.Content = []*yaml.Node{n}
	return n
}

// value returns the value of key in a mapping node, or nil.
func value(m *yaml.Node, key string) *yaml.Node {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

// set sets key to v in a mapping node, appending the key when it is missing.
func set(m *yaml.Node, key string, v *yaml.Node) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content[i+1] = v
			return
		}
	}
	m.Content = append(m.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, v)
}

func toNode(v any) (*yaml.Node, error) {
	b, err := yaml.Dump(v)
	if err != nil {
		return nil, err
	}
	doc, err := loadNode(b)
	if err != nil {
		return nil, err
	}
	return doc.Content[0], nil
}

// Str is a plain string node, quoted when it would otherwise read as another type.
func Str(s string) *yaml.Node {
	n := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: s}
	if s == "" || strings.ContainsAny(s, ":#{}[],&*!|>'\"%@`\n") || s != strings.TrimSpace(s) || looksTyped(s) {
		n.Style = yaml.DoubleQuotedStyle
	}
	return n
}

// looksTyped reports whether a plain scalar would read as a number, a boolean or null.
func looksTyped(s string) bool {
	switch strings.ToLower(s) {
	case "true", "false", "null", "~", "yes", "no", "on", "off", "y", "n":
		return true
	}
	if _, err := strconv.ParseFloat(s, 64); err == nil {
		return true
	}
	return strings.HasPrefix(s, "-") || strings.HasPrefix(s, "?")
}

// StrList is a flow sequence of strings.
func StrList(l []string) *yaml.Node {
	n := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Style: yaml.FlowStyle}
	for _, s := range l {
		n.Content = append(n.Content, Str(s))
	}
	return n
}

// ErrNotFound reports that an edit's anchor (a phase, an epic, a register entry) does not exist.
var ErrNotFound = errors.New("not found")

// AddPhase appends a phase to a plan's roadmap.
func AddPhase(planYAML []byte, ph Phase) ([]byte, error) {
	doc, err := loadNode(planYAML)
	if err != nil {
		return nil, err
	}
	m := root(doc, yaml.MappingNode)
	road := value(m, "roadmap")
	if road == nil || road.Kind != yaml.SequenceNode {
		road = &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
		set(m, "roadmap", road)
	}
	road.Style = 0
	n := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	set(n, "phase", Str(ph.Phase))
	set(n, "title", Str(ph.Title))
	if ph.Goal != "" {
		set(n, "goal", Str(ph.Goal))
	}
	exits := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	for _, e := range ph.ExitCriteria {
		q := Str(e)
		q.Style = yaml.DoubleQuotedStyle
		exits.Content = append(exits.Content, q)
	}
	if len(exits.Content) == 0 {
		exits.Style = yaml.FlowStyle
	}
	set(n, "exit_criteria", exits)
	epics := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	for _, ep := range ph.Epics {
		epics.Content = append(epics.Content, epicNode(ep))
	}
	if len(epics.Content) == 0 {
		epics.Style = yaml.FlowStyle
	}
	set(n, "epics", epics)
	road.Content = append(road.Content, n)
	return dumpNode(doc)
}

func epicNode(ep Epic) *yaml.Node {
	n := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Style: yaml.FlowStyle}
	set(n, "epic", Str(ep.Epic))
	set(n, "title", Str(ep.Title))
	set(n, "features", StrList(ep.Features))
	return n
}

// AddEpic appends an epic to a phase of a plan.
func AddEpic(planYAML []byte, phase string, ep Epic) ([]byte, error) {
	doc, err := loadNode(planYAML)
	if err != nil {
		return nil, err
	}
	for _, ph := range seq(value(root(doc, yaml.MappingNode), "roadmap")) {
		if v := value(ph, "phase"); v != nil && v.Value == phase {
			epics := value(ph, "epics")
			if epics == nil || epics.Kind != yaml.SequenceNode {
				epics = &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
				set(ph, "epics", epics)
			}
			epics.Style = 0
			epics.Content = append(epics.Content, epicNode(ep))
			return dumpNode(doc)
		}
	}
	return nil, ErrNotFound
}

// AddFeature appends a feature to an epic of a plan.
func AddFeature(planYAML []byte, epic, feature string) ([]byte, error) {
	doc, err := loadNode(planYAML)
	if err != nil {
		return nil, err
	}
	for _, ph := range seq(value(root(doc, yaml.MappingNode), "roadmap")) {
		for _, ep := range seq(value(ph, "epics")) {
			if v := value(ep, "epic"); v != nil && v.Value == epic {
				fs := value(ep, "features")
				if fs == nil || fs.Kind != yaml.SequenceNode {
					fs = &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Style: yaml.FlowStyle}
					set(ep, "features", fs)
				}
				fs.Content = append(fs.Content, Str(feature))
				return dumpNode(doc)
			}
		}
	}
	return nil, ErrNotFound
}

func seq(n *yaml.Node) []*yaml.Node {
	if n == nil || n.Kind != yaml.SequenceNode {
		return nil
	}
	return n.Content
}

// AppendEntry appends an entry to a register file (a YAML sequence of mappings). Empty fields are left out.
func AppendEntry(data []byte, entry any) ([]byte, error) {
	doc := &yaml.Node{}
	if t := strings.TrimSpace(string(data)); t != "" && t != "[]" {
		var err error
		if doc, err = loadNode(data); err != nil {
			return nil, err
		}
	}
	s := root(doc, yaml.SequenceNode)
	if s.Kind != yaml.SequenceNode {
		return nil, errors.New("the register is not a list of entries")
	}
	s.Style = 0
	n, err := toNode(entry)
	if err != nil {
		return nil, err
	}
	s.Content = append(s.Content, n)
	return dumpNode(doc)
}

// UpdateEntry sets fields of the register entry with the identifier id. A nil value removes nothing; values are
// strings or string lists.
func UpdateEntry(data []byte, id string, fields map[string]any) ([]byte, error) {
	doc, err := loadNode(data)
	if err != nil {
		return nil, err
	}
	for _, e := range seq(root(doc, yaml.SequenceNode)) {
		if v := value(e, "id"); v != nil && v.Value == id {
			for _, k := range sortedKeys(fields) {
				switch x := fields[k].(type) {
				case string:
					set(e, k, Str(x))
				case []string:
					set(e, k, StrList(x))
				}
			}
			return dumpNode(doc)
		}
	}
	return nil, ErrNotFound
}

// SetWorkflow sets a plan's workflow and workflow_reason, placed right after mode when they are new, keeping the
// rest of the file and its comments.
func SetWorkflow(planYAML []byte, workflow, reason string) ([]byte, error) {
	doc, err := loadNode(planYAML)
	if err != nil {
		return nil, err
	}
	m := root(doc, yaml.MappingNode)
	if m == nil {
		return nil, ErrNotFound
	}
	r := Str(reason)
	r.Style = yaml.DoubleQuotedStyle
	if value(m, "workflow") != nil || value(m, "workflow_reason") != nil {
		set(m, "workflow", Str(workflow))
		set(m, "workflow_reason", r)
		return dumpNode(doc)
	}
	at := len(m.Content)
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == "mode" {
			at = i + 2
		}
	}
	key := func(k string) *yaml.Node { return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: k} }
	ins := []*yaml.Node{key("workflow"), Str(workflow), key("workflow_reason"), r}
	m.Content = append(m.Content[:at], append(ins, m.Content[at:]...)...)
	return dumpNode(doc)
}
