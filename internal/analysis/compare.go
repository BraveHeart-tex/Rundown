package analysis

import (
	"encoding/json"
	"slices"
)

// Comparison sets the reports of several sessions side by side. Each session
// keeps its own identity and coverage; no value is combined across sessions.
type Comparison struct {
	Sessions []ComparedSession `json:"sessions"`
	Findings []ComparedFinding `json:"findings"`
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
	Differs bool   `json:"differs"`
	Cells   []Cell `json:"cells"`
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
	return c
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
