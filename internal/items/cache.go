package items

import (
	"bytes"
	"crypto/sha256"
	"encoding/gob"
	"encoding/hex"
	"fmt"
	"io/fs"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"github.com/afterleads/agentready/internal/brand"
	"github.com/afterleads/agentready/internal/platform"
)

// cacheVersion changes when the meaning of a cached Set changes; a change of its shape (fields and types) is caught
// by shape, so an older cache is never decoded into a different Set.
const cacheVersion = 1

// shape describes the Go types of Set, field by field, recursively.
func shape() string {
	var b strings.Builder
	seen := map[reflect.Type]bool{}
	var walk func(t reflect.Type)
	walk = func(t reflect.Type) {
		b.WriteString(t.String())
		if seen[t] {
			return
		}
		seen[t] = true
		switch t.Kind() {
		case reflect.Pointer, reflect.Slice, reflect.Array:
			b.WriteByte('<')
			walk(t.Elem())
			b.WriteByte('>')
		case reflect.Map:
			b.WriteByte('<')
			walk(t.Key())
			b.WriteByte(',')
			walk(t.Elem())
			b.WriteByte('>')
		case reflect.Struct:
			b.WriteByte('{')
			for i := 0; i < t.NumField(); i++ {
				f := t.Field(i)
				b.WriteString(f.Name + " ")
				walk(f.Type)
				b.WriteByte(';')
			}
			b.WriteByte('}')
		}
	}
	walk(reflect.TypeOf(Set{}))
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:8])
}

// RacyWindow is how recent a file may be for the cache to be written: a file changed within the same clock tick as
// it was read could keep its size and modification time, so the cache is only written once every file is older.
const RacyWindow = 2 * time.Second

func init() {
	// Item fields typed any hold what YAML decodes into.
	gob.Register(map[string]any{})
	gob.Register([]any{})
}

type cached struct {
	Version     int
	Engine      string
	Fingerprint string
	Set         *Set
}

// Fingerprint summarises every file Load reads (path, size and modification time) without reading any of them, and
// returns the newest modification time.
func Fingerprint(dir string) (string, time.Time, error) {
	h := sha256.New()
	var newest time.Time
	for _, root := range []string{"specs", PlansDir} {
		base := filepath.Join(dir, root)
		if !platform.Exists(base) {
			fmt.Fprintf(h, "%s absent\n", root)
			continue
		}
		err := platform.Walk(base, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, _ := platform.Rel(dir, p)
			if d.IsDir() {
				fmt.Fprintf(h, "d %s\n", platform.ToSlash(rel))
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			if info.ModTime().After(newest) {
				newest = info.ModTime()
			}
			fmt.Fprintf(h, "f %s %d %d %o\n", platform.ToSlash(rel), info.Size(), info.ModTime().UnixNano(), info.Mode())
			return nil
		})
		if err != nil {
			return "", time.Time{}, err
		}
	}
	return hex.EncodeToString(h.Sum(nil)), newest, nil
}

// LoadCached is Load with a cache of the result in cacheFile (a file the vault's git ignores). The cache is used
// only when the fingerprint of every item file is unchanged; otherwise the items are read again and the cache is
// rewritten, unless a file is so recent that a change could hide in the same clock tick (then the next call writes
// it). A cache that cannot be read or written is ignored: Load's result is the same either way.
func LoadCached(dir, cacheFile string, now time.Time) (*Set, error) {
	fp, newest, err := Fingerprint(dir)
	if err != nil {
		return Load(dir)
	}
	engine := brand.Version + " " + brand.Commit + " " + shape()
	if b, err := platform.ReadFile(cacheFile, 512<<20); err == nil {
		var c cached
		if gob.NewDecoder(bytes.NewReader(b)).Decode(&c) == nil && c.Version == cacheVersion && c.Engine == engine &&
			c.Fingerprint == fp && c.Set != nil {
			c.Set.fill()
			return c.Set, nil
		}
	}
	s, err := Load(dir)
	if err != nil {
		return nil, err
	}
	if now.Sub(newest) > RacyWindow {
		var buf bytes.Buffer
		if gob.NewEncoder(&buf).Encode(cached{Version: cacheVersion, Engine: engine, Fingerprint: fp, Set: s}) == nil {
			if platform.MkdirAll(filepath.Dir(cacheFile)) == nil {
				_ = platform.WriteFile(cacheFile, buf.Bytes(), 0o644)
			}
		}
	}
	return s, nil
}

// fill gives a decoded Set the empty maps and slices gob leaves out, so it equals what Load returns.
func (s *Set) fill() {
	n := newSet()
	if s.Requirements == nil {
		s.Requirements = n.Requirements
	}
	if s.Criteria == nil {
		s.Criteria = n.Criteria
	}
	if s.Specs == nil {
		s.Specs = n.Specs
	}
	if s.ADRs == nil {
		s.ADRs = n.ADRs
	}
	if s.Plans == nil {
		s.Plans = n.Plans
	}
	if s.Features == nil {
		s.Features = n.Features
	}
	if s.Tasks == nil {
		s.Tasks = n.Tasks
	}
	if s.Files == nil {
		s.Files = n.Files
	}
	if s.Hashes == nil {
		s.Hashes = n.Hashes
	}
	if s.Aliases == nil {
		s.Aliases = n.Aliases
	}
	if s.Phases == nil {
		s.Phases = n.Phases
	}
	if s.Epics == nil {
		s.Epics = n.Epics
	}
	if s.Defined == nil {
		s.Defined = n.Defined
	}
}
