package guard

import (
	"strings"

	"github.com/afterleads/agentready/internal/deps"
)

// packagesOf returns the packages a command adds to the project, with their versions removed.
func packagesOf(s Segment) []string {
	pos := s.Positional()
	if len(pos) == 0 {
		return nil
	}
	var names []string
	add := func(xs []string) {
		for _, x := range xs {
			if strings.HasPrefix(x, ".") || strings.HasPrefix(x, "/") || strings.Contains(x, "://") || strings.HasPrefix(x, "file:") {
				continue // a local path or a URL archive is not a registry package
			}
			if n := pkgName(s.Program, x); n != "" {
				names = append(names, n)
			}
		}
	}
	switch s.Program {
	case "npm", "pnpm", "yarn", "bun":
		switch pos[0] {
		case "add":
			add(pos[1:])
		case "install", "i", "isntall", "in":
			if s.Program != "yarn" {
				add(pos[1:])
			}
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
