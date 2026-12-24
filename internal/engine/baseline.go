package engine

import (
	"bytes"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/afterleads/agentready/internal/platform"
)

// BaselineVersion is the OSPS Baseline release the report follows.
const BaselineVersion = "2025-10-10"

// BaselineControl is one Level 1 control of the OpenSSF Open Source Project Security Baseline, and what the
// repository shows for it.
type BaselineControl struct {
	ID     string   `json:"id"`
	Text   string   `json:"text"`
	Status string   `json:"status"` // met, not met, or manual: needs a person or the hosting service to check
	Why    string   `json:"why"`
	Files  []string `json:"files,omitempty"`
}

// BaselineReport is the result of report baseline.
type BaselineReport struct {
	Version  string            `json:"version"`
	Level    int               `json:"level"`
	Controls []BaselineControl `json:"controls"`
	Met      int               `json:"met"`
	NotMet   int               `json:"not_met"`
	Manual   int               `json:"manual"`
}

var (
	plainHTTP     = regexp.MustCompile(`http://[A-Za-z0-9.-]+`)
	localHTTP     = regexp.MustCompile(`^http://(localhost|127\.|0\.0\.0\.0|\[::1\]|[A-Za-z0-9.-]*example\.(com|org|net)$|[A-Za-z0-9-]+\.(test|example|invalid|localhost)$)`)
	osiLicense    = regexp.MustCompile(`(?i)apache license|mit license|permission is hereby granted, free of charge|gnu (affero |lesser )?general public license|mozilla public license|bsd (2|3)-clause|redistribution and use in source and binary forms|isc license|the unlicense|eclipse public license`)
	manifestNames = []string{"go.mod", "package.json", "Cargo.toml", "pyproject.toml", "requirements.txt", "Pipfile", "Gemfile",
		"pom.xml", "build.gradle", "build.gradle.kts", "composer.json", "mix.exs", "pubspec.yaml", "Package.swift", "packages.config"}
	executableExt = []string{".exe", ".dll", ".so", ".dylib", ".jar", ".war", ".class", ".o", ".obj", ".a", ".lib", ".pyc", ".wasm", ".apk", ".msi"}
	mediaExt      = []string{".png", ".jpg", ".jpeg", ".gif", ".ico", ".webp", ".bmp", ".svg", ".pdf", ".woff", ".woff2", ".ttf", ".otf", ".eot", ".mp3", ".mp4", ".webm", ".wav", ".ogg"}
)

// readHead returns up to n bytes from the start of a regular file (or a link to one), however large the file: a
// compiled program is often larger than what read takes whole. Nothing for anything else.
func readHead(p string, n int) []byte {
	if st, err := platform.Stat(p); err != nil || !st.Mode().IsRegular() {
		return nil
	}
	f, err := os.Open(p)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	b := make([]byte, n)
	k, _ := io.ReadFull(f, b)
	return b[:k]
}

// BaselineReport evaluates the Level 1 controls of the OSPS Baseline from the repository as committed: the files it
// holds, the checks and the local rules. Controls about the hosting service or the project's people are listed as
// manual, with what to check. It reads only; nothing leaves the machine.
func (e *Engine) BaselineReport() (*BaselineReport, error) {
	files, err := e.Work.LsFiles()
	if err != nil {
		return nil, err
	}
	run, err := e.Check([]string{"workflows", "secrets"}, false)
	if err != nil {
		return nil, err
	}
	// Findings the project accepted (an exception with a reason, or the baseline a person accepted) do not count.
	findings := map[string][]string{}
	for _, f := range run.Report.Sorted.New {
		for _, k := range []string{f.Rule, f.Check} {
			if !slices.Contains(findings[k], f.File) {
				findings[k] = append(findings[k], f.File)
			}
		}
	}
	root := e.Work.Dir
	read := func(p string) string {
		b, err := readRegular(filepath.Join(root, filepath.FromSlash(p)), 1<<20)
		if err != nil {
			return ""
		}
		return string(b)
	}
	find := func(match func(string) bool) []string {
		var out []string
		for _, f := range files {
			if match(f) {
				out = append(out, f)
			}
		}
		return out
	}
	named := func(dirs []string, base ...string) []string {
		return find(func(f string) bool {
			d, b := path.Dir(f), path.Base(f)
			if !slices.Contains(dirs, d) {
				return false
			}
			for _, n := range base {
				if strings.EqualFold(b, n) || strings.EqualFold(strings.TrimSuffix(b, path.Ext(b)), n) {
					return true
				}
			}
			return false
		})
	}
	top := []string{".", ".github", "docs"}
	r := &BaselineReport{Version: BaselineVersion, Level: 1}
	add := func(id, text, status, why string, files []string) {
		r.Controls = append(r.Controls, BaselineControl{ID: id, Text: text, Status: status, Why: why, Files: files})
		switch status {
		case "met":
			r.Met++
		case "not met":
			r.NotMet++
		default:
			r.Manual++
		}
	}
	met := func(ok bool) string {
		if ok {
			return "met"
		}
		return "not met"
	}

	add("OSPS-AC-01.01", "multi-factor authentication for sensitive actions in the repository", "manual",
		"an account setting of the hosting service: require two-factor authentication for the organization", nil)
	add("OSPS-AC-02.01", "new collaborators get the lowest permissions by default", "manual",
		"a setting of the hosting service: check the base permission of the organization", nil)
	base := e.defaultBase()
	guarded := e.protected(base)
	add("OSPS-AC-03.01", "direct commits to the primary branch are prevented", met(guarded),
		map[bool]string{true: "the hooks refuse direct commits to " + base + "; 'agentready remote check' shows whether GitHub refuses them too",
			false: base + " is not in git.protected_branches"}[guarded], nil)
	add("OSPS-AC-03.02", "deleting the primary branch needs explicit confirmation", met(guarded),
		map[bool]string{true: "the hooks refuse deleting " + base + "; 'agentready remote protect' sets the same on GitHub",
			false: base + " is not in git.protected_branches"}[guarded], nil)
	inject := findings["script-injection"]
	workflows := find(func(f string) bool { return strings.HasPrefix(f, ".github/workflows/") })
	why := "the workflows check finds no input expanded into a script"
	if len(workflows) == 0 {
		why = "the repository has no CI workflow"
	}
	if len(inject) > 0 {
		why = "the workflows check finds inputs expanded into a script"
	}
	add("OSPS-BR-01.01", "CI inputs are sanitized and validated before use", met(len(inject) == 0), why, inject)
	add("OSPS-BR-01.02", "branch names are sanitized and validated before use in CI", met(len(inject) == 0), why, inject)
	var insecure []string
	for _, f := range find(func(f string) bool { return strings.HasSuffix(strings.ToLower(f), ".md") }) {
		for _, u := range plainHTTP.FindAllString(read(f), -1) {
			if !localHTTP.MatchString(u) {
				insecure = append(insecure, f)
				break
			}
		}
	}
	add("OSPS-BR-03.01", "official project links use encrypted channels", met(len(insecure) == 0),
		map[bool]string{true: "no Markdown file links over plain http", false: "Markdown files link over plain http"}[len(insecure) == 0], insecure)
	add("OSPS-BR-03.02", "official distribution links use encrypted channels", met(len(insecure) == 0),
		map[bool]string{true: "no Markdown file links over plain http", false: "Markdown files link over plain http"}[len(insecure) == 0], insecure)
	secrets := findings["builtin:secrets"]
	hooked := slices.ContainsFunc(e.Cfg.Checks.PreCommit, func(n string) bool { return strings.TrimPrefix(n, "builtin:") == "secrets" })
	switch {
	case len(secrets) > 0:
		add("OSPS-BR-07.01", "secrets are kept out of version control", "not met", "the secrets check finds credentials in the files that no exception or accepted baseline covers", secrets)
	case !hooked:
		add("OSPS-BR-07.01", "secrets are kept out of version control", "not met", "no secret is found, but the pre-commit hook does not run the secrets check (checks.pre_commit)", nil)
	default:
		add("OSPS-BR-07.01", "secrets are kept out of version control", "met", "the pre-commit hook runs the secrets check, and it finds nothing", nil)
	}
	readme := named([]string{"."}, "README")
	add("OSPS-DO-01.01", "user guides for the basic functionality", met(len(readme) > 0),
		map[bool]string{true: "the repository has a README", false: "the repository has no README"}[len(readme) > 0], readme)
	defects := find(func(f string) bool { return strings.HasPrefix(f, ".github/ISSUE_TEMPLATE/") })
	if len(defects) == 0 {
		for _, f := range append(named(top, "CONTRIBUTING"), readme...) {
			if t := strings.ToLower(read(f)); strings.Contains(t, "bug") || strings.Contains(t, "issue") {
				defects = append(defects, f)
			}
		}
	}
	add("OSPS-DO-02.01", "a guide for reporting defects", met(len(defects) > 0),
		map[bool]string{true: "issue templates or a guide that tells how to report a bug", false: "no issue template, and neither README nor CONTRIBUTING tells how to report a bug"}[len(defects) > 0], defects)
	add("OSPS-GV-02.01", "a public place to discuss changes and problems", "manual",
		"turn on issues or discussions on the hosting service, and link them from the README", nil)
	contributing := named(top, "CONTRIBUTING")
	add("OSPS-GV-03.01", "the contribution process is explained", met(len(contributing) > 0),
		map[bool]string{true: "the repository has a CONTRIBUTING guide", false: "the repository has no CONTRIBUTING guide"}[len(contributing) > 0], contributing)
	license := named([]string{"."}, "LICENSE", "LICENCE", "COPYING")
	license = append(license, find(func(f string) bool { return strings.HasPrefix(f, "LICENSE/") })...)
	osi := false
	for _, f := range license {
		osi = osi || osiLicense.MatchString(read(f))
	}
	add("OSPS-LE-02.01", "the source code license is an OSI or FSF license", met(osi),
		map[bool]string{true: "the license file holds a recognised open source license", false: "no license file holds a recognised open source license"}[osi], license)
	add("OSPS-LE-02.02", "the released assets' license is an OSI or FSF license", "manual",
		"check that the release archives carry the same license", nil)
	add("OSPS-LE-03.01", "the license is in LICENSE, COPYING or LICENSE/", met(len(license) > 0),
		map[bool]string{true: "found", false: "the repository has no LICENSE or COPYING file"}[len(license) > 0], license)
	add("OSPS-LE-03.02", "the license ships with the released assets", "manual",
		"check that each release archive holds the license file", nil)
	add("OSPS-QA-01.01", "the source is publicly readable at a static URL", "manual", "a setting of the hosting service: the repository is public", nil)
	add("OSPS-QA-01.02", "a public record of every change, who made it and when", "manual", "git keeps it; check that the history on the public repository is complete", nil)
	manifests := find(func(f string) bool { return slices.Contains(manifestNames, path.Base(f)) })
	add("OSPS-QA-02.01", "a list of the direct dependencies", met(len(manifests) > 0),
		map[bool]string{true: "dependency manifests are committed", false: "no dependency manifest is committed"}[len(manifests) > 0], manifests)
	add("OSPS-QA-04.01", "a list of the subprojects", "manual", "name any other repositories the project consists of in the README; none is needed for a single repository", nil)
	var executables, binaries []string
	for _, f := range files {
		ext := strings.ToLower(path.Ext(f))
		if slices.Contains(mediaExt, ext) {
			continue
		}
		head := readHead(filepath.Join(root, filepath.FromSlash(f)), 8000)
		switch {
		case slices.Contains(executableExt, ext) || bytes.HasPrefix(head, []byte("\x7fELF")) || bytes.HasPrefix(head, []byte("MZ")) ||
			bytes.HasPrefix(head, []byte{0xcf, 0xfa, 0xed, 0xfe}) || bytes.HasPrefix(head, []byte{0xca, 0xfe, 0xba, 0xbe}):
			executables = append(executables, f)
		case bytes.IndexByte(head, 0) >= 0:
			binaries = append(binaries, f)
		}
	}
	add("OSPS-QA-05.01", "no generated executables in version control", met(len(executables) == 0),
		map[bool]string{true: "no committed file is a compiled program", false: "committed files are compiled programs"}[len(executables) == 0], executables)
	add("OSPS-QA-05.02", "no unreviewable binary files in version control", met(len(binaries) == 0),
		map[bool]string{true: "no committed file is binary, apart from images, fonts and documents", false: "committed files are binary and cannot be reviewed"}[len(binaries) == 0], binaries)
	security := named(top, "SECURITY")
	add("OSPS-VM-02.01", "security contacts are published", met(len(security) > 0),
		map[bool]string{true: "the repository has a SECURITY policy", false: "the repository has no SECURITY policy"}[len(security) > 0], security)
	return r, nil
}
