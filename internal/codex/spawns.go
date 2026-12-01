package codex

import (
	"encoding/json"

	"github.com/BraveHeart-tex/Rundown/internal/analysis"
)

type spawnIndex map[string]spawnRecord

type spawnRecord struct {
	call      *analysis.ToolCall
	callCount int
	taskNames []string
}

func (index spawnIndex) record(p payload, ref analysis.Ref, turn *analysis.Turn) {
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

func (index spawnIndex) match(meta payload) (*analysis.ToolCall, string) {
	var source struct {
		Subagent struct {
			ThreadSpawn struct {
				AgentPath string `json:"agent_path"`
			} `json:"thread_spawn"`
		} `json:"subagent"`
	}
	if json.Unmarshal(meta.Source, &source) != nil || source.Subagent.ThreadSpawn.AgentPath == "" {
		return nil, "thread has no recorded agent_path"
	}
	if index == nil {
		return nil, "immediate parent rollout could not be verified"
	}
	var call *analysis.ToolCall
	path := source.Subagent.ThreadSpawn.AgentPath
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
