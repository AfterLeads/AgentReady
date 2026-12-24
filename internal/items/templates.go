package items

import (
	"bytes"
	"embed"
	"encoding/json"
	"io/fs"
	"path"
	"path/filepath"
	"strings"

	"github.com/afterleads/agentready/internal/platform"
)

//go:embed templates
var builtin embed.FS

// OverrideDir is where a project overrides a template: kit/overrides/templates/<name>, or
// kit/overrides/templates/<project-type>/<name> for one project type.
const OverrideDir = "kit/overrides/templates"

// Template returns the text of a scaffolding template and where it came from. The project's override wins over the
// built-in template; a template for one of the project's types wins over the general one.
func Template(vaultDir string, projectTypes []string, name string) (text, source string, err error) {
	var tries []string
	for _, t := range projectTypes {
		tries = append(tries, OverrideDir+"/"+t+"/"+name)
	}
	tries = append(tries, OverrideDir+"/"+name)
	for _, rel := range tries {
		p := filepath.Join(vaultDir, filepath.FromSlash(rel))
		if platform.Exists(p) {
			b, err := platform.ReadFile(p, maxItemBytes)
			if err != nil {
				return "", "", err
			}
			return string(platform.Normalise(b)), rel, nil
		}
	}
	for _, t := range projectTypes {
		if b, err := fs.ReadFile(builtin, path.Join("templates", t, name)); err == nil {
			return string(b), "built-in " + t + "/" + name, nil
		}
	}
	b, err := fs.ReadFile(builtin, path.Join("templates", name))
	if err != nil {
		return "", "", err
	}
	return string(b), "built-in " + name, nil
}

// BuiltinTemplates lists the names of the built-in templates, for documentation and `kit export`.
func BuiltinTemplates() []string {
	var out []string
	_ = fs.WalkDir(builtin, "templates", func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			out = append(out, strings.TrimPrefix(p, "templates/"))
		}
		return nil
	})
	return out
}

// Render replaces every {{key}} of a template.
func Render(tpl string, vals map[string]string) string {
	for k, v := range vals {
		tpl = strings.ReplaceAll(tpl, "{{"+k+"}}", v)
	}
	return tpl
}

// Q writes s as a YAML double-quoted scalar, safe for any text. <, > and & stay as they are, so that a placeholder
// such as "<the system shall …>" reads in the file as it was written.
func Q(s string) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	return strings.TrimSuffix(b.String(), "\n")
}

// QList writes a list of identifiers as a YAML flow sequence.
func QList(ids []string) string {
	if len(ids) == 0 {
		return "[]"
	}
	q := make([]string, len(ids))
	for i, id := range ids {
		q[i] = Q(id)
	}
	return "[" + strings.Join(q, ", ") + "]"
}
