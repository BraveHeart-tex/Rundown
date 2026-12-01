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

	"github.com/BraveHeart-tex/Rundown/internal/analysis"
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
	ID      string          `json:"id"`
	Content json.RawMessage `json:"content"`
	Usage   *usage          `json:"usage"`
}

// contentBlock is one element of a message's content array.
type contentBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	ToolUseID string          `json:"tool_use_id"`
	IsError   *bool           `json:"is_error"`
	Content   json.RawMessage `json:"content"`
}

// deniedPrefix opens the tool_result Claude Code records when the developer
// rejects a tool use.
const deniedPrefix = "The user doesn't want to proceed with this tool use."

// denied reports whether a tool_result's content, a string or an array of
// text blocks, records a permission denial.
func (b contentBlock) denied() bool {
	text, _ := message{Content: b.Content}.parts()
	return strings.HasPrefix(strings.TrimSpace(text), deniedPrefix)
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
	InputTokens              int64 `json:"input_tokens"`
	CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
	CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
	OutputTokens             int64 `json:"output_tokens"`
	OutputTokensDetails      *struct {
		ThinkingTokens int64 `json:"thinking_tokens"`
	} `json:"output_tokens_details"`
}

// toAnalysis maps Anthropic usage onto the shared meanings: input counts
// every prompt token, including cache writes and reads, and cached input is
// the cache reads within it. Total is input plus output.
func (u usage) toAnalysis() analysis.TokenUsage {
	in := u.InputTokens + u.CacheCreationInputTokens + u.CacheReadInputTokens
	t := analysis.TokenUsage{
		Input:       in,
		CachedInput: u.CacheReadInputTokens,
		Output:      u.OutputTokens,
		Total:       in + u.OutputTokens,
	}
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
	usage            int // index in Session.Responses, or -1
	cost             int // index in Session.Costs, or -1
	thinkingRecorded bool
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
// session. A full read also reads the session's subagent logs; a read up to
// a line cannot scope them, so its token usage is unavailable when the
// session has any.
func ReadBefore(path string, before int) (*analysis.Session, error) {
	s, thinking, err := readLog(path, before)
	if err != nil {
		return nil, err
	}
	logs, err := subagentLogs(path)
	switch {
	case err != nil:
		s.UsageUnavailableReason = err.Error()
	case before > 0 && len(logs) > 0:
		s.UsageUnavailableReason = "subagent logs are not scoped to the request turn"
		s.SubagentRunsUnavailableReason = s.UsageUnavailableReason
	case before == 0:
		thinking = append(thinking, readSubagents(s, logs)...)
	}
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

// subagentLogs returns the subagent logs Claude Code wrote for the session
// log at path: <id>/subagents/agent-<agentId>.jsonl beside it.
func subagentLogs(path string) ([]string, error) {
	dir := filepath.Join(strings.TrimSuffix(path, ".jsonl"), "subagents")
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

// readSubagents adds each subagent log's responses to s as one subagent run
// and returns whether each added response records thinking tokens. A
// response whose message id s already holds counts once. Costs are not read:
// the main log's cost covers its subagents. A log that cannot be read makes
// the session's token usage unavailable.
func readSubagents(s *analysis.Session, logs []string) []bool {
	seen := map[string]bool{}
	for _, r := range s.Responses {
		seen[r.ResponseID] = true
	}
	var thinking []bool
	for _, l := range logs {
		sub, subThinking, err := readLog(l, 0)
		if err != nil {
			if s.UsageUnavailableReason == "" {
				s.UsageUnavailableReason = "a subagent log cannot be read: " + err.Error()
			}
			continue
		}
		run := &analysis.SubagentRun{ID: strings.TrimPrefix(LogID(l), "agent-"), Log: l}
		s.SubagentRuns = append(s.SubagentRuns, run)
		s.Logs = append(s.Logs, l)
		s.RecordsRead += sub.RecordsRead
		s.RecordsSkipped += sub.RecordsSkipped
		for i, r := range sub.Responses {
			// A line-numbered id names a record, not a message, so it can
			// repeat across logs without naming the same response.
			if !strings.HasPrefix(r.ResponseID, lineIDPrefix) {
				if seen[r.ResponseID] {
					continue
				}
				seen[r.ResponseID] = true
			}
			r.Run = run
			s.Responses = append(s.Responses, r)
			thinking = append(thinking, subThinking[i])
		}
	}
	return thinking
}

// lineIDPrefix opens the id of a response that records neither a message id
// nor a request id.
const lineIDPrefix = "line:"

// readLog parses one log and returns whether each response records thinking
// tokens, in Responses order.
func readLog(path string, before int) (*analysis.Session, []bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()

	s := &analysis.Session{Agent: "claude-code", Logs: []string{path}, ToolResultsLinked: true}
	var current *analysis.Turn
	responses := map[string]*response{}
	var order []*response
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
			continue
		}
		var ts time.Time
		if r.Timestamp != "" {
			if ts, err = time.Parse(time.RFC3339Nano, r.Timestamp); err != nil {
				s.RecordsSkipped++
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
		if r.Timestamp == "" {
			continue
		}
		name := r.Type
		if r.Subtype != "" {
			name += ":" + r.Subtype
		}
		ref := analysis.Ref{Log: path, Line: line, Timestamp: ts, Record: name}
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
			if id == "" {
				id = lineIDPrefix + strconv.Itoa(line)
			}
			resp, ok := responses[id]
			if !ok {
				resp = &response{usage: -1, cost: -1}
				responses[id] = resp
			}
			if m.Usage != nil {
				rec := analysis.UsageRecord{Ref: ref, ResponseID: id, Usage: m.Usage.toAnalysis()}
				if resp.usage < 0 {
					resp.usage = len(s.Responses)
					s.Responses = append(s.Responses, rec)
					order = append(order, resp)
				} else {
					s.Responses[resp.usage] = rec
				}
				resp.thinkingRecorded = m.Usage.OutputTokensDetails != nil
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
				if b.Type != "tool_use" || b.ID != "" && seenToolUses[b.ID] {
					continue
				}
				seenToolUses[b.ID] = true
				name := b.Name
				if name == "" {
					name = b.Type
				}
				s.ToolCalls = append(s.ToolCalls, analysis.ToolCall{Ref: ref, Name: name, ID: b.ID, Turn: current, ResponseID: id})
			}
		case "user":
			hasToolResult := false
			for _, b := range blocks {
				if b.Type != "tool_result" {
					continue
				}
				hasToolResult = true
				o := analysis.ToolOutcome{Ref: ref, Kind: "tool_result", Failed: b.IsError != nil && *b.IsError, CallID: b.ToolUseID}
				if o.Failed {
					o.Detail = "tool_result " + b.ToolUseID + " recorded is_error"
					if b.denied() {
						o.Denied = true
						o.Detail += "; the user denied the tool use"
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
				current = &analysis.Turn{ID: id, Started: refPtr(ref), Injected: r.injected(text)}
				s.Turns = append(s.Turns, current)
			}
		case "queue-operation":
			var queued string
			_ = json.Unmarshal(r.Content, &queued)
			if !strings.HasPrefix(strings.TrimSpace(queued), notificationPrefix) {
				s.Queued = append(s.Queued, ref)
			}
		case "system":
			if r.Subtype != "turn_duration" || r.DurationMS == nil {
				break
			}
			switch {
			case current == nil:
				// A duration with no recorded prompt, as Codex reports a
				// task_complete without a task_started.
				current = &analysis.Turn{ID: r.UUID}
				s.Turns = append(s.Turns, current)
			case current.Completed != nil || current.Aborted != nil:
				continue
			}
			current.Completed = refPtr(ref)
			current.DurationMS = r.DurationMS
		}
	}
	if err := sc.Err(); err != nil {
		return nil, nil, fmt.Errorf("read %s: %w", path, err)
	}
	if s.RecordsRead == 0 && before == 0 {
		return nil, nil, fmt.Errorf("%s contains no Claude Code log records", path)
	}

	priced := 0
	thinking := make([]bool, len(order))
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
	return s, thinking, nil
}

func refPtr(r analysis.Ref) *analysis.Ref { return &r }
