package guard

import (
	"strings"

	"github.com/afterleads/agentready/internal/deps"
)

// npmInstall are the spellings npm takes for install, its abbreviations and the misspellings it accepts included.
var npmInstall = map[string]bool{"install": true, "i": true, "in": true, "ins": true, "inst": true, "insta": true, "instal": true,
	"isnt": true, "isnta": true, "isntal": true, "isntall": true}

// remotePackage reports whether an argument names a package by where it is downloaded from (a URL, a git remote)
// instead of by its registry name.
func remotePackage(x string) bool {
	return strings.Contains(x, "://") || strings.HasPrefix(x, "git+") || strings.HasPrefix(x, "git@")
}

// packagesOf returns the packages a command adds to the project, with their versions removed. A package given by a
// URL or a git remote is returned as written: it is a new dependency like any other, from outside the registry.
func packagesOf(s Segment) []string {
	pos := s.Positional()
	if len(pos) == 0 {
		return nil
	}
	var names []string
	add := func(xs []string) {
		for _, x := range xs {
			if remotePackage(x) {
				names = append(names, x)
				continue
			}
			if strings.HasPrefix(x, ".") || strings.HasPrefix(x, "/") || strings.HasPrefix(x, "file:") {
				continue // a local path is part of the project, not a new dependency
			}
			if n := pkgName(s.Program, x); n != "" {
				names = append(names, n)
			}
		}
	}
	switch s.Program {
	case "pip", "pip3", "uv":
		// "-e <source>" and "-r <file>" name what they install too; a local one is part of the project.
		if pos[0] == "install" || pos[0] == "pip" || pos[0] == "add" {
			for _, v := range optValues(s.argv, "ctif", "er", "--editable", "--requirement", "--requirements") {
				if remotePackage(v) {
					names = append(names, v)
				}
			}
		}
	}
	switch s.Program {
	case "npm", "pnpm", "yarn", "bun":
		switch {
		case pos[0] == "add" || pos[0] == "a" && s.Program == "bun":
			add(pos[1:])
		case npmInstall[pos[0]] && s.Program != "yarn":
			add(pos[1:])
		}
	case "pip", "pip3":
		if pos[0] == "install" {
			add(pos[1:])
		}
	case "uv":
		if pos[0] == "add" {
			add(pos[1:])
		}
		if pos[0] == "pip" && len(pos) > 1 && pos[1] == "install" {
			add(pos[2:])
		}
	case "poetry", "cargo", "bundle", "pdm", "rye":
		if pos[0] == "add" {
			add(pos[1:])
		}
	case "go":
		if pos[0] == "get" || pos[0] == "install" {
			add(pos[1:])
		}
	case "gem":
		if pos[0] == "install" {
			add(pos[1:])
		}
	case "composer":
		if pos[0] == "require" {
			add(pos[1:])
		}
	case "dotnet":
		for i := 0; i+1 < len(pos); i++ {
			if pos[i] == "package" && i > 0 && pos[i-1] == "add" || pos[0] == "add" && pos[i] == "package" {
				add(pos[i+1 : i+2])
				break
			}
		}
	}
	return names
}

// pkgName removes a version or extras from a package argument.
func pkgName(prog, x string) string {
	switch prog {
	case "npm", "pnpm", "yarn", "bun":
		if i := strings.LastIndexByte(x, '@'); i > 0 {
			x = x[:i]
		}
	case "go", "cargo", "composer", "gem", "dotnet":
		x = strings.SplitN(x, "@", 2)[0]
		x = strings.SplitN(x, ":", 2)[0]
	default: // Python
		if i := strings.IndexAny(x, "<>=!~[; "); i > 0 {
			x = x[:i]
		}
	}
	return strings.TrimSpace(x)
}

// newPackages returns the packages a command adds that deps.preapproved does not list.
func (g *Guard) newPackages(ctx *Context, s Segment) []string {
	pre := map[string]bool{}
	for _, p := range ctx.Preapproved {
		pre[strings.ToLower(pkgName(s.Program, p))] = true
		pre[strings.ToLower(p)] = true
	}
	var out []string
	for _, n := range packagesOf(s) {
		if !pre[strings.ToLower(n)] {
			out = append(out, n)
		}
	}
	return out
}

// lookalikes returns the new packages a command adds whose names resemble a popular or protected package.
func (g *Guard) lookalikes(ctx *Context, s Segment) []deps.Lookalike {
	eco := deps.EcosystemOf(s.Program)
	if eco == "" {
		return nil
	}
	var out []deps.Lookalike
	for _, n := range g.newPackages(ctx, s) {
		if l, ok := deps.FindLookalike(eco, n, ctx.LookalikeProtect, ctx.LookalikeIgnore); ok {
			out = append(out, l)
		}
	}
	return out
}
