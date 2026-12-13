package codex

import (
	"encoding/json"
	"fmt"

	"github.com/BraveHeart-tex/Rundown/internal/analysis"
	"github.com/BraveHeart-tex/Rundown/internal/logref"
)

// threadRecords collects what a rollout records for thread attribution.
type threadRecords struct {
	spawns spawnIndex
	// starts holds the task_started records of the rollout's own work.
	starts []startRecord
}

type startRecord struct {
	ref logref.Ref
	p   payload
}

type spawnIndex map[string]spawnRecord

type spawnRecord struct {
	call      *analysis.ToolCall
	callCount int
	taskNames []string
}

func (index spawnIndex) record(p payload, ref logref.Ref, turn *analysis.Turn) {
	if p.CallID == "" {
		return
	}
	record := index[p.CallID]
	switch p.Type {
	case "function_call":
		record.callCount++
		if p.Name == "spawn_agent" {
			if turn != nil && turn.ID == "" {
				turn = nil
			}
			record.call = &analysis.ToolCall{Ref: ref, Name: p.Name, ID: p.CallID, Turn: turn}
		}
	case "function_call_output":
		var output string
		var result struct {
			TaskName string `json:"task_name"`
		}
		if json.Unmarshal(p.Output, &output) != nil || json.Unmarshal([]byte(output), &result) != nil || result.TaskName == "" {
			return
		}
		record.taskNames = append(record.taskNames, result.TaskName)
	default:
		return
	}
	index[p.CallID] = record
}

// agentPath returns the thread_spawn.agent_path a thread's session_meta
// records, or "" when it records none, as for a review thread.
func agentPath(meta payload) string {
	var source struct {
		Subagent struct {
			ThreadSpawn struct {
				AgentPath string `json:"agent_path"`
			} `json:"thread_spawn"`
		} `json:"subagent"`
	}
	if json.Unmarshal(meta.Source, &source) != nil {
		return ""
	}
	return source.Subagent.ThreadSpawn.AgentPath
}

func (index spawnIndex) match(meta payload) (*analysis.ToolCall, string) {
	path := agentPath(meta)
	if path == "" {
		return nil, "thread has no recorded agent_path"
	}
	if index == nil {
		return nil, "immediate parent rollout could not be verified"
	}
	var call *analysis.ToolCall
	for _, record := range index {
		if record.call == nil {
			continue
		}
		matches, conflicts := false, false
		for _, task := range record.taskNames {
			matches = matches || task == path
			conflicts = conflicts || task != path
		}
		if !matches {
			continue
		}
		if call != nil || record.callCount != 1 || conflicts {
			return nil, "ambiguous spawn_agent match in the immediate parent"
		}
		call = record.call
	}
	if call == nil {
		return nil, "no spawn_agent call with a matching output in the immediate parent"
	}
	return call, ""
}

// turnRoots maps each turn ID that a thread's task_started records to the
// root_turn_id recorded with it. A turn recorded without one, or with
// different ones, maps to "".
func turnRoots(threads [][]startRecord) map[string]string {
	roots := map[string]string{}
	for _, starts := range threads {
		for _, start := range starts {
			id := start.p.TurnID
			if id == "" {
				continue
			}
			if root, seen := roots[id]; seen && root != start.p.RootTurnID {
				roots[id] = ""
				continue
			}
			roots[id] = start.p.RootTurnID
		}
	}
	return roots
}

// reviewedTurn returns the one root turn ID that every task_started record of
// a thread without a spawn link names, or why there is none. Each record's
// turn_attribution.parent_turn_id must equal its root_turn_id, or name a turn
// that threadRoots, built from the session's other threads, maps to that same
// root_turn_id: a review of a subagent thread's turn.
func reviewedTurn(starts []startRecord, threadRoots map[string]string) (string, string) {
	if len(starts) == 0 {
		return "", "thread records no task_started naming its turn"
	}
	var id string
	var first logref.Ref
	for _, start := range starts {
		root, parent := start.p.RootTurnID, ""
		if start.p.TurnAttribution != nil {
			parent = start.p.TurnAttribution.ParentTurnID
		}
		switch {
		case root == "":
			return "", fmt.Sprintf("task_started at %s:%d records no root_turn_id", start.ref.Log, start.ref.Line)
		case parent == "":
			return "", fmt.Sprintf("task_started at %s:%d records no turn_attribution.parent_turn_id", start.ref.Log, start.ref.Line)
		case root != parent:
			parentRoot, recorded := threadRoots[parent]
			if !recorded {
				return "", fmt.Sprintf("task_started at %s:%d records conflicting turn IDs: root_turn_id %s, turn_attribution.parent_turn_id %s",
					start.ref.Log, start.ref.Line, root, parent)
			}
			if parentRoot != root {
				return "", fmt.Sprintf("task_started at %s:%d records conflicting turn IDs: root_turn_id %s, turn_attribution.parent_turn_id %s, whose own task_started records root_turn_id %q",
					start.ref.Log, start.ref.Line, root, parent, parentRoot)
			}
		}
		switch {
		case id == "":
			id, first = root, start.ref
		case root != id:
			return "", fmt.Sprintf("task_started records name conflicting turn IDs: %s at %s:%d, %s at %s:%d",
				id, first.Log, first.Line, root, start.ref.Log, start.ref.Line)
		}
	}
	return id, ""
}
