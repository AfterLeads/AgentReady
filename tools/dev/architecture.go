package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
)

// modulePath is this repository's module (go.mod); only imports of this module are layer-checked.
const modulePath = "github.com/AfterLeads/AgentReady"

// layerTable is the package table of blueprint/02-ARCHITECTURE.md §3: a package imports only
// packages from strictly lower layers, plus the same-layer packages named in its row. The data
// packages under assets/ stand in no row of this table: they are layer 0 by the rule of 02 §3 and
// are checked separately below.
var layerTable = map[string]int{
	"brand": 0, "core": 0, "platform": 0,
	"vault": 1, "gitx": 1, "config": 1, "eventlog": 1, "items": 1,
	"state": 2, "verify": 2, "memory": 2, "detect": 2, "speccheck": 2, "trace": 2,
	"plan": 3, "session": 3, "review": 3, "approval": 3, "request": 3, "guard": 3, "report": 3,
	"hooks": 4, "agenthook": 4, "adapter": 4,
	"cli":         5,
	"gitx/remote": 1, // the remote helper is part of the gitx row
}

// sameLayerExtras lists the same-layer imports a row explicitly allows ("May also import").
var sameLayerExtras = map[string][]string{
	"trace":       {"state"},
	"request":     {"approval"},
	"report":      {"plan"},
	"gitx/remote": {"gitx"},
}

// pkgID maps a directory below the repository root to its package identifier in the layer table:
// internal/brand → brand, internal/gitx/remote → gitx/remote, cmd/agentready → "cmd/agentready".
func pkgID(relDir string) (string, bool) {
	rel := filepath.ToSlash(relDir)
	switch {
	case rel == "cmd/agentready":
		return rel, true
	case strings.HasPrefix(rel, "internal/"):
		id := strings.TrimPrefix(rel, "internal/")
		_, ok := layerTable[id]
		return id, ok
	}
	return "", false
}

// checkArchitecture enforces the import rules of 02 §3 and the no-panic rule (AR-NFR-0014,
// AR-AC-00141). It returns one human-readable violation per finding; an empty slice means clean.
func checkArchitecture(root string) []string {
	var violations []string
	fset := token.NewFileSet()

	add := func(format string, args ...any) {
		violations = append(violations, fmt.Sprintf(format, args...))
	}

	importsOf := func(path string) (string, []string, bool, error) {
		f, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			return "", nil, false, err
		}
		rel, _ := filepath.Rel(root, path)
		id, known := pkgID(filepath.Dir(rel))
		var imports []string
		for _, imp := range f.Imports {
			imports = append(imports, strings.Trim(imp.Path.Value, `"`))
		}
		return id, imports, known, nil
	}

	walk := func(dir string, fn func(path string)) {
		_ = filepath.WalkDir(filepath.Join(root, dir), func(p string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() && strings.HasSuffix(p, ".go") && !strings.HasSuffix(p, "_test.go") {
				fn(p)
			}
			return nil
		})
	}

	// import rules over non-test files of internal/…; cmd/agentready may import every layer.
	walk("internal", func(p string) {
		id, imports, known, err := importsOf(p)
		if err != nil {
			add("%s does not parse: %v", p, err)
			return
		}
		if !known {
			add("internal/%s is not in the layer table (02 §3)", id)
			return
		}
		for _, imp := range imports {
			target, ok := internalPkg(imp)
			if !ok {
				// A data package under assets/ is layer 0 (02 §3): any package above that layer may
				// import it; a package of the same layer may not, as with any other.
				if name, data := dataPkg(imp); data && layerTable[id] == 0 {
					add("internal/%s (layer 0) may not import the data package assets/%s (same layer, not in its row — 02 §3)", id, name)
				}
				continue // standard library and other modules are governed by the dependency check
			}
			lt, knownTarget := layerTable[target]
			if !knownTarget {
				add("internal/%s imports unknown internal/%s", id, target)
				continue
			}
			if lt > layerTable[id] {
				add("internal/%s (layer %d) imports internal/%s (layer %d)", id, layerTable[id], target, lt)
			} else if lt == layerTable[id] && target != id && !contains(sameLayerExtras[id], target) {
				add("internal/%s may not import internal/%s (same layer, not in its row — 02 §3)", id, target)
			}
		}
	})

	// data packages under assets/ (02 §3): Go embeds only files that lie in the folder of the
	// package that embeds them, so one package sits directly under assets/ per kind of embedded
	// data. It imports embed only — it is data, not code — and it panics nowhere.
	walk("assets", func(p string) {
		rel, _ := filepath.Rel(root, p)
		dir := strings.Split(filepath.ToSlash(filepath.Dir(rel)), "/")
		if len(dir) != 2 || dir[0] != "assets" {
			add("%s: a data package lies directly under assets/, as assets/<name> (02 §3)", filepath.ToSlash(filepath.Dir(rel)))
			return
		}
		f, err := parser.ParseFile(fset, p, nil, parser.ImportsOnly)
		if err != nil {
			add("%s does not parse: %v", p, err)
			return
		}
		for _, imp := range f.Imports {
			if path := strings.Trim(imp.Path.Value, `"`); path != "embed" {
				add("assets/%s imports %s: a package under assets/ imports embed only — it is data, not code (02 §3)", dir[1], path)
			}
		}
	})

	// no-panic rule: non-test code outside cmd/agentready may not panic, except a proven invariant
	// with a comment containing "invariant" on the panic line.
	walk("internal", func(p string) { scanPanic(fset, root, p, false, add) })
	walk("assets", func(p string) { scanPanic(fset, root, p, false, add) })
	walk("tools", func(p string) { scanPanic(fset, root, p, false, add) })
	walk("cmd", func(p string) { scanPanic(fset, root, p, true, add) })

	sort.Strings(violations)
	return violations
}

// internalPkg maps an import path to an internal package id of this module; other paths are skipped.
func internalPkg(importPath string) (string, bool) {
	rest, ok := strings.CutPrefix(importPath, modulePath+"/internal/")
	return rest, ok
}

// dataPkg maps an import path to the data package it names under assets/; other paths are skipped.
func dataPkg(importPath string) (string, bool) {
	rest, ok := strings.CutPrefix(importPath, modulePath+"/assets/")
	return rest, ok
}

// scanPanic reports panic calls in one file. Tests always may panic; the entry command may panic;
// everywhere else only a panic line carrying an `// invariant: …` comment is accepted.
func scanPanic(fset *token.FileSet, root, path string, entryCommand bool, add func(string, ...any)) {
	if entryCommand && filepath.ToSlash(filepath.Dir(strings.TrimPrefix(path, root+string(filepath.Separator)))) == "cmd/agentready" {
		return
	}
	f, err := parser.ParseFile(fset, path, nil, parser.ParseComments)
	if err != nil {
		add("%s does not parse: %v", path, err)
		return
	}
	commentsByLine := map[int]bool{}
	for _, g := range f.Comments {
		for _, c := range g.List {
			if strings.Contains(strings.ToLower(c.Text), "invariant") {
				commentsByLine[fset.Position(c.Pos()).Line] = true
			}
		}
	}
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if ident, ok := call.Fun.(*ast.Ident); !ok || ident.Name != "panic" {
			return true
		}
		line := fset.Position(call.Pos()).Line
		if commentsByLine[line] {
			return true
		}
		rel, _ := filepath.Rel(root, path)
		add("panic in %s:%d (allowed only in cmd/agentready, in tests, or as a proven invariant with a comment)", filepath.ToSlash(rel), line)
		return true
	})
}
