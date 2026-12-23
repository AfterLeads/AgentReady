package items

import (
	"path"
	"regexp"
	"strconv"
	"strings"
)

// Formats of plan documents written by other spec-driven tools that adoption reads as lists, not tables.
const (
	FormatTables  = "tables"   // requirement and criteria tables (any document)
	FormatSpecKit = "spec-kit" // GitHub Spec Kit: specs/<NNN-feature>/spec.md
	FormatOpen    = "openspec" // OpenSpec: openspec/specs/<capability>/spec.md and change deltas
)

var (
	skStory      = regexp.MustCompile(`^###\s+User Story\s+(\d+)\s*[-–—:]\s*(.+?)\s*(?:\(Priority:\s*(P\d+)\s*\))?\s*(?:🎯.*)?$`)
	skScenario   = regexp.MustCompile(`^\d+\.\s+(.*\*\*Given\*\*.*)$`)
	skListed     = regexp.MustCompile(`^[-*]\s+\*\*((FR|SC|NFR)-\d+)\*\*:\s*(.+)$`)
	clarify      = regexp.MustCompile(`\[NEEDS CLARIFICATION:\s*([^\]]+)\]`)
	osRequire    = regexp.MustCompile(`^###\s+Requirement:\s*(.+)$`)
	osScenario   = regexp.MustCompile(`^####\s+Scenario:\s*(.+)$`)
	osStep       = regexp.MustCompile(`^[-*]\s+\*\*(WHEN|THEN|AND|GIVEN)\*\*\s*(.+)$`)
	osSection    = regexp.MustCompile(`^##\s+(ADDED|MODIFIED|REMOVED|RENAMED)\s+Requirements`)
	skFeatureDir = regexp.MustCompile(`^(\d{3,})-`)
	notIDChars   = regexp.MustCompile(`[^A-Z0-9]+`)
)

// DetectFormat tells which tool wrote a plan document, from its own headings.
func DetectFormat(data []byte) string {
	s := string(data)
	switch {
	case regexp.MustCompile(`(?m)^###\s+Requirement:`).MatchString(s):
		return FormatOpen
	case regexp.MustCompile(`(?m)^##\s+User Scenarios`).MatchString(s) || regexp.MustCompile(`(?m)^[-*]\s+\*\*FR-\d+\*\*:`).MatchString(s):
		return FormatSpecKit
	}
	return FormatTables
}

// specKitPrefix keeps the identifiers of several Spec Kit features apart: each feature numbers its FR-001 anew, so
// specs/003-sign-in/spec.md carries SK003-FR-001.
func specKitPrefix(file string) string {
	if m := skFeatureDir.FindStringSubmatch(path.Base(path.Dir(file))); m != nil {
		return "SK" + m[1]
	}
	return "SK"
}

func plain(s string) string {
	s = strings.ReplaceAll(s, "**", "")
	return strings.Join(strings.Fields(s), " ")
}

// ParseSpecKit reads a Spec Kit spec.md: each user story becomes a requirement with its acceptance scenarios as
// criteria, each functional requirement and success criterion a requirement. Identifiers carry the feature's number.
// Every [NEEDS CLARIFICATION: …] is listed, because under Lazy mode an open question waits for the person.
func ParseSpecKit(file string, data []byte) SourceDoc {
	doc := SourceDoc{File: file, Format: FormatSpecKit, Rows: []SourceRow{}, IDs: []SourceRef{}, Clarifications: []string{}}
	pre := specKitPrefix(file)
	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	story := -1 // the row of the user story being read
	scenarios := 0
	inComment, inFence := false, false
	seen := map[string]bool{}
	for i, raw := range lines {
		l := strings.TrimSpace(raw)
		switch {
		case strings.HasPrefix(l, "```"):
			inFence = !inFence
			continue
		case inFence:
			continue
		case strings.HasPrefix(l, "<!--"):
			inComment = !strings.Contains(l, "-->")
			continue
		case inComment:
			inComment = !strings.Contains(l, "-->")
			continue
		}
		for _, m := range clarify.FindAllStringSubmatch(l, -1) {
			doc.Clarifications = append(doc.Clarifications, strings.TrimSpace(m[1])+" (line "+strconv.Itoa(i+1)+")")
		}
		if m := skStory.FindStringSubmatch(l); m != nil {
			id := pre + "-US-" + m[1]
			doc.Rows = append(doc.Rows, SourceRow{Kind: "requirement", ID: id, Title: plain(m[2]), Priority: m[3], Line: i + 1})
			story, scenarios = len(doc.Rows)-1, 0
			continue
		}
		if strings.HasPrefix(l, "## ") || strings.HasPrefix(l, "### ") {
			story = -1 // a new section ends the story
		}
		if story >= 0 {
			sid := doc.Rows[story].ID
			if m := skScenario.FindStringSubmatch(l); m != nil {
				scenarios++
				doc.Rows = append(doc.Rows, SourceRow{Kind: "criterion", ID: sid + "-AC-" + strconv.Itoa(scenarios), Text: plain(m[1]),
					Parent: sid, Line: i + 1})
				continue
			}
			// The story's own text: the first plain paragraph under its heading.
			if l != "" && !strings.HasPrefix(l, "**") && !strings.HasPrefix(l, "---") && doc.Rows[story].Text == "" {
				doc.Rows[story].Text = plain(l)
			}
			continue
		}
		if m := skListed.FindStringSubmatch(l); m != nil {
			id := pre + "-" + m[1]
			prio := ""
			if regexp.MustCompile(`\bMUST\b`).MatchString(m[3]) {
				prio = "must"
			}
			doc.Rows = append(doc.Rows, SourceRow{Kind: "requirement", ID: id, Text: plain(m[3]), Priority: prio, Line: i + 1})
			if !seen[id] {
				seen[id] = true
				doc.IDs = append(doc.IDs, SourceRef{id, i + 1})
			}
		}
	}
	for k := range doc.Rows { // a story with no text of its own is named by its title
		if doc.Rows[k].Text == "" {
			doc.Rows[k].Text = doc.Rows[k].Title
		}
	}
	return doc
}

// openSpecCapability names the capability of an OpenSpec spec from its folder: openspec/specs/<capability>/spec.md.
func openSpecCapability(file string) string {
	c := strings.ToUpper(path.Base(path.Dir(file)))
	c = strings.Trim(notIDChars.ReplaceAllString(c, "-"), "-")
	if c == "" || c == "." {
		c = "SPEC"
	}
	return c
}

// ParseOpenSpec reads an OpenSpec spec: each "### Requirement:" becomes a requirement and each "#### Scenario:" under
// it a criterion, its WHEN and THEN steps joined. In a change's delta, requirements under REMOVED are left out and
// counted. Identifiers are OS-<CAPABILITY>-<n>, numbered in the order of the file.
func ParseOpenSpec(file string, data []byte) SourceDoc {
	doc := SourceDoc{File: file, Format: FormatOpen, Rows: []SourceRow{}, IDs: []SourceRef{}, Clarifications: []string{}}
	pre := "OS-" + openSpecCapability(file)
	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	req, sc := -1, -1 // the rows of the requirement and the scenario being read
	n, k := 0, 0
	removed, inFence := false, false
	for i, raw := range lines {
		l := strings.TrimSpace(raw)
		if strings.HasPrefix(l, "```") {
			inFence = !inFence
			continue
		}
		if inFence {
			continue
		}
		if m := osSection.FindStringSubmatch(l); m != nil {
			removed, req, sc = m[1] == "REMOVED", -1, -1
			continue
		}
		if m := osRequire.FindStringSubmatch(l); m != nil {
			sc = -1
			if removed {
				doc.Removed = append(doc.Removed, plain(m[1]))
				req = -1
				continue
			}
			n, k = n+1, 0
			doc.Rows = append(doc.Rows, SourceRow{Kind: "requirement", ID: pre + "-" + strconv.Itoa(n), Title: plain(m[1]), Line: i + 1})
			req = len(doc.Rows) - 1
			continue
		}
		if req < 0 {
			continue
		}
		if m := osScenario.FindStringSubmatch(l); m != nil {
			k++
			rid := doc.Rows[req].ID
			doc.Rows = append(doc.Rows, SourceRow{Kind: "criterion", ID: rid + "-S-" + strconv.Itoa(k), Text: plain(m[1]) + ":", Parent: rid, Line: i + 1})
			sc = len(doc.Rows) - 1
			continue
		}
		if m := osStep.FindStringSubmatch(l); m != nil && sc >= 0 {
			doc.Rows[sc].Text += " " + m[1] + " " + plain(m[2])
			continue
		}
		if l != "" && sc < 0 && doc.Rows[req].Text == "" && !strings.HasPrefix(l, "#") {
			doc.Rows[req].Text = plain(l)
			if regexp.MustCompile(`\b(SHALL|MUST)\b`).MatchString(l) {
				doc.Rows[req].Priority = "must"
			}
		}
	}
	for j := range doc.Rows {
		if doc.Rows[j].Text == "" {
			doc.Rows[j].Text = doc.Rows[j].Title
		}
	}
	return doc
}
