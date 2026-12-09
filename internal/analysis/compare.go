package analysis

import (
	"encoding/json"
	"slices"
	"strings"
)

// Comparison sets the reports of several sessions side by side. Each session
// keeps its own identity and coverage; no value is combined across sessions.
type Comparison struct {
	Sessions  []ComparedSession `json:"sessions"`
	Findings  []ComparedFinding `json:"findings"`
	Recurring Recurring         `json:"recurring"`
}

// Recurring lists the tools that failed at least twice in one turn or run
// in 2 or more of the compared sessions. A session whose failed attempts are
// unavailable is not covered and counts toward no tool.
type Recurring struct {
	Tools      []RecurringTool `json:"tools"`
	NotCovered []NotCovered    `json:"not_covered"`
}

// RecurringTool is one recurring tool, matched by its recorded name, with
// each session where it failed at least twice in one turn or run, in session order.
type RecurringTool struct {
	Tool     string             `json:"tool"`
	Sessions []RecurringSession `json:"sessions"`
}

// RecurringSession is one session's repeated failures of a recurring tool:
// its failures in the turns or runs where it failed at least twice.
type RecurringSession struct {
	ID               string `json:"id"`
	RepeatedFailures int    `json:"repeated_failures"`
	EvidenceCommand  string `json:"evidence_command"`
}

// NotCovered is a session left out of recurrence, with the reason.
type NotCovered struct {
	ID     string `json:"id"`
	Reason string `json:"reason"`
}

// ComparedSession is one compared session's identity and coverage.
type ComparedSession struct {
	Session  SessionInfo `json:"session"`
	Coverage Coverage    `json:"coverage"`
}

// ComparedFinding is one finding across the compared sessions.
type ComparedFinding struct {
	ID               string   `json:"id"`
	Title            string   `json:"title"`
	EvidenceCommands []string `json:"evidence_commands"`
	Rows             []Row    `json:"rows"`
}

// Row is one measurement name with one cell per session, in session order.
type Row struct {
	Name string `json:"name"`
	Unit string `json:"unit"`
	// Differs is set only when every cell holds an available value and the
	// values are not all equal.
	Differs bool `json:"differs"`
	// Comparable is set only when every cell holds an available value, so a
	// false Differs means the values are equal only when Comparable is set.
	Comparable bool   `json:"comparable"`
	Cells      []Cell `json:"cells"`
}

// Cell is one session's value for a row. Absent means the session's report
// has no measurement of that name, which is not the same as zero.
type Cell struct {
	Value  any    `json:"value"`
	Basis  Basis  `json:"basis,omitempty"`
	Reason string `json:"reason,omitempty"`
	Absent bool   `json:"absent,omitempty"`
}

// Compare sets reports side by side, in the given order.
func Compare(reports []*Report) *Comparison {
	c := &Comparison{Sessions: []ComparedSession{}, Findings: []ComparedFinding{}}
	var ids []string
	for _, r := range reports {
		c.Sessions = append(c.Sessions, ComparedSession{Session: r.Session, Coverage: r.Coverage})
		ids = mergeOrdered(ids, r.FindingIDs())
	}
	for _, id := range ids {
		cf := ComparedFinding{ID: id, EvidenceCommands: []string{}, Rows: []Row{}}
		found := make([]*Finding, len(reports))
		var names []string
		for i, r := range reports {
			f, ok := r.Finding(id)
			if !ok {
				continue
			}
			found[i] = f
			if cf.Title == "" {
				cf.Title = f.Title
			}
			cf.EvidenceCommands = append(cf.EvidenceCommands, f.EvidenceCommand)
			ms := make([]string, len(f.Measurements))
			for j, m := range f.Measurements {
				ms[j] = m.Name
			}
			names = mergeOrdered(names, ms)
		}
		for _, name := range names {
			cf.Rows = append(cf.Rows, compareRow(name, found))
		}
		c.Findings = append(c.Findings, cf)
	}
	c.Recurring = recurring(reports)
	return c
}

// recurring finds the tools that failed at least twice in one turn in 2 or
// more of the reports, sorted by name.
func recurring(reports []*Report) Recurring {
	rec := Recurring{Tools: []RecurringTool{}, NotCovered: []NotCovered{}}
	byTool := map[string][]RecurringSession{}
	for _, r := range reports {
		f, ok := r.Finding("failed-attempts")
		if !ok {
			rec.NotCovered = append(rec.NotCovered, NotCovered{ID: r.Session.ID, Reason: "the report has no failed-attempts finding"})
			continue
		}
		if m, _ := measurement(f, "repeated_failure_tools"); m.Basis == Unavailable {
			rec.NotCovered = append(rec.NotCovered, NotCovered{ID: r.Session.ID, Reason: m.Reason})
			continue
		}
		for tool, n := range f.repeated {
			byTool[tool] = append(byTool[tool], RecurringSession{ID: r.Session.ID, RepeatedFailures: n, EvidenceCommand: f.EvidenceCommand})
		}
	}
	for tool, sessions := range byTool {
		if len(sessions) >= 2 {
			rec.Tools = append(rec.Tools, RecurringTool{Tool: tool, Sessions: sessions})
		}
	}
	slices.SortFunc(rec.Tools, func(a, b RecurringTool) int { return strings.Compare(a.Tool, b.Tool) })
	return rec
}

func compareRow(name string, found []*Finding) Row {
	row := Row{Name: name, Cells: make([]Cell, len(found))}
	available := true
	for i, f := range found {
		m, ok := measurement(f, name)
		if !ok {
			row.Cells[i] = Cell{Absent: true}
			available = false
			continue
		}
		if row.Unit == "" {
			row.Unit = m.Unit
		}
		row.Cells[i] = Cell{Value: m.Value, Basis: m.Basis, Reason: m.Reason}
		if m.Basis == Unavailable {
			available = false
		}
	}
	row.Comparable = available
	if available {
		first := encode(row.Cells[0].Value)
		for _, cell := range row.Cells[1:] {
			if encode(cell.Value) != first {
				row.Differs = true
				break
			}
		}
	}
	return row
}

func measurement(f *Finding, name string) (Measurement, bool) {
	if f == nil {
		return Measurement{}, false
	}
	for _, m := range f.Measurements {
		if m.Name == name {
			return m, true
		}
	}
	return Measurement{}, false
}

// encode renders a value as it appears in JSON, so values compare as the
// caller sees them.
func encode(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// mergeOrdered appends the names in next that are missing from names, each
// right after the name that precedes it in next, so related names stay
// together.
func mergeOrdered(names, next []string) []string {
	at := 0
	for _, n := range next {
		if i := slices.Index(names, n); i >= 0 {
			at = i + 1
			continue
		}
		names = slices.Insert(names, at, n)
		at++
	}
	return names
}
