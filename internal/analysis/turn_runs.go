package analysis

import "github.com/BraveHeart-tex/Rundown/internal/logref"

type runResources struct {
	count  int64
	usage  TokenUsage
	reason string
}

func countTurnRuns(s *Session, ownership turnOwnership, resources []turnResources) (runResources, string) {
	// The session response list already deduplicates usage. A verified
	// cumulative own-work total supersedes the run's per-response records.
	usage := make(map[*SubagentRun]TokenUsage)
	largest := make(map[*SubagentRun]*UsageRecord)
	for i := range s.Responses {
		response := &s.Responses[i]
		run := response.Run
		if run == nil {
			continue
		}
		if run.Cumulative == nil {
			total := usage[run]
			total.add(response.Usage)
			usage[run] = total
		}
		if previous := largest[run]; incompleteTurnTotal(s.Agent, response.Usage) == "" &&
			(previous == nil || response.Usage.Total > previous.Usage.Total) {
			largest[run] = response
		}
	}
	mainCalls := make(map[string][]ToolCall)
	if s.Agent == "claude-code" {
		for _, call := range s.ToolCalls {
			if call.Run == nil && call.ID != "" && (call.Name == "Agent" || call.Name == "Task") {
				mainCalls[call.ID] = append(mainCalls[call.ID], call)
			}
		}
	}
	var unassigned runResources
	var unassignedReason string
	for _, run := range s.SubagentRuns {
		i := runTurnRow(s.Agent, run, ownership, mainCalls)
		target := &unassigned
		if i >= 0 {
			target = &resources[i].runs
			if response := largest[run]; response != nil {
				resources[i].observeResponse(response)
			}
		} else {
			unassignedReason = firstReason(unassignedReason, run.RootTurnUnavailableReason, run.UnlinkedReason,
				"at least one subagent run has no proven spawning turn")
		}
		target.count++
		total, hasUsage := usage[run]
		switch {
		case run.Cumulative != nil:
			target.usage.add(run.Cumulative.Usage)
		case s.Agent == "claude-code" && run.ResponsesWithoutUsage > 0:
			target.reason = firstReason(target.reason,
				"subagent run "+run.ID+" has at least one model response with no recorded token usage")
		case hasUsage:
			target.usage.add(total)
		case len(run.Responses) == 0:
			// Claude Code retains the original run responses. If all were
			// deduplicated against the session, the run adds zero tokens.
			target.reason = firstReason(target.reason, "subagent run "+run.ID+" has no recorded token usage")
		}
	}
	return unassigned, unassignedReason
}

func runTurnRow(agent string, run *SubagentRun, ownership turnOwnership, mainCalls map[string][]ToolCall) int {
	if agent == "codex" {
		if run.RootTurn != nil {
			return ownership.row(logref.Ref{}, run.RootTurn)
		}
		// The root call can be proved even when there is no turn to link.
		if run.RootSpawn != nil && ownership.row(*run.RootSpawn, nil) == 0 {
			return 0
		}
		return -1
	}
	if calls := mainCalls[run.CallID]; len(calls) == 1 {
		return ownership.row(calls[0].Ref, calls[0].Turn)
	}
	return -1
}
