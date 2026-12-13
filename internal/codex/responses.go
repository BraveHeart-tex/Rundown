package codex

import (
	"github.com/BraveHeart-tex/Rundown/internal/analysis"
	"github.com/BraveHeart-tex/Rundown/internal/logref"
)

type responseUsageReader struct {
	byID    map[string]*responseUsage
	ordered []*responseUsage
	models  []*responseUsage
}

type responseUsage struct {
	analysis.UsageRecord
	span              *analysis.Turn
	conflictingID     bool
	multipleSpans     bool
	first             logref.Ref
	firstSpan         *analysis.Turn
	modelCrossesSpans bool
}

func (r *responseUsageReader) record(p payload, ref logref.Ref, span *analysis.Turn) {
	if p.ResponseID == "" && p.Usage == nil {
		return
	}
	response := r.byID[p.ResponseID]
	if response == nil {
		response = &responseUsage{first: ref, firstSpan: span}
		response.ResponseID = p.ResponseID
		r.models = append(r.models, response)
		if p.ResponseID != "" {
			r.byID[p.ResponseID] = response
		}
	}
	response.modelCrossesSpans = response.modelCrossesSpans || response.firstSpan != span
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

func (r responseUsage) modelResponse(turns map[string]*analysis.Turn, startCounts map[string]int, ownWorkReason string) analysis.ModelResponse {
	hasUsage := r.Line != 0
	if !hasUsage {
		r.Ref, r.span, r.multipleSpans = r.first, r.firstSpan, r.modelCrossesSpans
	}
	record := r.resolve(turns, startCounts, ownWorkReason)
	model := analysis.ModelResponse{
		Ref: record.Ref, ResponseID: record.ResponseID,
		Turn: record.Turn, TurnUnlinkedReason: record.TurnUnavailableReason,
	}
	if !r.conflictingID && ownWorkReason == "" && record.RecordedTurnID == "" && r.span == nil && !r.multipleSpans {
		model.TurnUnlinkedReason = "" // All eligible records precede any covered start.
	}
	if hasUsage {
		model.Usage = &record
	}
	return model
}
