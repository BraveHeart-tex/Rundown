package cli_test

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// JSON contract sections of the README, by the heading that holds each field
// table.
const (
	overviewSection = "### Overview JSON"
	turnsSection    = "### Turn resource use"
	evidenceSection = "#### Evidence JSON"
	sessionsSection = "### Listing sessions"
	compareSection  = "### Comparing sessions"
	outcomeSection  = "### Outcome JSON"
	shapesSection   = "### JSON shapes"
)

// keyPaths returns every key path in a decoded JSON value: object keys joined
// with ".", and "[]" after a key whose value is an array. Paths below a
// measurement's value are left out: the README findings test covers them.
func keyPaths(v any) map[string]bool {
	out := map[string]bool{}
	walkKeys(v, "", out)
	return out
}

func walkKeys(v any, path string, out map[string]bool) {
	switch x := v.(type) {
	case map[string]any:
		_, measured := x["basis"]
		for k, child := range x {
			p := k
			if path != "" {
				p = path + "." + k
			}
			if _, isArray := child.([]any); isArray {
				p += "[]"
			}
			out[p] = true
			if measured && k == "value" {
				continue
			}
			walkKeys(child, p, out)
		}
	case []any:
		for _, e := range x {
			if _, isArray := e.([]any); isArray {
				out[path+"[]"] = true
				walkKeys(e, path+"[]", out)
				continue
			}
			walkKeys(e, path, out)
		}
	}
}

// fieldTable maps each key path a README table documents to the anchor of the
// shared shape its row links to, or "" when the row links to none.
type fieldTable map[string]string

// readmeContract is the README's JSON contract: one field table per section
// and one per shared shape, by anchor.
type readmeContract struct {
	sections map[string]fieldTable
	shapes   map[string]fieldTable
}

var (
	tableRow  = regexp.MustCompile("(?m)^\\| (.+?) \\| (.*) \\|$")
	codeSpan  = regexp.MustCompile("`([^`]+)`")
	shapeLink = regexp.MustCompile(`\]\(#([a-z0-9-]+)\)`)
)

// parseContract reads the field tables of the given sections, and the shape
// tables under the JSON shapes section, from README text.
func parseContract(t *testing.T, readme string, sections ...string) readmeContract {
	t.Helper()
	c := readmeContract{sections: map[string]fieldTable{}, shapes: map[string]fieldTable{}}
	bodies := map[string]string{}
	if shapes, ok := readmeSection(readme, shapesSection, true); ok {
		for _, part := range strings.Split(shapes, "\n#### ")[1:] {
			name, body, _ := strings.Cut(part, "\n")
			bodies[anchor(name)] = body
		}
	}
	for a, body := range bodies {
		c.shapes[a] = parseTable(body, bodies)
	}
	for _, s := range sections {
		body, ok := readmeSection(readme, s, false)
		if !ok {
			t.Fatalf("README has no %s section", s)
		}
		c.sections[s] = parseTable(body, bodies)
	}
	return c
}

// readmeSection returns the text below heading up to the next heading, or up
// to the next heading of the same or higher level when nested is set.
func readmeSection(readme, heading string, nested bool) (string, bool) {
	_, body, ok := strings.Cut(readme, "\n"+heading+"\n")
	if !ok {
		return "", false
	}
	end := "\n#"
	if nested {
		end = "\n" + strings.Repeat("#", strings.Index(heading, " ")) + " "
	}
	body, _, _ = strings.Cut(body, end)
	return body, true
}

// anchor is the GitHub heading anchor of a heading's text.
func anchor(heading string) string {
	return strings.ReplaceAll(strings.ToLower(strings.TrimSpace(heading)), " ", "-")
}

// parseTable reads a table's documented paths from the code spans of its
// first column, each linked to the first shape its meaning links to.
func parseTable[V any](body string, shapes map[string]V) fieldTable {
	table := fieldTable{}
	for _, row := range tableRow.FindAllStringSubmatch(body, -1) {
		shape := ""
		for _, m := range shapeLink.FindAllStringSubmatch(row[2], -1) {
			if _, ok := shapes[m[1]]; ok {
				shape = m[1]
				break
			}
		}
		for _, p := range codeSpan.FindAllStringSubmatch(row[1], -1) {
			table[p[1]] = shape
		}
	}
	return table
}

// covers reports whether a table documents path, itself or through the shape
// table of a documented prefix.
func (c readmeContract) covers(table fieldTable, path string) bool {
	if _, ok := table[path]; ok {
		return true
	}
	for prefix, shape := range table {
		rest, ok := strings.CutPrefix(path, prefix+".")
		if ok && shape != "" && c.covers(c.shapes[shape], rest) {
			return true
		}
	}
	return false
}

// undocumented returns the paths a section's tables do not cover, sorted.
func (c readmeContract) undocumented(section string, paths map[string]bool) []string {
	var missing []string
	for p := range paths {
		if !c.covers(c.sections[section], p) {
			missing = append(missing, p)
		}
	}
	slices.Sort(missing)
	return missing
}

// decodeAny decodes stdout as one JSON value.
func decodeAny(t *testing.T, stdout string) any {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(stdout), &v); err != nil {
		t.Fatalf("stdout is not JSON: %v\n%s", err, stdout)
	}
	return v
}

// emittedPaths runs every JSON command over the testdata fixtures, the
// current cutoff and the three outcomes, and returns the key paths each
// README section must document.
func emittedPaths(t *testing.T) map[string]map[string]bool {
	t.Helper()
	paths := map[string]map[string]bool{}
	collect := func(section string, env map[string]string, code int, args ...string) any {
		t.Helper()
		r := run(t, env, args...)
		if r.code != code {
			t.Fatalf("%v: exit %d, want %d; stderr %q", args, r.code, code, r.stderr)
		}
		v := decodeAny(t, r.stdout)
		if paths[section] == nil {
			paths[section] = map[string]bool{}
		}
		for p := range keyPaths(v) {
			paths[section][p] = true
		}
		return v
	}

	top, _ := filepath.Glob("testdata/*/*.jsonl")
	nested, _ := filepath.Glob("testdata/*/*/*.jsonl")
	logs := append(top, nested...)
	if len(logs) == 0 {
		t.Fatal("no fixtures")
	}
	for _, log := range logs {
		o := collect(overviewSection, nil, 0, "overview", "--json", log)
		collect(turnsSection, nil, 0, "turns", "--json", "--limit", "0", log)
		for _, f := range o.(map[string]any)["findings"].([]any) {
			id := f.(map[string]any)["id"].(string)
			collect(evidenceSection, nil, 0, "evidence", "--json", "--limit", "0", log, id)
		}
		other := finishedLog
		if strings.Contains(log, "/codex/") {
			other = claudeInterruptedLog
		}
		collect(compareSection, nil, 0, "compare", "--json", log, other)
	}
	collect(compareSection, nil, 0, "compare", "--json", claudeFailuresLog, claudeRepeatedLog, codexUnlinkedLog)

	env, _ := comparedSessionRoots(t)
	collect(sessionsSection, env, 0, "sessions", "--json", "--all-projects")

	codexEnv, _ := installCodexLive(t, codexLiveLog)
	claudeEnv, _ := installClaudeLive(t, claudeLiveLog)
	for _, live := range []map[string]string{codexEnv, claudeEnv} {
		collect(overviewSection, live, 0, "overview", "--json", "current")
		collect(turnsSection, live, 0, "turns", "--json", "current")
	}

	codexHome, claudeDir := t.TempDir(), t.TempDir()
	writeCodexLog(t, codexHome, "abc00001", "/work/a", "2026-11-01T08:00:00Z", "2026-11-01T08:30:00Z")
	writeClaudeLog(t, claudeDir, "-work-a", "abc00002", "/work/a", "2026-11-01T09:00:00Z", "2026-11-01T09:30:00Z")
	collect(outcomeSection, lastEnv(codexHome, claudeDir, nil), 1, "overview", "--json", "abc")
	delete(codexEnv, "CODEX_THREAD_ID")
	collect(outcomeSection, codexEnv, 1, "overview", "--json", "current")
	collect(outcomeSection, env, 1, "compare", "--json", claudeInterruptedID, claudeInterruptedLog)
	return paths
}

func readme(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// TestReadmeDocumentsEveryJSONKeyPath keeps the README JSON field tables, the
// documented contract, in step with every key path the commands emit.
func TestReadmeDocumentsEveryJSONKeyPath(t *testing.T) {
	text := readme(t)
	emitted := emittedPaths(t)
	sections := slices.Sorted(maps.Keys(emitted))
	if len(sections) != 6 {
		t.Fatalf("collected sections %v, want 6", sections)
	}
	c := parseContract(t, text, sections...)
	for _, s := range sections {
		if missing := c.undocumented(s, emitted[s]); len(missing) > 0 {
			t.Errorf("README %s does not document %v", s, missing)
		}
	}
	if strings.Contains(text, "value.error") {
		t.Error("README documents value.error; fields below a measurement value are not part of the field tables")
	}
}

const fragment = `
### Overview JSON

| Field | Meaning |
| --- | --- |
| ` + "`findings[]`" + ` | One per finding, see [Findings](#findings) and [Finding](#finding). |
| ` + "`session`" + ` | Identity. |

#### Evidence JSON

| Field | Meaning |
| --- | --- |
| ` + "`finding`" + ` | The [Finding](#finding). |

### JSON shapes

#### Finding

| Field | Meaning |
| --- | --- |
| ` + "`id`" + ` | Id. |
| ` + "`measurements[]`" + ` | Each a [Measurement](#measurement). |

#### Measurement

| Field | Meaning |
| --- | --- |
| ` + "`name`, `value`" + ` | Name and value. |
| ` + "`basis`" + ` | Basis. |
`

// TestKeyPathCheckerListsUndocumentedPath checks a path missing from the
// field tables is reported, so the contract test fails when one is added.
func TestKeyPathCheckerListsUndocumentedPath(t *testing.T) {
	c := parseContract(t, fragment, overviewSection)
	paths := map[string]bool{"session": true, "session.id": true, "findings[]": true, "findings[].id": true}
	if got := c.undocumented(overviewSection, paths); !slices.Equal(got, []string{"session.id"}) {
		t.Errorf("undocumented = %v, want [session.id]", got)
	}
}

// TestKeyPathCheckerCoversPathsThroughOneShapeRow checks one Measurement row
// documents basis under both overview findings and the evidence finding, and
// that removing that row leaves both undocumented.
func TestKeyPathCheckerCoversPathsThroughOneShapeRow(t *testing.T) {
	overviewPath := map[string]bool{"findings[].measurements[].basis": true}
	evidencePath := map[string]bool{"finding.measurements[].basis": true}
	c := parseContract(t, fragment, overviewSection, evidenceSection)
	if got := c.undocumented(overviewSection, overviewPath); len(got) != 0 {
		t.Errorf("overview undocumented = %v, want none", got)
	}
	if got := c.undocumented(evidenceSection, evidencePath); len(got) != 0 {
		t.Errorf("evidence undocumented = %v, want none", got)
	}

	without := strings.Replace(fragment, "| `basis` | Basis. |\n", "", 1)
	c = parseContract(t, without, overviewSection, evidenceSection)
	if got := c.undocumented(overviewSection, overviewPath); len(got) != 1 {
		t.Errorf("overview undocumented without the basis row = %v, want the basis path", got)
	}
	if got := c.undocumented(evidenceSection, evidencePath); len(got) != 1 {
		t.Errorf("evidence undocumented without the basis row = %v, want the basis path", got)
	}

	real := parseContract(t, readme(t), overviewSection, evidenceSection)
	if _, ok := real.shapes["measurement"]["basis"]; !ok {
		t.Error("README Measurement table has no basis row")
	}
	for s, paths := range map[string]map[string]bool{overviewSection: overviewPath, evidenceSection: evidencePath} {
		for p := range paths {
			if _, ok := real.sections[s][p]; ok {
				t.Errorf("README %s writes out %s instead of using the Measurement table", s, p)
			}
		}
		if got := real.undocumented(s, paths); len(got) != 0 {
			t.Errorf("README %s does not cover %v", s, got)
		}
	}
}

// TestKeyPathsStopAtMeasurementValue checks fields inside a measurement
// value, such as next-step's suggestion_signature error, are not collected.
func TestKeyPathsStopAtMeasurementValue(t *testing.T) {
	v := decodeAny(t, `{"finding":{"measurements":[{"name":"suggestion_signature","value":{"input":"go vet","error":"undefined: Foo"},"unit":"signature","basis":"derived"}]},"other":{"value":{"error":"x"}}}`)
	got := slices.Sorted(maps.Keys(keyPaths(v)))
	want := []string{"finding", "finding.measurements[]", "finding.measurements[].basis", "finding.measurements[].name", "finding.measurements[].unit", "finding.measurements[].value", "other", "other.value", "other.value.error"}
	if !slices.Equal(got, want) {
		t.Errorf("key paths = %v\nwant %v", got, want)
	}
}
