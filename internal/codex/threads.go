package codex

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/BraveHeart-tex/Rundown/internal/analysis"
)

// ReadThreads adds the token usage of rollouts whose first session_meta names
// s as their root, including threads spawned by another thread.
func ReadThreads(s *analysis.Session, logs []string) {
	if s.Thread || s.ID == "" {
		return
	}
	mainUsageRecorded := s.Cumulative != nil || len(s.Responses) > 0
	for _, path := range logs {
		if LogID(path) == s.ID {
			continue
		}
		meta, err := firstMeta(path)
		if err != nil {
			if s.UsageUnavailableReason == "" {
				s.UsageUnavailableReason = fmt.Sprintf("cannot check %s for Codex thread metadata: %v", path, err)
			}
			continue
		}
		if meta.SessionID != s.ID || !isThread(meta.Source) {
			continue
		}
		s.Logs = append(s.Logs, path)
		if s.Cutoff != nil {
			s.UsageUnavailableReason = "Codex thread usage cannot be placed before the request turn"
			continue
		}
		if err := readRun(s, path, meta); err != nil && s.UsageUnavailableReason == "" {
			s.UsageUnavailableReason = fmt.Sprintf("Codex thread %s cannot be included: %v", path, err)
		}
	}
	if len(s.SubagentRuns) > 0 && !mainUsageRecorded && s.UsageUnavailableReason == "" {
		s.UsageUnavailableReason = "no token usage recorded for the main thread"
	}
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

func readRun(s *analysis.Session, path string, meta payload) error {
	for _, run := range s.SubagentRuns {
		if run.ID == meta.ID {
			return fmt.Errorf("multiple rollouts record thread %s", meta.ID)
		}
	}
	thread, err := read(path, 0, true)
	if err != nil {
		return err
	}
	switch {
	case thread.ID == "" || thread.ID != meta.ID || !thread.Thread:
		return fmt.Errorf("thread identity could not be verified")
	case thread.OwnWorkUnavailableReason != "":
		return errors.New(thread.OwnWorkUnavailableReason)
	case thread.RecordsSkipped > 0:
		return fmt.Errorf("%d records could not be read", thread.RecordsSkipped)
	case thread.Cumulative == nil && len(thread.Responses) == 0:
		return fmt.Errorf("no token usage recorded")
	}
	run := &analysis.SubagentRun{ID: thread.ID, Log: path, Source: meta.ThreadSource, Cumulative: thread.Cumulative}
	s.SubagentRuns = append(s.SubagentRuns, run)
	for _, response := range thread.Responses {
		response.Run = run
		s.Responses = append(s.Responses, response)
	}
	return nil
}
