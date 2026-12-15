package analysis

import (
	"slices"
	"strconv"

	"github.com/BraveHeart-tex/Rundown/internal/accounting"
	"github.com/BraveHeart-tex/Rundown/internal/logref"
)

// turnPlacer decides which turn row each call, run and gap belongs to.
type turnPlacer struct {
	agent     string
	ownership turnOwnership
	// spawns holds the main thread's Claude Code spawning calls by call ID.
	spawns map[string][]ToolCall
}

func newTurnPlacer(s *Session) turnPlacer {
	p := turnPlacer{agent: s.Agent, ownership: newTurnOwnership(s.Turns), spawns: make(map[string][]ToolCall)}
	if s.Agent == "claude-code" {
		for _, call := range s.ToolCalls {
			if call.Run == nil && call.ID != "" && (call.Name == "Agent" || call.Name == "Task") {
				p.spawns[call.ID] = append(p.spawns[call.ID], call)
			}
		}
	}
	return p
}

func turnKey(row int) accounting.TurnKey { return accounting.TurnKey(strconv.Itoa(row)) }

// rowPlacement and rowScope name row i in accounting. Row zero is pre-turn work.
func rowPlacement(i int) accounting.Placement {
	if i == 0 {
		return accounting.BeforeTurns()
	}
	return accounting.InTurn(turnKey(i))
}

func rowScope(i int) accounting.Scope {
	if i == 0 {
		return accounting.PreTurn()
	}
	return accounting.Turn(turnKey(i))
}

// mainCallRow returns the row of a main-log call, or a negative row and why it
// has none.
func (p turnPlacer) mainCallRow(c AccountedCall) (int, string) {
	if c.TurnUnlinkedReason != "" {
		return -1, c.TurnUnlinkedReason
	}
	i := p.ownership.row(c.Ref, c.Turn)
	if i < 0 {
		return i, "model call has no unique covered turn span"
	}
	return i, ""
}

// runRow returns the row of the turn that spawned run, or a negative row and
// why the run is unassigned.
func (p turnPlacer) runRow(run *SubagentRun) (int, string) {
	if i := p.spawnRow(run); i >= 0 {
		return i, ""
	}
	return -1, firstReason(run.RootTurnUnavailableReason, run.UnlinkedReason,
		"at least one subagent run has no proven spawning turn")
}

func (p turnPlacer) spawnRow(run *SubagentRun) int {
	if p.agent == "codex" {
		if run.RootTurn != nil {
			return p.ownership.row(logref.Ref{}, run.RootTurn)
		}
		// The root call can be proved even when there is no turn to link.
		if run.RootSpawn != nil && p.ownership.row(*run.RootSpawn, nil) == 0 {
			return 0
		}
		return -1
	}
	if calls := p.spawns[run.CallID]; len(calls) == 1 {
		return p.ownership.row(calls[0].Ref, calls[0].Turn)
	}
	return -1
}

func (p turnPlacer) runPlacement(run *SubagentRun) accounting.Placement {
	i, reason := p.runRow(run)
	if i < 0 {
		return accounting.Unassigned(reason)
	}
	return rowPlacement(i)
}

// place returns the session's accounting input with every call, gap and run
// total the reader left unplaced placed relative to the turns. A run's work
// lies where the run does. A gap in the main log has no known place, since a
// record that cannot be read may itself start a turn.
func (p turnPlacer) place(s *Session) AccountingInput {
	in := s.Accounting
	in.Calls = slices.Clone(in.Calls)
	for i := range in.Calls {
		c := &in.Calls[i]
		if c.Placement != (accounting.Placement{}) {
			continue
		}
		if c.Run != nil {
			c.Placement = p.runPlacement(c.Run)
		} else if row, reason := p.mainCallRow(*c); row < 0 {
			c.Placement = accounting.Unknown(reason)
		} else {
			c.Placement = rowPlacement(row)
		}
	}
	in.Gaps = slices.Clone(in.Gaps)
	for i := range in.Gaps {
		g := &in.Gaps[i]
		if g.Placement != (accounting.Placement{}) {
			continue
		}
		if g.Run != nil {
			g.Placement = p.runPlacement(g.Run)
		} else {
			g.Placement = accounting.Unknown(g.Reason)
		}
	}
	runs := make(map[accounting.LogScope]accounting.Placement, len(s.SubagentRuns))
	for _, run := range s.SubagentRuns {
		runs[accounting.RunLog(accounting.RunKey(run.ID))] = p.runPlacement(run)
	}
	in.RunCumulatives = slices.Clone(in.RunCumulatives)
	for i := range in.RunCumulatives {
		c := &in.RunCumulatives[i]
		if c.Placement == (accounting.Placement{}) {
			c.Placement = runs[c.Scope]
		}
	}
	return in
}

// countTurnRuns counts each row's runs, and the runs no row holds with the
// first reason why.
func countTurnRuns(s *Session, placer turnPlacer, resources []turnResources) (unassigned int64, unassignedReason string) {
	for _, run := range s.SubagentRuns {
		if i, reason := placer.runRow(run); i >= 0 {
			resources[i].runs++
		} else {
			unassigned++
			unassignedReason = firstReason(unassignedReason, reason)
		}
	}
	return unassigned, unassignedReason
}
