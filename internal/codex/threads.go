package codex

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/BraveHeart-tex/Rundown/internal/analysis"
)

// ReadThreads adds the usage and tool activity of rollouts whose first
// session_meta names s as their root, including nested threads.
func ReadThreads(s *analysis.Session, logs []string) {
	if s.Thread || s.ID == "" {
		return
	}
	mainUsageRecorded := s.Cumulative != nil || len(s.Responses) > 0
	parents := map[string]spawnIndex{}
	type rollout struct {
		path    string
		meta    payload
		session *analysis.Session
		err     error
	}
	var threads []rollout
	seen := map[string]bool{s.ID: true}
	for _, path := range logs {
		if path == s.Logs[0] {
			continue
		}
		meta, err := firstMeta(path)
		if err != nil {
			threadCoverageGap(s, fmt.Sprintf("cannot check %s for Codex thread metadata: %v", path, err))
			continue
		}
		if !isThread(meta.Source) {
			continue
		}
		if meta.SessionID == "" {
			threadCoverageGap(s, fmt.Sprintf("Codex thread %s has no recorded root session_id", path))
			continue
		}
		if meta.SessionID != s.ID {
			continue
		}
		if seen[meta.ID] {
			s.Logs = append(s.Logs, path)
			delete(parents, meta.ID)
			threadCoverageGap(s, fmt.Sprintf("multiple rollouts record thread %s", meta.ID))
			continue
		}
		seen[meta.ID] = true
		spawns := spawnIndex{}
		thread, err := read(path, 0, spawns)
		if err == nil && thread.ID != "" && thread.ID == meta.ID && thread.Thread && thread.OwnWorkUnavailableReason == "" {
			parents[meta.ID] = spawns
		}
		threads = append(threads, rollout{path, meta, thread, err})
	}
	if len(threads) == 0 {
		return
	}
	// Read the full root log for attribution. An output written after the
	// cutoff can still identify a call on an earlier turn.
	rootSpawns := spawnIndex{}
	if root, err := read(s.Logs[0], 0, rootSpawns); err == nil && root.ID == s.ID && !root.Thread && root.OwnWorkUnavailableReason == "" {
		parents[s.ID] = rootSpawns
	}
	links := make(map[string]spawnLink, len(threads))
	for _, thread := range threads {
		parent := thread.meta.ParentThreadID
		call, reason := parents[parent].match(thread.meta)
		links[thread.meta.ID] = spawnLink{parent, call, reason}
	}
	// Resolve to the selected session's covered turns. The full root reread
	// can identify a spawn output after the cutoff but does not own the turn.
	rootTurns := map[int]*analysis.Turn{}
	for _, call := range s.ToolCalls {
		if call.Name == "spawn_agent" && call.Turn != nil && call.Turn.ID != "" &&
			call.Turn.Started != nil && call.Turn.Started.Line < call.Line {
			rootTurns[call.Line] = call.Turn
		}
	}
	for _, thread := range threads {
		link := links[thread.meta.ID]
		rootCall, rootReason := rootSpawn(links, s.ID, thread.meta.ID)
		if s.Cutoff != nil {
			if rootCall == nil {
				s.Logs = append(s.Logs, thread.path)
				threadCoverageGap(s, fmt.Sprintf("Codex thread %s cannot be placed before the request turn: %s", thread.meta.ID, rootReason))
				continue
			}
			if rootCall.Line >= s.Cutoff.Line {
				continue
			}
		}
		var rootTurn *analysis.Turn
		if rootCall != nil {
			rootTurn = rootTurns[rootCall.Line]
			if rootTurn == nil {
				rootReason = "root spawn call has no covered turn"
			}
		}
		s.Logs = append(s.Logs, thread.path)
		err := thread.err
		if err == nil {
			err = addRun(s, thread.session, thread.path, thread.meta, link, rootCall, rootTurn, rootReason)
		}
		if err != nil {
			threadCoverageGap(s, fmt.Sprintf("Codex thread %s cannot be included: %v", thread.path, err))
		}
	}
	if len(s.SubagentRuns) > 0 && !mainUsageRecorded && s.UsageUnavailableReason == "" {
		s.UsageUnavailableReason = "no token usage recorded for the main thread"
	}
}

func threadCoverageGap(s *analysis.Session, reason string) {
	if s.ToolActivityUnavailableReason == "" {
		s.ToolActivityUnavailableReason = reason
	}
	if s.UsageUnavailableReason == "" {
		s.UsageUnavailableReason = reason
	}
}

type spawnLink struct {
	parentID string
	call     *analysis.ToolCall
	reason   string
}

// rootSpawn follows the recorded call in each immediate parent until it
// reaches a call on the selected root log, the only log with the cutoff.
func rootSpawn(links map[string]spawnLink, rootID, threadID string) (*analysis.ToolCall, string) {
	seen := map[string]bool{}
	for !seen[threadID] {
		seen[threadID] = true
		link, ok := links[threadID]
		if !ok {
			return nil, fmt.Sprintf("no spawn link recorded for ancestor thread %s", threadID)
		}
		if link.call == nil {
			return nil, fmt.Sprintf("spawn link for thread %s is unknown: %s", threadID, link.reason)
		}
		if link.parentID == rootID {
			return link.call, ""
		}
		threadID = link.parentID
	}
	return nil, fmt.Sprintf("cycle in spawn links through thread %s", threadID)
}

func firstMeta(path string) (payload, error) {
	f, err := os.Open(path)
	if err != nil {
		return payload{}, err
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64<<10), 1<<30)
	for sc.Scan() {
		var env envelope
		if json.Unmarshal(sc.Bytes(), &env) == nil && env.Type == "session_meta" {
			var meta payload
			err := json.Unmarshal(env.Payload, &meta)
			return meta, err
		}
	}
	if err := sc.Err(); err != nil {
		return payload{}, err
	}
	return payload{}, errors.New("no readable session_meta record")
}

func addRun(s, thread *analysis.Session, path string, meta payload, link spawnLink, rootCall *analysis.ToolCall, rootTurn *analysis.Turn, rootReason string) error {
	switch {
	case thread.ID == "" || thread.ID != meta.ID || !thread.Thread:
		return fmt.Errorf("thread identity could not be verified")
	case thread.OwnWorkUnavailableReason != "":
		return errors.New(thread.OwnWorkUnavailableReason)
	case thread.RecordsSkipped > 0:
		return fmt.Errorf("%d records could not be read", thread.RecordsSkipped)
	}
	run := &analysis.SubagentRun{
		ID: thread.ID, Log: path, Source: meta.ThreadSource, Cumulative: thread.Cumulative,
		SpawnTool: "spawn_agent", UnlinkedReason: link.reason,
		RootTurn: rootTurn, RootTurnUnavailableReason: rootReason,
	}
	if rootCall != nil {
		run.RootSpawn = &rootCall.Ref
	}
	if link.call != nil {
		run.CallID, run.Turn = link.call.ID, link.call.Turn
	}
	for _, toolCall := range thread.ToolCalls {
		toolCall.Run = run
		s.ToolCalls = append(s.ToolCalls, toolCall)
	}
	s.ToolOutcomes = append(s.ToolOutcomes, thread.ToolOutcomes...)
	s.SubagentRuns = append(s.SubagentRuns, run)
	if thread.Cumulative == nil && len(thread.Responses) == 0 {
		if s.UsageUnavailableReason == "" {
			s.UsageUnavailableReason = fmt.Sprintf("Codex thread %s cannot be included: no token usage recorded", path)
		}
		return nil
	}
	for _, response := range thread.Responses {
		response.Run = run
		s.Responses = append(s.Responses, response)
	}
	return nil
}
