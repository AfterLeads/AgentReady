package detect

import (
	"embed"
	"encoding/json"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"go.yaml.in/yaml/v4"

	"github.com/afterleads/agentready/internal/config"
	"github.com/afterleads/agentready/internal/platform"
)

//go:embed signatures/*.yaml
var signatureFiles embed.FS

// Probe is one test of a signature. Exactly one field is set.
type Probe struct {
	File     string    `yaml:"file,omitempty" json:"file,omitempty"`         // a file matching this glob exists
	Dir      string    `yaml:"dir,omitempty" json:"dir,omitempty"`           // this directory exists
	Contains *Contains `yaml:"contains,omitempty" json:"contains,omitempty"` // a file contains a text
	JSON     *JSONKey  `yaml:"json,omitempty" json:"json,omitempty"`         // a JSON file has a key (dotted path)
}

// Contains probes a file's content.
type Contains struct {
	File string `yaml:"file" json:"file"` // a path, or a glob: any matching file
	Text string `yaml:"text" json:"text"`
}

// JSONKey probes a key of a JSON file.
type JSONKey struct {
	File string `yaml:"file" json:"file"`
	Key  string `yaml:"key" json:"key"`
}

// Facts are what a matching signature contributes.
type Facts struct {
	Languages      []string `yaml:"languages,omitempty" json:"languages,omitempty"`
	Types          []string `yaml:"types,omitempty" json:"types,omitempty"`
	PackageManager string   `yaml:"package_manager,omitempty" json:"package_manager,omitempty"`
	CI             bool     `yaml:"ci,omitempty" json:"ci,omitempty"`
	HookManager    string   `yaml:"hook_manager,omitempty" json:"hook_manager,omitempty"`
	AgentConfig    bool     `yaml:"agent_config,omitempty" json:"agent_config,omitempty"` // record each present probe path
}

// GateSpec is a gate proposal; Script limits it to projects whose package.json defines that script.
type GateSpec struct {
	config.Gate `yaml:",inline"`
	Script      string `yaml:"script,omitempty" json:"script,omitempty"`
}

// Signature is one entry of the catalog.
type Signature struct {
	ID    string     `yaml:"id" json:"id"`
	Kind  string     `yaml:"kind" json:"kind"` // type | stack | tool
	All   []Probe    `yaml:"all,omitempty" json:"all,omitempty"`
	Any   []Probe    `yaml:"any,omitempty" json:"any,omitempty"`
	None  []Probe    `yaml:"none,omitempty" json:"none,omitempty"`
	Facts Facts      `yaml:"facts,omitempty" json:"facts,omitempty"`
	Gates []GateSpec `yaml:"gates,omitempty" json:"gates,omitempty"`
}

var (
	catalogOnce sync.Once
	catalog     []Signature
	catalogErr  error
)

// Catalog returns the built-in signatures: stacks, then types, then tools, each file in its own order.
func Catalog() []Signature {
	catalogOnce.Do(func() { catalog, catalogErr = LoadCatalog(signatureFiles) })
	if catalogErr != nil {
		panic("detect: the built-in signature catalog is invalid: " + catalogErr.Error()) // invariant: embedded and checked by TestCatalogIsValid
	}
	return catalog
}

// LoadCatalog reads every signatures/*.yaml file of fsys in the order stacks, types, tools, then the rest by name.
func LoadCatalog(fsys embed.FS) ([]Signature, error) {
	names, err := fsys.ReadDir("signatures")
	if err != nil {
		return nil, err
	}
	rank := map[string]int{"stacks.yaml": 0, "types.yaml": 1, "tools.yaml": 2}
	sort.Slice(names, func(i, j int) bool {
		ri, ok := rank[names[i].Name()]
		if !ok {
			ri = 3
		}
		rj, ok := rank[names[j].Name()]
		if !ok {
			rj = 3
		}
		if ri != rj {
			return ri < rj
		}
		return names[i].Name() < names[j].Name()
	})
	var out []Signature
	for _, n := range names {
		b, err := fsys.ReadFile("signatures/" + n.Name())
		if err != nil {
			return nil, err
		}
		var sigs []Signature
		if err := yaml.Unmarshal(b, &sigs); err != nil {
			return nil, &catalogError{n.Name(), err.Error()}
		}
		for _, sg := range sigs {
			if err := sg.valid(); err != "" {
				return nil, &catalogError{n.Name(), sg.ID + ": " + err}
			}
		}
		out = append(out, sigs...)
	}
	return out, nil
}

type catalogError struct{ file, msg string }

func (e *catalogError) Error() string { return e.file + ": " + e.msg }

func (sg Signature) valid() string {
	switch {
	case sg.ID == "":
		return "no id"
	case sg.Kind != "type" && sg.Kind != "stack" && sg.Kind != "tool":
		return "kind must be type, stack or tool"
	case len(sg.All)+len(sg.Any) == 0:
		return "no all or any probe"
	}
	for _, p := range append(append(append([]Probe{}, sg.All...), sg.Any...), sg.None...) {
		n := 0
		for _, set := range []bool{p.File != "", p.Dir != "", p.Contains != nil, p.JSON != nil} {
			if set {
				n++
			}
		}
		if n != 1 {
			return "a probe sets exactly one of file, dir, contains, json"
		}
	}
	for _, g := range sg.Gates {
		if g.ID == "" || g.Run == "" {
			return "a gate needs an id and run"
		}
	}
	return ""
}

// match reports whether the signature matches root, with the evidence of the first probe that held.
func (sg Signature) match(root string) (string, bool) {
	ev := ""
	for _, p := range sg.All {
		if !p.holds(root) {
			return "", false
		}
		if ev == "" {
			ev = p.String()
		}
	}
	if len(sg.Any) > 0 {
		hit := false
		for _, p := range sg.Any {
			if p.holds(root) {
				hit = true
				if ev == "" {
					ev = p.String()
				}
				break
			}
		}
		if !hit {
			return "", false
		}
	}
	for _, p := range sg.None {
		if p.holds(root) {
			return "", false
		}
	}
	return ev, true
}

// present lists the probe paths of the signature that exist, for facts that name them.
func (sg Signature) present(root string) []string {
	var out []string
	for _, p := range append(append([]Probe{}, sg.All...), sg.Any...) {
		if (p.File != "" || p.Dir != "") && p.holds(root) {
			out = append(out, p.String())
		}
	}
	return out
}

func (p Probe) holds(root string) bool {
	switch {
	case p.File != "":
		if strings.ContainsAny(p.File, "*?[") {
			return glob(root, p.File)
		}
		return exists(root, p.File) && !isDir(root, p.File)
	case p.Dir != "":
		return isDir(root, p.Dir)
	case p.Contains != nil:
		if strings.ContainsAny(p.Contains.File, "*?[") {
			m, _ := filepath.Glob(filepath.Join(root, filepath.FromSlash(p.Contains.File)))
			for _, f := range m {
				if rel, err := filepath.Rel(root, f); err == nil && strings.Contains(read(root, filepath.ToSlash(rel)), p.Contains.Text) {
					return true
				}
			}
			return false
		}
		return strings.Contains(read(root, p.Contains.File), p.Contains.Text)
	case p.JSON != nil:
		var v any
		if json.Unmarshal([]byte(read(root, p.JSON.File)), &v) != nil {
			return false
		}
		for _, k := range strings.Split(p.JSON.Key, ".") {
			m, ok := v.(map[string]any)
			if !ok {
				return false
			}
			if v, ok = m[k]; !ok {
				return false
			}
		}
		return true
	}
	return false
}

// String names the probe in evidence lists.
func (p Probe) String() string {
	switch {
	case p.File != "":
		return p.File
	case p.Dir != "":
		return p.Dir
	case p.Contains != nil:
		return p.Contains.File + " contains " + p.Contains.Text
	case p.JSON != nil:
		return p.JSON.File + " has " + p.JSON.Key
	}
	return ""
}

func isDir(root, rel string) bool {
	return platform.IsDir(filepath.Join(root, filepath.FromSlash(rel)))
}
