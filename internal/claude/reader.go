// Package claude reads Claude Code session logs (JSON Lines) into an
// analysis.Session.
package claude

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/BraveHeart-tex/Rundown/internal/accounting"
	"github.com/BraveHeart-tex/Rundown/internal/analysis"
	"github.com/BraveHeart-tex/Rundown/internal/logref"
)

type record struct {
	Type        string          `json:"type"`
	Subtype     string          `json:"subtype"`
	Timestamp   string          `json:"timestamp"`
	SessionID   string          `json:"sessionId"`
	CWD         string          `json:"cwd"`
	Version     string          `json:"version"`
	UUID        string          `json:"uuid"`
	PromptID    string          `json:"promptId"`
	IsMeta      bool            `json:"isMeta"`
	IsSidechain bool            `json:"isSidechain"`
	IsCompact   bool            `json:"isCompactSummary"`
	DurationMS  *int64          `json:"durationMs"`
	RequestID   string          `json:"requestId"`
	CostUSD     *float64        `json:"costUSD"`
	Message     json.RawMessage `json:"message"`
	// Origin says who produced a user record; absent in older versions.
	Origin *struct {
		Kind string `json:"kind"`
	} `json:"origin"`
	// Content is a queue-operation's queued input.
	Content json.RawMessage `json:"content"`
}

// notificationPrefix opens the text of a background-task notification
// Claude Code injects as a user record.
const notificationPrefix = "<task-notification>"

// injected reports whether a main-thread user record with prompt text was
// written by Claude Code rather than sent by the developer: its origin.kind
// is present and not human, or, without an origin, its text is a task
// notification.
func (r record) injected(text string) bool {
	if r.Origin != nil {
		return r.Origin.Kind != "" && r.Origin.Kind != "human"
	}
	return strings.HasPrefix(text, notificationPrefix)
}

type message struct {
	Model      string          `json:"model"`
	ID         string          `json:"id"`
	StopReason string          `json:"stop_reason"`
	Content    json.RawMessage `json:"content"`
	Usage      *usage          `json:"usage"`
}

// contentBlock is one element of a message's content array.
type contentBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	IsError   *bool           `json:"is_error"`
	Content   json.RawMessage `json:"content"`
	Source    *struct {
		Data string `json:"data"`
	} `json:"source"`
}

// resultSize counts the characters of a tool result's text content and,
// apart from them, its image blocks and their encoded bytes.
func (b contentBlock) resultSize() (chars int64, images int, imageBytes int64) {
	text, blocks := message{Content: b.Content}.parts()
	if blocks == nil {
		return int64(utf8.RuneCountInString(text)), 0, 0
	}
	for _, block := range blocks {
		switch block.Type {
		case "text":
			chars += int64(utf8.RuneCountInString(block.Text))
		case "image":
			images++
			if block.Source != nil {
				imageBytes += int64(len(block.Source.Data))
			}
		}
	}
	return chars, images, imageBytes
}

// denialSource classifies the decoded text of a failed tool result.
func denialSource(text string) string {
	text = strings.TrimSpace(text)
	switch {
	case strings.HasPrefix(text, "The user doesn't want to proceed with this tool use."):
		return "user"
	case strings.HasPrefix(text, "Permission for this action was denied by the Claude Code auto mode classifier"):
		return "auto_mode"
	case strings.HasPrefix(text, "Permission for this command was denied by a built-in Claude Code safety check"):
		return "safety_check"
	case strings.HasPrefix(text, "The server-side auto mode classifier gave no verdict"):
		return "auto_mode_no_verdict"
	default:
		return ""
	}
}

func (b contentBlock) inputSummary(name string) string {
	var input struct {
		Command      string `json:"command"`
		FilePath     string `json:"file_path"`
		NotebookPath string `json:"notebook_path"`
	}
	if json.Unmarshal(b.Input, &input) != nil {
		return name
	}
	var summary string
	switch name {
	case "Bash":
		summary, _, _ = strings.Cut(input.Command, "\n")
		summary = strings.TrimSpace(summary)
	case "Read", "Edit", "Write", "MultiEdit":
		summary = input.FilePath
	case "NotebookEdit":
		summary = input.NotebookPath
	}
	if summary == "" {
		return name
	}
	return summary
}

func (b contentBlock) failureOutput() (errorLine string, exitCode *int, outputEmpty bool, deniedBy string) {
	text, blocks := message{Content: b.Content}.parts()
	hasNonText := false
	if len(blocks) > 0 {
		var parts []string
		for _, block := range blocks {
			if block.Type == "text" {
				parts = append(parts, block.Text)
			} else {
				hasNonText = true
			}
		}
		text = strings.Join(parts, "\n")
	}
	deniedBy = denialSource(text)
	if len(blocks) == 0 || blocks[0].Type == "text" {
		line, rest, _ := strings.Cut(text, "\n")
		if raw, ok := strings.CutPrefix(strings.TrimRight(line, "\r \t"), "Exit code "); ok {
			if code, err := strconv.Atoi(raw); err == nil {
				exitCode = &code
				text = rest
			}
		}
	}
	for line := range strings.SplitSeq(text, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			return line, exitCode, false, deniedBy
		}
	}
	return "", exitCode, exitCode != nil && !hasNonText, deniedBy
}

// parts returns the message's content as plain text and its content blocks.
// Content is either a string or an array of blocks; text is the string, or
// the first text block.
func (m message) parts() (text string, blocks []contentBlock) {
	if json.Unmarshal(m.Content, &text) == nil {
		return text, nil
	}
	if json.Unmarshal(m.Content, &blocks) != nil {
		return "", nil
	}
	for _, b := range blocks {
		if b.Type == "text" {
			return b.Text, blocks
		}
	}
	return "", blocks
}

type usage struct {
	InputTokens              *int64 `json:"input_tokens"`
	CacheCreationInputTokens *int64 `json:"cache_creation_input_tokens"`
	CacheReadInputTokens     *int64 `json:"cache_read_input_tokens"`
	OutputTokens             *int64 `json:"output_tokens"`
	OutputTokensDetails      *struct {
		ThinkingTokens int64 `json:"thinking_tokens"`
	} `json:"output_tokens_details"`
}

func orZero(n *int64) int64 {
	if n == nil {
		return 0
	}
	return *n
}

// toAnalysis maps Anthropic usage onto the shared meanings: input counts
// every prompt token, including cache writes and reads, and cached input is
// the cache reads within it. Total is input plus output.
func (u usage) toAnalysis() analysis.TokenUsage {
	t := analysis.TokenUsage{
		UncachedInput:     orZero(u.InputTokens),
		CachedInput:       orZero(u.CacheReadInputTokens),
		CacheWriteMissing: u.CacheCreationInputTokens == nil,
		Output:            orZero(u.OutputTokens),
	}
	if u.CacheCreationInputTokens != nil {
		t.CacheWriteInput = *u.CacheCreationInputTokens
	}
	t.Input = t.UncachedInput + t.CachedInput + t.CacheWriteInput
	t.Total = t.Input + t.Output
	if u.OutputTokensDetails != nil {
		t.ReasoningOutput = u.OutputTokensDetails.ThinkingTokens
	}
	return t
}

// Recognizes reports whether line is a Claude Code log record: a JSON object
// with a type and a sessionId and no Codex payload.
func Recognizes(line []byte) bool {
	var r struct {
		Type      string          `json:"type"`
		SessionID string          `json:"sessionId"`
		Payload   json.RawMessage `json:"payload"`
	}
	return json.Unmarshal(line, &r) == nil && r.Type != "" && r.SessionID != "" && r.Payload == nil
}

// response collects every record Claude Code wrote for one model response.
type response struct {
	main             int // index in Session.MainThreadResponses, or -1
	usage            int // index in Session.Responses, or -1
	cost             int // index in Session.Costs, or -1
	thinkingRecorded bool
	seenOnMainThread bool
	sidechain        bool // a model response on a sidechain

	id    string
	hasID bool // id is a message or request id, not a line id
	// call reports a model call. A <synthetic> record, which Claude Code writes
	// itself, shows none and supplies neither ref nor lastUsage.
	call bool
	// ref is the first record that showed the call, and lastUsage the usage of
	// the last record that reports it, at usageRef.
	ref       logref.Ref
	lastUsage *usage
	usageRef  logref.Ref
}

// Read parses one Claude Code session log. Lines that are not JSON objects,
// or carry an unparsable timestamp, are counted as skipped rather than
// failing the read. Metadata records without a timestamp are read but do not
// affect the coverage span.
func Read(path string) (*analysis.Session, error) {
	return ReadBefore(path, 0)
}

// ReadBefore parses the records before line before, or every record when
// before is 0. A log with no records before that line reads as an empty
// session. It also reads the session's subagent logs; a read up to a line
// keeps only the runs spawned by an Agent call before it, and its token
// usage and tool activity are unavailable when a run cannot be placed
// against that line.
func ReadBefore(path string, before int) (*analysis.Session, error) {
	s, thinking, _, err := readLog(path, before, nil)
	if err != nil {
		return nil, err
	}
	logs, err := subagentLogs(path)
	switch {
	case err != nil:
		s.ToolActivityUnavailableReason = err.Error()
		s.Accounting.Gaps = append(s.Accounting.Gaps, analysis.AccountedGap{Gap: accounting.Gap{
			Scope:     accounting.RunLog(unlistableRuns),
			Placement: accounting.Unknown("the subagent logs cannot be listed, so the runs they hold are unknown"),
			Ref:       logref.Ref{Log: subagentDir(path)},
			Reason:    err.Error(),
		}})
	case len(logs) > 0:
		var later map[string]bool
		if before > 0 {
			full, _, _, err := readLog(path, 0, nil)
			if err != nil {
				return nil, err
			}
			later = agentCalls(full, s)
		}
		thinking = append(thinking, readSubagents(s, logs, later)...)
	}
	s.UsageUnavailableReason = s.ToolActivityUnavailableReason
	recorded := 0
	for _, ok := range thinking {
		if ok {
			recorded++
		}
	}
	if recorded < len(s.Responses) {
		s.ReasoningUnavailableReason = fmt.Sprintf("only %d of %d responses record thinking tokens", recorded, len(s.Responses))
	}
	return s, nil
}

// agentTools names the tool that spawns a subagent: Agent, called Task in
// older Claude Code versions.
var agentTools = map[string]bool{"Agent": true, "Task": true}

// agentCalls returns the ids of the Agent calls full holds and cut does not:
// those at or after the line a read stopped at.
func agentCalls(full, cut *analysis.Session) map[string]bool {
	ids := map[string]bool{}
	for _, c := range full.ToolCalls {
		if agentTools[c.Name] && c.ID != "" {
			ids[c.ID] = true
		}
	}
	for _, c := range cut.ToolCalls {
		delete(ids, c.ID)
	}
	return ids
}

// linkRun links run to the main-thread Agent call named by toolUseId in
// agent-<agentId>.meta.json and returns that toolUseId.
// A run it cannot link gets an UnlinkedReason.
func linkRun(mainCalls []analysis.ToolCall, run *analysis.SubagentRun) string {
	meta := strings.TrimSuffix(run.Log, ".jsonl") + ".meta.json"
	data, err := os.ReadFile(meta)
	if err != nil {
		run.UnlinkedReason = "no readable meta file " + filepath.Base(meta)
		return ""
	}
	var m struct {
		ToolUseID string `json:"toolUseId"`
	}
	if json.Unmarshal(data, &m) != nil || m.ToolUseID == "" {
		run.UnlinkedReason = filepath.Base(meta) + " records no toolUseId"
		return ""
	}
	for _, c := range mainCalls {
		if c.ID == m.ToolUseID && agentTools[c.Name] {
			run.CallID, run.Turn = c.ID, c.Turn
			return m.ToolUseID
		}
	}
	run.UnlinkedReason = "its toolUseId " + m.ToolUseID + " matches no Agent call"
	return m.ToolUseID
}

// subagentDir is the directory of the subagent logs of the session log at path.
func subagentDir(path string) string {
	return filepath.Join(strings.TrimSuffix(path, ".jsonl"), "subagents")
}

// subagentLogs returns the subagent logs Claude Code wrote for the session
// log at path: <id>/subagents/agent-<agentId>.jsonl beside it.
func subagentLogs(path string) ([]string, error) {
	dir := subagentDir(path)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("subagent logs cannot be listed: %w", err)
	}
	var logs []string
	for _, e := range entries {
		n := e.Name()
		if e.Type().IsRegular() && strings.HasPrefix(n, "agent-") && strings.HasSuffix(n, ".jsonl") {
			logs = append(logs, filepath.Join(dir, n))
		}
	}
	return logs, nil
}

// readSubagents adds each subagent log's responses and tool activity as one run
// linked to its spawning Agent call, and returns whether each added response
// records thinking tokens. A response whose message id s already holds
// counts once. Costs are not read: the main log's cost covers its
// subagents. A log that cannot be read makes the session's token usage
// and tool activity unavailable. When later is not nil, a run spawned by
// a call in later is left out. An unlinked run makes those findings
// unavailable because it cannot be placed against the cutoff.
func readSubagents(s *analysis.Session, logs []string, later map[string]bool) []bool {
	seen := map[string]bool{}
	for _, r := range s.Responses {
		seen[r.ResponseID] = true
	}
	mainCalls := s.ToolCalls
	var thinking []bool
	for _, l := range logs {
		run := &analysis.SubagentRun{ID: strings.TrimPrefix(LogID(l), "agent-"), Log: l}
		if id := linkRun(mainCalls, run); later[id] {
			continue
		}
		// A run the cutoff cannot place may or may not lie before it.
		placement := accounting.Placement{}
		if later != nil && run.CallID == "" {
			placement = accounting.Unknown("subagent run " + run.ID + " cannot be placed against the request turn: " + run.UnlinkedReason)
		}
		sub, subThinking, unmeasured, err := readLog(l, 0, run)
		if err != nil {
			if s.ToolActivityUnavailableReason == "" {
				s.ToolActivityUnavailableReason = "a subagent log cannot be read: " + err.Error()
			}
			s.Accounting.Gaps = append(s.Accounting.Gaps, runGap(run, placement, "subagent run "+run.ID+" cannot be read: "+err.Error()))
			continue
		}
		if later != nil && run.CallID == "" {
			if s.ToolActivityUnavailableReason == "" {
				s.ToolActivityUnavailableReason = "subagent run " + run.ID + " cannot be placed against the request turn: " + run.UnlinkedReason
			}
			// Its calls are neither in nor out of the covered work.
			s.Accounting.Gaps = append(s.Accounting.Gaps, runGap(run, placement,
				"inclusion of subagent run "+run.ID+" in the covered work is undetermined: "+run.UnlinkedReason))
		} else {
			s.Accounting.Calls = append(s.Accounting.Calls, sub.Accounting.Calls...)
			s.Accounting.Gaps = append(s.Accounting.Gaps, sub.Accounting.Gaps...)
		}
		for i := range sub.Responses {
			sub.Responses[i].Run = run
		}
		run.Responses = sub.Responses
		run.ResponsesWithoutUsage = unmeasured
		s.SubagentRuns = append(s.SubagentRuns, run)
		s.Logs = append(s.Logs, l)
		s.RecordsRead += sub.RecordsRead
		s.RecordsSkipped += sub.RecordsSkipped
		for _, c := range sub.ToolCalls {
			c.Run = run
			c.Turn = nil
			s.ToolCalls = append(s.ToolCalls, c)
		}
		s.ToolOutcomes = append(s.ToolOutcomes, sub.ToolOutcomes...)
		for i, r := range sub.Responses {
			// A line-numbered id names a record, not a message, so it can
			// repeat across logs without naming the same response.
			if !strings.HasPrefix(r.ResponseID, lineIDPrefix) {
				if seen[r.ResponseID] {
					continue
				}
				seen[r.ResponseID] = true
			}
			s.Responses = append(s.Responses, r)
			thinking = append(thinking, subThinking[i])
		}
	}
	return thinking
}

// lineIDPrefix opens the id of a response that records neither a message id
// nor a request id.
const lineIDPrefix = "line:"

// costSnapshots tracks the latest snapshot and any ambiguity about the process
// that produced the covered snapshots.
type costSnapshots struct {
	latest      *analysis.CostSnapshot
	startTime   *int64
	startReason string
}

func (c *costSnapshots) record(data []byte, ref logref.Ref) {
	var fields struct {
		StartTime           *json.RawMessage `json:"startTime"`
		TotalCostUSD        *float64         `json:"totalCostUSD"`
		HasUnknownModelCost *bool            `json:"hasUnknownModelCost"`
		API                 *json.RawMessage `json:"totalAPIDuration"`
		APIWithoutRetries   *json.RawMessage `json:"totalAPIDurationWithoutRetries"`
		Tool                *json.RawMessage `json:"totalToolDuration"`
	}
	costErr := json.Unmarshal(data, &fields)
	if c.startReason == "" {
		var startTime int64
		switch {
		case fields.StartTime == nil:
			c.startReason = "a covered cost-state snapshot records no startTime"
		case json.Unmarshal(*fields.StartTime, &startTime) != nil:
			c.startReason = "a covered cost-state snapshot has an invalid startTime"
		case c.startTime == nil:
			c.startTime = &startTime
		case startTime != *c.startTime:
			c.startReason = "covered cost-state snapshots disagree on startTime"
		}
	}

	c.latest = &analysis.CostSnapshot{
		Ref:                ref,
		ProcessStartReason: c.startReason,
		API:                snapshotDuration(fields.API, "totalAPIDuration"),
		APIWithoutRetries:  snapshotDuration(fields.APIWithoutRetries, "totalAPIDurationWithoutRetries"),
		Tool:               snapshotDuration(fields.Tool, "totalToolDuration"),
	}
	switch {
	case c.startReason != "":
		c.latest.UnavailableReason = c.startReason
	case costErr != nil:
		c.latest.UnavailableReason = "latest cost-state has invalid cost fields"
	case fields.TotalCostUSD == nil:
		c.latest.UnavailableReason = "latest cost-state records no totalCostUSD"
	case fields.HasUnknownModelCost == nil:
		c.latest.UnavailableReason = "latest cost-state records no hasUnknownModelCost"
	case *fields.HasUnknownModelCost:
		c.latest.UnavailableReason = "latest cost-state reports unknown model pricing"
	default:
		c.latest.USD = *fields.TotalCostUSD
	}
}

func snapshotDuration(raw *json.RawMessage, field string) analysis.SnapshotDuration {
	var ms int64
	switch {
	case raw == nil:
		return analysis.SnapshotDuration{Reason: "latest cost-state records no " + field}
	case json.Unmarshal(*raw, &ms) != nil || ms < 0:
		return analysis.SnapshotDuration{Reason: "latest cost-state has an invalid " + field}
	default:
		return analysis.SnapshotDuration{MS: ms}
	}
}

// readLog parses one log and returns whether each response records thinking
// tokens, in Responses order, and how many sidechain responses record no
// usage, which Responses cannot hold. Its accounting input belongs to run's
// log, or to the main log when run is nil.
func readLog(path string, before int, run *analysis.SubagentRun) (*analysis.Session, []bool, int, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, 0, err
	}
	defer f.Close()

	s := &analysis.Session{Agent: "claude-code", Logs: []string{path}, ToolResultsLinked: true, TracksObservedActivity: true}
	var current *analysis.Turn
	var lastMainResponse *response
	var completion *logref.Ref
	var lastToolUseLine int
	var costs costSnapshots
	responses := map[string]*response{}
	var order []*response
	var calls []*response // every model call, in the order its first record appears
	seenToolUses := map[string]bool{}

	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 1<<20), 1<<30)
	line := 0
	for sc.Scan() {
		line++
		if before > 0 && line >= before {
			break
		}
		if len(sc.Bytes()) == 0 {
			continue
		}
		var r record
		if json.Unmarshal(sc.Bytes(), &r) != nil || r.Type == "" {
			s.RecordsSkipped++
			s.Accounting.Gaps = append(s.Accounting.Gaps, skippedGap(run, path, line, "is not a Claude Code log record"))
			continue
		}
		var ts time.Time
		if r.Timestamp != "" {
			if ts, err = time.Parse(time.RFC3339Nano, r.Timestamp); err != nil {
				s.RecordsSkipped++
				s.Accounting.Gaps = append(s.Accounting.Gaps, skippedGap(run, path, line, "has an unparsable timestamp"))
				continue
			}
		}
		s.RecordsRead++
		if s.ID == "" {
			s.ID = r.SessionID
		}
		if s.CWD == "" {
			s.CWD = r.CWD
		}
		if s.AgentVersion == "" {
			s.AgentVersion = r.Version
		}
		if r.Type == "cost-state" {
			costs.record(sc.Bytes(), logref.Ref{Log: path, Line: line, Timestamp: ts, Record: r.Type})
		}
		if r.Timestamp == "" {
			continue
		}
		name := r.Type
		if r.Subtype != "" {
			name += ":" + r.Subtype
		}
		ref := logref.Ref{Log: path, Line: line, Timestamp: ts, Record: name}
		if s.First == nil || ts.Before(s.First.Timestamp) {
			s.First = refPtr(ref)
		}
		if s.Last == nil || !ts.Before(s.Last.Timestamp) {
			s.Last = refPtr(ref)
		}

		var m message
		_ = json.Unmarshal(r.Message, &m)
		text, blocks := m.parts()

		switch r.Type {
		case "assistant":
			// Claude Code writes one record per content block and repeats
			// the response's usage and cost on each. The last record per
			// response wins, in case earlier ones carry partial counts.
			id := m.ID
			if id == "" {
				id = r.RequestID
			}
			hasResponseID := id != ""
			if !hasResponseID {
				id = lineIDPrefix + strconv.Itoa(line)
			}
			resp, ok := responses[id]
			if !ok {
				resp = &response{main: -1, usage: -1, cost: -1, id: id, hasID: hasResponseID}
				responses[id] = resp
			}
			var main *analysis.ModelResponse
			isModelResponse := m.Model != "<synthetic>" && (hasResponseID || m.Model != "" || m.Usage != nil)
			if isModelResponse && !resp.call {
				resp.call, resp.ref = true, ref
				calls = append(calls, resp)
			}
			if r.IsSidechain && isModelResponse {
				resp.sidechain = true
			}
			if !r.IsSidechain {
				if isModelResponse {
					main = resp.trackMainResponse(s, ref, id, current)
				}
				completion = nil
				// A known response returning after another response makes
				// the final response ambiguous until a new response starts.
				if !resp.seenOnMainThread {
					lastMainResponse = resp
					resp.seenOnMainThread = true
				} else if lastMainResponse != resp {
					lastMainResponse = nil
				}
				if lastMainResponse == resp && hasResponseID && m.StopReason == "end_turn" {
					completion = refPtr(ref)
				}
			}

			if m.Usage != nil {
				rec := analysis.UsageRecord{Ref: ref, ResponseID: id, Usage: m.Usage.toAnalysis()}
				if main != nil {
					main.Usage = &rec
				}
				if resp.usage < 0 {
					resp.usage = len(s.Responses)
					s.Responses = append(s.Responses, rec)
					order = append(order, resp)
				} else {
					s.Responses[resp.usage] = rec
				}
				resp.thinkingRecorded = m.Usage.OutputTokensDetails != nil
				if isModelResponse {
					resp.lastUsage, resp.usageRef = m.Usage, ref
				}
			}
			if r.CostUSD != nil {
				rec := analysis.CostRecord{Ref: ref, USD: *r.CostUSD}
				if resp.cost < 0 {
					resp.cost = len(s.Costs)
					s.Costs = append(s.Costs, rec)
				} else {
					s.Costs[resp.cost] = rec
				}
			}
			for _, b := range blocks {
				if b.Type != "tool_use" {
					continue
				}
				lastToolUseLine = line
				if b.ID != "" && seenToolUses[b.ID] {
					continue
				}
				seenToolUses[b.ID] = true
				name := b.Name
				if name == "" {
					name = b.Type
				}
				s.ToolCalls = append(s.ToolCalls, analysis.ToolCall{Ref: ref, Name: name, ID: b.ID, Turn: current, ResponseID: id, Input: b.inputSummary(name)})
			}
		case "user":
			hasToolResult := false
			for _, b := range blocks {
				if b.Type != "tool_result" {
					continue
				}
				hasToolResult = true
				o := analysis.ToolOutcome{Ref: ref, Kind: "tool_result", Failed: b.IsError != nil && *b.IsError, CallID: b.ToolUseID}
				o.ResultChars, o.ResultImages, o.ResultImageBytes = b.resultSize()
				if o.Failed {
					o.Error, o.ExitCode, o.OutputEmpty, o.DenialSource = b.failureOutput()
					o.Detail = "tool_result " + b.ToolUseID + " recorded is_error"
					switch o.DenialSource {
					case "":
					case "user":
						o.Detail += "; the user denied the tool use"
					default:
						o.Detail += "; permission to use the tool was denied"
					}
				}
				s.ToolOutcomes = append(s.ToolOutcomes, o)
			}
			if hasToolResult || r.IsMeta || r.IsSidechain || r.IsCompact {
				break
			}
			text = strings.TrimSpace(text)
			switch {
			case strings.HasPrefix(text, "[Request interrupted by user"):
				if current != nil && current.Completed == nil {
					current.Aborted = refPtr(ref)
				}
			case text != "" && !strings.HasPrefix(text, "<local-command-"):
				// A prompt the developer sent on the main thread, or input
				// Claude Code injected there.
				id := r.PromptID
				if id == "" {
					id = r.UUID
				}
				completeFromResponse(current, completion, lastToolUseLine)
				completion, lastMainResponse = nil, nil
				current = &analysis.Turn{ID: id, Started: refPtr(ref), Injected: r.injected(text)}
				s.Turns = append(s.Turns, current)
				continue
			}
		case "queue-operation":
			var queued string
			_ = json.Unmarshal(r.Content, &queued)
			if !strings.HasPrefix(strings.TrimSpace(queued), notificationPrefix) {
				s.Queued = append(s.Queued, ref)
			}
		case "system":
			if r.IsSidechain || r.Subtype != "turn_duration" || r.DurationMS == nil || *r.DurationMS < 0 {
				break
			}
			if current == nil {
				// A duration with no recorded prompt, as Codex reports a
				// task_complete without a task_started.
				current = &analysis.Turn{ID: r.UUID}
				s.Turns = append(s.Turns, current)
			}
			if current.Completed == nil && current.Aborted == nil {
				current.Completed = refPtr(ref)
				current.DurationMS = r.DurationMS
				current.DurationBasis = analysis.Recorded
			}
		}
		if current != nil && !r.IsSidechain {
			current.ActivityEnd = refPtr(ref)
		}
	}
	if err := sc.Err(); err != nil {
		return nil, nil, 0, fmt.Errorf("read %s: %w", path, err)
	}
	if s.RecordsRead == 0 && before == 0 {
		return nil, nil, 0, fmt.Errorf("%s contains no Claude Code log records", path)
	}

	completeFromResponse(current, completion, lastToolUseLine)

	priced := 0
	thinking := make([]bool, len(order))
	unmeasured := 0
	for _, resp := range responses {
		if resp.sidechain && resp.usage < 0 {
			unmeasured++
		}
	}
	for i, resp := range order {
		if resp.cost >= 0 {
			priced++
		}
		thinking[i] = resp.thinkingRecorded
	}
	switch {
	case len(s.Costs) == 0:
		s.CostUnavailableReason = "this Claude Code log records no costUSD"
	case priced < len(order) || len(s.Costs) > priced:
		// A sum over some responses would understate the estimate.
		s.CostUnavailableReason = fmt.Sprintf("only %d of %d responses record costUSD", priced, len(order))
		s.Costs = nil
	}
	s.CostSnapshot = costs.latest
	s.Accounting.Calls = accountedCalls(s, run, calls)
	return s, thinking, unmeasured, nil
}

func (r *response) trackMainResponse(s *analysis.Session, ref logref.Ref, id string, turn *analysis.Turn) *analysis.ModelResponse {
	// A standalone duration marker may create a turn without a start.
	if turn != nil && turn.Started == nil {
		turn = nil
	}
	if r.main < 0 {
		r.main = len(s.MainThreadResponses)
		s.MainThreadResponses = append(s.MainThreadResponses, analysis.ModelResponse{Ref: ref, ResponseID: id, Turn: turn})
	}
	main := &s.MainThreadResponses[r.main]
	if main.TurnUnlinkedReason == "" && main.Turn != turn {
		main.Turn = nil
		main.TurnUnlinkedReason = "response blocks cross a turn start"
	}
	return main
}

// completeFromResponse runs at a turn boundary, when later activity can no
// longer supersede the candidate response within the covered turn.
func completeFromResponse(turn *analysis.Turn, response *logref.Ref, lastToolUseLine int) {
	if turn == nil || turn.Started == nil || turn.Completed != nil || turn.Aborted != nil ||
		response == nil || lastToolUseLine >= response.Line || response.Timestamp.Before(turn.Started.Timestamp) {
		return
	}
	duration := response.Timestamp.Sub(turn.Started.Timestamp).Milliseconds()
	turn.Completed = response
	turn.DurationMS = &duration
	turn.DurationBasis = analysis.Derived
}

func refPtr(r logref.Ref) *logref.Ref { return &r }
