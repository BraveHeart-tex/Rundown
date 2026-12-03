package cli

import (
	"fmt"
	"io"
	"strings"

	"github.com/BraveHeart-tex/Rundown/internal/analysis"
)

func writeOverviewText(w io.Writer, r *analysis.Report) error {
	var b strings.Builder
	s, c := r.Session, r.Coverage
	fmt.Fprintf(&b, "Session %s (%s %s)\n", s.ID, s.Agent, s.AgentVersion)
	fmt.Fprintf(&b, "  cwd:  %s\n", s.CWD)
	fmt.Fprintf(&b, "  logs: %s\n", strings.Join(s.Logs, ", "))
	fmt.Fprintf(&b, "Coverage: %s to %s\n", c.FirstEventAt, c.LastEventAt)
	fmt.Fprintf(&b, "  turns: %s\n", turnsText(c))
	fmt.Fprintf(&b, "  records: %d read, %d skipped\n", c.RecordsRead, c.RecordsSkipped)
	if k := c.Cutoff; k != nil {
		fmt.Fprintf(&b, "  cutoff: before turn %s at %s (%s:%d)\n", k.TurnID, k.At, k.Log, k.Line)
	}
	for _, f := range r.Findings {
		b.WriteString("\n")
		writeFinding(&b, &f)
		fmt.Fprintf(&b, "  evidence: %s\n", f.EvidenceCommand)
	}
	_, err := io.WriteString(w, b.String())
	return err
}

// turnsText renders the coverage turn counts, or why they are unavailable.
func turnsText(c analysis.Coverage) string {
	if c.TurnsStarted == nil {
		return "unavailable (" + c.TurnsReason + ")"
	}
	return fmt.Sprintf("%d started, %d completed, %d interrupted, %d without outcome; %d injected",
		*c.TurnsStarted, *c.TurnsCompleted, *c.TurnsInterrupted, *c.TurnsWithoutOutcome, *c.InjectedTurns)
}

func writeFinding(b *strings.Builder, f *analysis.Finding) {
	fmt.Fprintf(b, "%s [%s]\n  %s\n", f.Title, f.ID, f.Summary)
	for _, m := range f.Measurements {
		writeMeasurement(b, m)
	}
}

func writeMeasurement(b *strings.Builder, m analysis.Measurement) {
	if m.Basis == analysis.Unavailable {
		fmt.Fprintf(b, "  - %s: unavailable (%s)\n", m.Name, m.Reason)
		return
	}
	v := fmt.Sprint(m.Value)
	if m.Unit != "" {
		v += " " + m.Unit
	}
	fmt.Fprintf(b, "  - %s: %s (%s)\n", m.Name, v, m.Basis)
}

func writeTurnsText(w io.Writer, res turnsResult) error {
	var b strings.Builder
	fmt.Fprintf(&b, "Session %s\nShowing %d of %d rows\n", res.Session, len(res.Rows), res.Total)
	if k := res.Cutoff; k != nil {
		fmt.Fprintf(&b, "Coverage: before turn %s at %s (%s:%d)\n", k.TurnID, k.At, k.Log, k.Line)
	}
	if res.Reason != "" {
		fmt.Fprintf(&b, "Turn rows unavailable (%s)\n", res.Reason)
	}
	for _, row := range res.Rows {
		if row.Kind == "unattributed" {
			b.WriteString("\nUnattributed pre-turn work\n")
		} else {
			fmt.Fprintf(&b, "\nTurn %s (%s, %s)\n", row.ID, row.Kind, row.Outcome)
		}
		if start := row.Start; start != nil {
			fmt.Fprintf(&b, "  Start: %s:%d", start.Log, start.Line)
			if start.Timestamp != "" {
				fmt.Fprintf(&b, " at %s", start.Timestamp)
			}
			b.WriteByte('\n')
		}
		for _, m := range row.Measurements {
			writeMeasurement(&b, m)
		}
	}
	if u := res.Unassigned; u != nil {
		fmt.Fprintf(&b, "\nUnassigned run usage (%s)\n", u.Reason)
		writeMeasurement(&b, u.Runs)
		writeMeasurement(&b, u.Tokens)
	}
	_, err := io.WriteString(w, b.String())
	return err
}

func writeEvidenceText(w io.Writer, r *analysis.Report, f *analysis.Finding, items []analysis.EvidenceItem, total int) error {
	var b strings.Builder
	fmt.Fprintf(&b, "Session %s\n", r.Session.ID)
	writeFinding(&b, f)
	if len(items) == 0 {
		b.WriteString("No supporting records.\n")
	}
	escapeLineBreaks := strings.NewReplacer("\r", `\r`, "\n", `\n`)
	for _, e := range items {
		fmt.Fprintf(&b, "%s:%d  %s  %s  %s\n", e.Log, e.Line, e.Timestamp, e.Record, e.Detail)
		var fields []string
		if e.ExitCode != nil {
			fields = append(fields, fmt.Sprintf("exit %d", *e.ExitCode))
		}
		if e.Input != "" {
			fields = append(fields, e.Input)
		}
		if e.OutputEmpty {
			fields = append(fields, "no output")
		} else if e.Error != "" {
			fields = append(fields, e.Error)
		}
		if len(fields) > 0 {
			fmt.Fprintf(&b, "  %s\n", escapeLineBreaks.Replace(strings.Join(fields, " · ")))
		}
	}
	fmt.Fprintf(&b, "Showing %d of %d records", len(items), total)
	if len(items) < total {
		b.WriteString("; --limit 0 shows all")
	}
	b.WriteString(".\n")
	_, err := io.WriteString(w, b.String())
	return err
}

func writeSessionsText(w io.Writer, res sessionsResult) error {
	var b strings.Builder
	if len(res.Sessions) == 0 {
		b.WriteString("No sessions.\n")
	}
	for _, e := range res.Sessions {
		fmt.Fprintf(&b, "%s  %s  %s  %s  %s\n", e.ID, e.Agent, e.LastEventAt, e.CWD, e.Log)
	}
	if res.Truncated {
		fmt.Fprintf(&b, "Showing %d of %d sessions.\n", len(res.Sessions), res.Total)
	}
	_, err := io.WriteString(w, b.String())
	return err
}

func writeCompareText(w io.Writer, c *analysis.Comparison) error {
	var b strings.Builder
	b.WriteString("Sessions\n")
	for i, cs := range c.Sessions {
		s, cv := cs.Session, cs.Coverage
		fmt.Fprintf(&b, "  [%d] %s (%s %s)\n", i+1, s.ID, s.Agent, s.AgentVersion)
		fmt.Fprintf(&b, "      cwd: %s\n", s.CWD)
		fmt.Fprintf(&b, "      coverage: %s to %s\n", cv.FirstEventAt, cv.LastEventAt)
		fmt.Fprintf(&b, "      turns: %s\n", turnsText(cv))
		fmt.Fprintf(&b, "      records: %d read, %d skipped\n", cv.RecordsRead, cv.RecordsSkipped)
	}
	for _, f := range c.Findings {
		fmt.Fprintf(&b, "\n%s [%s]\n", f.Title, f.ID)
		for _, row := range f.Rows {
			b.WriteString(compareRowText(row))
			b.WriteString("\n")
		}
		for i, cmd := range f.EvidenceCommands {
			fmt.Fprintf(&b, "  evidence [%d]: %s\n", i+1, cmd)
		}
	}
	writeRecurringText(&b, c)
	_, err := io.WriteString(w, b.String())
	return err
}

// compareRowText renders a row as "  - name (unit): v1 | v2", with " differs"
// appended when the row differs. Cells show the value, "unavailable" or
// "absent".
func compareRowText(row analysis.Row) string {
	cells := make([]string, len(row.Cells))
	for i, cell := range row.Cells {
		switch {
		case cell.Absent:
			cells[i] = "absent"
		case cell.Basis == analysis.Unavailable:
			cells[i] = "unavailable"
		default:
			cells[i] = fmt.Sprint(cell.Value)
		}
	}
	name := row.Name
	if row.Unit != "" {
		name += " (" + row.Unit + ")"
	}
	line := "  - " + name + ": " + strings.Join(cells, " | ")
	if row.Differs {
		line += " differs"
	}
	return line
}

// writeRecurringText renders each recurring tool as "  - tool: [i] n | [j] m",
// where [i] is the session's position and n its repeated failure count, then
// each session that is not covered with its reason.
func writeRecurringText(b *strings.Builder, c *analysis.Comparison) {
	pos := map[string]int{}
	for i, cs := range c.Sessions {
		pos[cs.Session.ID] = i + 1
	}
	b.WriteString("\nRecurring repeated failures\n")
	if len(c.Recurring.Tools) == 0 {
		b.WriteString("  No tool failed at least twice in one turn in 2 or more sessions.\n")
	}
	for _, t := range c.Recurring.Tools {
		parts := make([]string, len(t.Sessions))
		for i, s := range t.Sessions {
			parts[i] = fmt.Sprintf("[%d] %d", pos[s.ID], s.RepeatedFailures)
		}
		fmt.Fprintf(b, "  - %s: %s\n", t.Tool, strings.Join(parts, " | "))
	}
	for _, nc := range c.Recurring.NotCovered {
		fmt.Fprintf(b, "  not covered [%d] %s: %s\n", pos[nc.ID], nc.ID, nc.Reason)
	}
}
