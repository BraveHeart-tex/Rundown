package cli

import (
	"cmp"
	"flag"
	"fmt"
	"io"
	"slices"
	"time"

	"github.com/BraveHeart-tex/Rundown/internal/analysis"
	"github.com/BraveHeart-tex/Rundown/internal/source"
)

const defaultTurnLimit = 20

type turnsResult struct {
	Session    string                   `json:"session"`
	Rows       []turnResult             `json:"rows"`
	Total      int                      `json:"total"`
	Truncated  bool                     `json:"truncated"`
	Cutoff     *analysis.CoverageCutoff `json:"cutoff,omitempty"`
	Unassigned *unassignedTurnUsage     `json:"unassigned,omitempty"`
	Reason     string                   `json:"reason,omitempty"`
}

type unassignedTurnUsage struct {
	Runs   analysis.Measurement `json:"runs"`
	Tokens analysis.Measurement `json:"tokens"`
	Reason string               `json:"reason"`
}

type turnResult struct {
	ID           string                 `json:"id,omitempty"`
	Kind         string                 `json:"kind"`
	Start        *turnStart             `json:"start"`
	Outcome      string                 `json:"outcome,omitempty"`
	Measurements []analysis.Measurement `json:"measurements"`
}

type turnStart struct {
	Log       string `json:"log"`
	Line      int    `json:"line"`
	Timestamp string `json:"timestamp,omitempty"`
	Record    string `json:"record"`
}

func turns(args []string, stdout io.Writer, getenv func(string) string) error {
	fs := flag.NewFlagSet("turns", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "emit JSON")
	order := fs.String("sort", "order", "sort by order, tokens, or activity")
	limit := fs.Int("limit", defaultTurnLimit, "maximum rows; 0 means all")
	pos, err := parseArgs(fs, args, "<session>")
	if err != nil {
		return err
	}

	var rank func(analysis.TurnRow) analysis.Measurement
	switch *order {
	case "order":
	case "tokens":
		rank = func(row analysis.TurnRow) analysis.Measurement { return row.Tokens.Total }
	case "activity":
		rank = func(row analysis.TurnRow) analysis.Measurement { return row.ObservedActivity }
	default:
		return errUsage{fmt.Sprintf("unknown --sort value %q (want order, tokens, or activity)", *order)}
	}
	if *limit < 0 {
		return errUsage{"--limit must be nonnegative"}
	}

	s, _, err := source.Load(pos[0], getenv)
	if err != nil {
		return outcome(err, *asJSON, stdout)
	}
	report := analysis.BuildTurnReport(s)
	if rank != nil {
		slices.SortStableFunc(report.Rows, func(a, b analysis.TurnRow) int {
			return compareTurnMeasurements(rank(a), rank(b))
		})
	}

	rows := report.Rows
	if *limit > 0 && *limit < len(rows) {
		rows = rows[:*limit]
	}
	res := turnsResult{
		Session: s.ID, Rows: make([]turnResult, 0, len(rows)),
		Total: len(report.Rows), Truncated: len(rows) < len(report.Rows), Reason: report.Reason,
	}
	if k := s.Cutoff; k != nil {
		res.Cutoff = &analysis.CoverageCutoff{
			TurnID: k.TurnID, At: k.Timestamp.UTC().Format(time.RFC3339Nano),
			Log: k.Log, Line: k.Line,
		}
	}
	if u := report.Unassigned; u.Reason != "" {
		res.Unassigned = &unassignedTurnUsage{Runs: u.Runs, Tokens: u.Tokens, Reason: u.Reason}
	}
	for _, row := range rows {
		res.Rows = append(res.Rows, newTurnResult(row))
	}
	if *asJSON {
		return writeJSON(stdout, res)
	}
	return writeTurnsText(stdout, res)
}

func compareTurnMeasurements(a, b analysis.Measurement) int {
	// The shared turn report uses int64 for token totals and activity.
	av, aKnown := a.Value.(int64)
	bv, bKnown := b.Value.(int64)
	switch {
	case aKnown && bKnown:
		return cmp.Compare(bv, av)
	case aKnown:
		return -1
	case bKnown:
		return 1
	default:
		return 0
	}
}

func newTurnResult(row analysis.TurnRow) turnResult {
	result := turnResult{
		ID: row.ID, Kind: row.Kind, Outcome: row.Outcome,
		Measurements: []analysis.Measurement{
			row.Completion, row.ObservedActivity,
			row.Tokens.Input, row.Tokens.UncachedInput, row.Tokens.CachedInput,
			row.Tokens.CacheWriteInput, row.Tokens.Output, row.Tokens.ReasoningOutput, row.Tokens.Total,
			row.ModelCalls, row.ToolCalls, row.FailedCalls, row.SubagentRuns, row.SubagentTokens,
		},
	}
	if ref := row.Start; ref != nil {
		result.Start = &turnStart{Log: ref.Log, Line: ref.Line, Record: ref.Record}
		if !ref.Timestamp.IsZero() {
			result.Start.Timestamp = ref.Timestamp.UTC().Format(time.RFC3339Nano)
		}
	}
	return result
}
