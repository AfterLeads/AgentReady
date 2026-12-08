package cli

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/AfterLeads/AgentReady/assets/messages"
	"github.com/AfterLeads/AgentReady/internal/brand"
	"github.com/AfterLeads/AgentReady/internal/core"
	"go.yaml.in/yaml/v4"
)

// The codes of the failures that reach the command line without a code of their own, from the
// packages that only name an exit code: one for the vault and the configuration, one for a defect.
const (
	codeInvalid  = "AR-E3001"
	codeInternal = "AR-E0001"
)

// genericCode names the catalog code of a failure that carries none, by its exit code. A category
// missing here has no such failure: a failure of it that names no code is a defect of the engine.
var genericCode = map[int]string{core.ExitConfigInvalid: codeInvalid, core.ExitInternal: codeInternal}

// message is one entry of the message catalog (02 §9): the stable code, its category and the
// three parts of the text, each a template over the details of the failure.
type message struct {
	Code     string `yaml:"code"`
	Category string `yaml:"category"`
	What     string `yaml:"what"`
	Why      string `yaml:"why"`
	Todo     string `yaml:"do"`
}

// catalogFile is the shape of the catalog file.
type catalogFile struct {
	Messages []message `yaml:"messages"`
}

type catalog map[string]message

var (
	codePattern   = regexp.MustCompile(`^AR-E([0-9]{4})$`)
	placeholder   = regexp.MustCompile(`\{([a-z][a-z0-9_]*)\}`)
	anyBrace      = regexp.MustCompile(`[{}]`)
	commandToCopy = regexp.MustCompile("`[^`\n]+`")
	codeInSource  = regexp.MustCompile(`\bAR-E[0-9]{4}\b`)
)

// readCatalog reads a catalog and returns its entries by code with the problems the lint finds in
// it (AR-NFR-0015): a code that is not AR-E and four digits or is listed twice or out of order, a
// category other than the one the first digit of its code names, a part that is missing or empty,
// a "what to do" without a command to copy (AR-REQ-1204), a brace that is no placeholder.
func readCatalog(raw []byte) (catalog, []string) {
	var file catalogFile
	decoder := yaml.NewDecoder(bytes.NewReader(raw))
	decoder.KnownFields(true)
	if err := decoder.Decode(&file); err != nil {
		return nil, []string{"the catalog does not read as one: " + firstLine(err.Error())}
	}
	var problems []string
	entries := catalog{}
	last := ""
	for _, m := range file.Messages {
		digits := codePattern.FindStringSubmatch(m.Code)
		if digits == nil {
			problems = append(problems, fmt.Sprintf("code %q: a code is AR-E and four digits", m.Code))
			continue
		}
		if _, twice := entries[m.Code]; twice {
			problems = append(problems, fmt.Sprintf("code %s is listed twice", m.Code))
			continue
		}
		if last != "" && m.Code <= last {
			problems = append(problems, fmt.Sprintf("code %s is out of the order of the codes (after %s)", m.Code, last))
		}
		last = m.Code
		exit, _ := strconv.Atoi(digits[1][:1])
		if exit == 0 {
			exit = core.ExitInternal
		}
		if m.Category != core.Category(exit) {
			problems = append(problems, fmt.Sprintf("code %s: the category is %q; the first digit of the code names %q",
				m.Code, m.Category, core.Category(exit)))
		}
		for _, part := range []struct{ name, text string }{{"what", m.What}, {"why", m.Why}, {"do", m.Todo}} {
			if strings.TrimSpace(part.text) == "" {
				problems = append(problems, fmt.Sprintf("code %s: the %s part is missing", m.Code, part.name))
			} else if rest := placeholder.ReplaceAllString(part.text, ""); anyBrace.MatchString(rest) {
				problems = append(problems, fmt.Sprintf("code %s: a brace in the %s part is no placeholder; write {name}", m.Code, part.name))
			} else if part.name == "do" && !commandToCopy.MatchString(part.text) {
				problems = append(problems, fmt.Sprintf("code %s: the do part names no command to copy", m.Code))
			}
		}
		entries[m.Code] = m
	}
	return entries, problems
}

// lintCatalog is the message catalog lint over one catalog text (AR-NFR-0015).
func lintCatalog(raw []byte) []string {
	entries, problems := readCatalog(raw)
	if len(problems) > 0 {
		return problems
	}
	if len(entries) == 0 {
		return []string{"the catalog has no entry"}
	}
	return nil
}

// LintCatalog lints the catalog the engine ships with: its entries, and that every code the engine
// uses is in it and every code in it is used. It reads the sources of the module from its root.
func LintCatalog() ([]string, error) {
	entries, problems := readCatalog([]byte(messages.Catalog))
	if len(entries) == 0 {
		problems = append(problems, "the catalog has no entry")
	}
	root, err := repoRoot()
	if err != nil {
		return nil, err
	}
	used, err := usedCodes(root)
	if err != nil {
		return nil, err
	}
	for code := range used {
		if _, ok := entries[code]; !ok {
			problems = append(problems, "code "+code+" is used by the engine and is not in the catalog")
		}
	}
	for code := range entries {
		if !used[code] {
			problems = append(problems, "code "+code+" is in the catalog and nothing in the engine uses it")
		}
	}
	sort.Strings(problems)
	return problems, nil
}

// repoRoot is the folder of the module: the nearest upward that holds go.mod.
func repoRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("go.mod is in none of %s and its parents", dir)
		}
		dir = parent
	}
}

// usedCodes collects every catalog code the engine's own code names, outside its tests: under
// internal, cmd and assets.
func usedCodes(root string) (map[string]bool, error) {
	used := map[string]bool{}
	for _, dir := range []string{"internal", "cmd", "assets"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			for _, code := range codeInSource.FindAllString(string(raw), -1) {
				used[code] = true
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return used, nil
}

// describe gives a failure the three parts of its message, written from its details: what the
// operation reported is the detail "message", what it attempted the detail "operation". A failure
// that names no code of the catalog takes the one of its category; a failure of a category the
// catalog has no such code for is a defect — it takes the code and the exit code of one.
func (c catalog) describe(e *core.Error) {
	details := detailsOf(e)
	id := e.ID
	if _, ok := c[id]; !ok {
		id = genericCode[e.Code]
		if _, ok := c[id]; !ok {
			id = codeInternal
			e.Code = core.ExitInternal
			details["message"] = "the engine could not name this failure (" + e.Op + ": " + e.Msg + ")"
		}
	}
	m, ok := c[id]
	if !ok {
		return // a catalog without the entry of a defect: the failure is printed as it is
	}
	e.ID = id
	e.Details = details
	e.Describe(render(m.What, details), render(m.Why, details), render(m.Todo, details))
}

// detailsOf returns the details of a failure with what every message can name: the message of the
// operation — with its file location when it has one — and the operation.
func detailsOf(e *core.Error) map[string]any {
	details := map[string]any{}
	for key, value := range e.Details {
		details[key] = value
	}
	text := e.Msg
	if e.File != "" {
		text = e.Error()
	}
	if _, ok := details["message"]; !ok && text != "" {
		details["message"] = text
	}
	if _, ok := details["operation"]; !ok && e.Op != "" {
		details["operation"] = e.Op
	}
	// Product naming defaults come from internal/brand so every refusal follows a rename (AR-REQ-0117).
	if _, ok := details["binary"]; !ok {
		details["binary"] = brand.Binary()
	}
	if _, ok := details["vault_dir"]; !ok {
		details["vault_dir"] = brand.VaultDir()
	}
	if _, ok := details["product"]; !ok {
		details["product"] = brand.DisplayName()
	}
	return details
}

// render writes a part of a message from the details. A placeholder nothing fills stays as it is:
// it shows what belongs there and never makes a command with a hole in it.
func render(text string, details map[string]any) string {
	return placeholder.ReplaceAllStringFunc(text, func(p string) string {
		value, ok := details[p[1:len(p)-1]]
		if !ok || value == nil {
			return p
		}
		if s, ok := value.(string); ok {
			return s
		}
		return fmt.Sprint(value)
	})
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}
