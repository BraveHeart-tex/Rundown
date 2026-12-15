package codex

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/BraveHeart-tex/Rundown/internal/analysis"
	"github.com/BraveHeart-tex/Rundown/internal/logfile"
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
		starts  []startRecord
	}
	var threads []rollout
	seen := map[string]bool{s.ID: true}
	for _, path := range logs {
		if path == s.Logs[0] {
			continue
		}
		meta, err := firstMeta(path)
		if err != nil {
			threadCoverageGap(s, path, fmt.Sprintf("cannot check %s for Codex thread metadata: %v", path, err))
			continue
		}
		if !isThread(meta.Source) {
			continue
		}
		if meta.SessionID == "" {
			threadCoverageGap(s, path, fmt.Sprintf("Codex thread %s has no recorded root session_id", path))
			continue
		}
		if meta.SessionID != s.ID {
			continue
		}
		if seen[meta.ID] {
			s.Logs = append(s.Logs, path)
			delete(parents, meta.ID)
			threadCoverageGap(s, path, fmt.Sprintf("multiple rollouts record thread %s", meta.ID))
			continue
		}
		seen[meta.ID] = true
		records := &threadRecords{spawns: spawnIndex{}}
		thread, err := read(path, 0, records)
		if err == nil && thread.ID != "" && thread.ID == meta.ID && thread.Thread && thread.OwnWorkUnavailableReason == "" {
			parents[meta.ID] = records.spawns
		}
		threads = append(threads, rollout{path, meta, thread, err, records.starts})
	}
	if len(threads) == 0 {
		return
	}
	// Read the full root log for attribution. An output written after the
	// cutoff can still identify a call on an earlier turn.
	rootRecords := &threadRecords{spawns: spawnIndex{}}
	if root, err := read(s.Logs[0], 0, rootRecords); err == nil && root.ID == s.ID && !root.Thread && root.OwnWorkUnavailableReason == "" {
		parents[s.ID] = rootRecords.spawns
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
	starts := make([][]startRecord, 0, len(threads))
	for _, thread := range threads {
		starts = append(starts, thread.starts)
	}
	threadRoots := turnRoots(starts)
	for _, thread := range threads {
		link := links[thread.meta.ID]
		rootCall, rootReason := rootSpawn(links, s.ID, thread.meta.ID)
		// A thread without a spawn link, such as a review, can name the
		// root turn it reviewed in its own task_started records.
		var reviewed *analysis.Turn
		var reviewedID string
		if thread.err == nil && agentPath(thread.meta) == "" {
			id, reason := reviewedTurn(thread.starts, threadRoots)
			if reason == "" {
				if reviewed = coveredTurn(s, id); reviewed == nil {
					reason = fmt.Sprintf("turn %s is not a covered turn of root session %s", id, s.ID)
				}
			}
			if reviewed == nil {
				rootReason = fmt.Sprintf("thread %s has no recorded agent_path and no attributable turn: %s", thread.meta.ID, reason)
			}
			reviewedID = id
		}
		if s.Cutoff != nil && reviewed == nil {
			if rootCall == nil && reviewedID != "" && reviewedID == s.Cutoff.TurnID {
				// The thread reviewed the request turn, after the cutoff.
				continue
			}
			if rootCall == nil {
				s.Logs = append(s.Logs, thread.path)
				threadCoverageGap(s, thread.path, fmt.Sprintf("Codex thread %s cannot be placed before the request turn: %s", thread.meta.ID, rootReason))
				continue
			}
			if rootCall.Line >= s.Cutoff.Line {
				continue
			}
		}
		rootTurn := reviewed
		if reviewed != nil {
			rootReason = ""
		} else if rootCall != nil {
			rootTurn = rootTurns[rootCall.Line]
			if rootTurn == nil {
				rootReason = "root spawn call has no covered turn"
			}
		}
		if reviewed == nil {
			reviewedID = ""
		}
		s.Logs = append(s.Logs, thread.path)
		run := threadRun(thread.path, thread.meta, link, rootCall, rootTurn, rootReason, reviewedID)
		err := thread.err
		if err == nil {
			err = addRun(s, thread.session, run)
		}
		if err != nil {
			reason := fmt.Sprintf("Codex thread %s cannot be included: %v", thread.path, err)
			coverageReason(s, reason)
			// The thread is a gap on its own run; the session's other runs keep
			// their totals.
			s.Accounting.Gaps = append(s.Accounting.Gaps, threadGap(run, reason))
		}
	}
	if len(s.SubagentRuns) > 0 && !mainUsageRecorded && s.UsageUnavailableReason == "" {
		s.UsageUnavailableReason = "no token usage recorded for the main thread"
	}
}

// coveredTurn returns the selected session's started turn with id.
func coveredTurn(s *analysis.Session, id string) *analysis.Turn {
	for _, turn := range s.Turns {
		if turn.ID == id && turn.Started != nil {
			return turn
		}
	}
	return nil
}

// threadCoverageGap records a gap in the session's rollouts at path: one
// session-wide reason, and a gap of unknown placement for accounting.
func threadCoverageGap(s *analysis.Session, path, reason string) {
	s.Accounting.Gaps = append(s.Accounting.Gaps, rolloutGap(path, reason))
	coverageReason(s, reason)
}

// ListingFailed records that the session listing under root failed, so any
// thread rollout may be missing.
func ListingFailed(s *analysis.Session, root string, err error) {
	threadCoverageGap(s, root, err.Error())
}

func coverageReason(s *analysis.Session, reason string) {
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
	f, err := logfile.Open(path)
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

// threadRun is the run of the thread rollout at path with its spawn links, and
// none of its usage.
func threadRun(path string, meta payload, link spawnLink, rootCall *analysis.ToolCall, rootTurn *analysis.Turn, rootReason, reviewedID string) *analysis.SubagentRun {
	run := &analysis.SubagentRun{
		ID: meta.ID, Log: path, Source: meta.ThreadSource,
		SpawnTool: "spawn_agent", UnlinkedReason: link.reason,
		RootTurn: rootTurn, RootTurnUnavailableReason: rootReason, ReviewedTurnID: reviewedID,
	}
	if rootCall != nil {
		run.RootSpawn = &rootCall.Ref
	}
	if link.call != nil {
		run.CallID, run.Turn = link.call.ID, link.call.Turn
	}
	return run
}

// addRun adds run and its thread's usage and tool activity to s, or returns
// why the thread cannot be included and leaves s unchanged.
func addRun(s, thread *analysis.Session, run *analysis.SubagentRun) error {
	switch {
	case thread.ID == "" || thread.ID != run.ID || !thread.Thread:
		return fmt.Errorf("thread identity could not be verified")
	case thread.OwnWorkUnavailableReason != "":
		return errors.New(thread.OwnWorkUnavailableReason)
	case thread.RecordsSkipped > 0:
		return fmt.Errorf("%d records could not be read", thread.RecordsSkipped)
	}
	run.Cumulative = thread.Cumulative
	for _, toolCall := range thread.ToolCalls {
		toolCall.Run = run
		s.ToolCalls = append(s.ToolCalls, toolCall)
	}
	s.ToolOutcomes = append(s.ToolOutcomes, thread.ToolOutcomes...)
	s.SubagentRuns = append(s.SubagentRuns, run)
	runAccounting(s, run, thread.Accounting)
	if thread.CallResponsesUnavailableReason != "" && s.CallResponsesUnavailableReason == "" {
		s.CallResponsesUnavailableReason = thread.CallResponsesUnavailableReason
	}
	for _, response := range thread.MainThreadResponses {
		if response.Usage == nil {
			run.ResponsesWithoutUsage++
		}
	}
	if thread.Cumulative == nil && len(thread.Responses) == 0 {
		if s.UsageUnavailableReason == "" {
			s.UsageUnavailableReason = fmt.Sprintf("Codex thread %s cannot be included: no token usage recorded", run.Log)
		}
		return nil
	}
	for _, response := range thread.Responses {
		response.Run = run
		s.Responses = append(s.Responses, response)
		run.Responses = append(run.Responses, response)
	}
	return nil
}
