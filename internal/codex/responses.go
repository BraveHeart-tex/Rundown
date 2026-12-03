package codex

import "github.com/BraveHeart-tex/Rundown/internal/analysis"

type responseUsageReader struct {
	byID    map[string]*responseUsage
	ordered []*responseUsage
}

type responseUsage struct {
	analysis.UsageRecord
	span          *analysis.Turn
	conflictingID bool
	multipleSpans bool
}

func (r *responseUsageReader) record(p payload, ref analysis.Ref, span *analysis.Turn) {
	if p.ResponseID == "" && p.Usage == nil {
		return
	}
	response := r.byID[p.ResponseID]
	if response == nil {
		response = &responseUsage{}
		if p.ResponseID != "" {
			r.byID[p.ResponseID] = response
		}
	}
	if p.TurnID != "" {
		if response.RecordedTurnID == "" {
			response.RecordedTurnID = p.TurnID
		} else if response.RecordedTurnID != p.TurnID {
			response.conflictingID = true
		}
	}
	if p.Usage == nil {
		return
	}
	if response.Line != 0 {
		response.multipleSpans = response.multipleSpans || response.span != span
		return
	}
	// Keep the first recorded counts even if another record supplies the ID.
	response.Ref, response.ResponseID, response.Usage = ref, p.ResponseID, p.Usage.toAnalysis()
	response.span = span
	r.ordered = append(r.ordered, response)
}

func (r *responseUsage) resolve(turns map[string]*analysis.Turn, startCounts map[string]int, ownWorkReason string) analysis.UsageRecord {
	record := r.UsageRecord
	switch {
	case r.conflictingID:
		record.RecordedTurnID = ""
		record.TurnUnavailableReason = "response records conflicting turn IDs"
	case ownWorkReason != "":
		record.TurnUnavailableReason = ownWorkReason
	case record.RecordedTurnID != "":
		if startCounts[record.RecordedTurnID] == 1 {
			record.Turn = turns[record.RecordedTurnID]
		} else {
			record.TurnUnavailableReason = "recorded turn ID has no unique covered start"
		}
	case r.multipleSpans || r.span == nil || startCounts[r.span.ID] != 1:
		record.TurnUnavailableReason = "response without a turn ID has no unique covered log-order span"
	default:
		record.Turn = r.span
	}
	return record
}
