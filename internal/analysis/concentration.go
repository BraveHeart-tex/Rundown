package analysis

import (
	"cmp"
	"fmt"
	"slices"

	"github.com/BraveHeart-tex/Rundown/internal/logref"
)

const noConcentrationTurns = "the session has no covered turns"

func turnConcentration(s *Session, timing, tokens *Finding) Finding {
	report := BuildTurnReport(s)
	totalTokens, _ := measurement(tokens, "total_tokens")
	totalActivity, _ := measurement(timing, "total_observed_activity_ms")
	subagentTokens, _ := measurement(tokens, "subagent_total_tokens")

	tokenReason := firstReason(report.Reason, report.Unassigned.Tokens.Reason)
	activityReason := firstReason(report.Reason, totalActivity.Reason, unreadRecords(s))
	subagentReason := report.Reason
	var tokenLeader, activityLeader *TurnRow
	var mostTokens, mostActivity, attributedTokens int64
	for i := range report.Rows {
		row := &report.Rows[i]
		tokenReason = firstReason(tokenReason, row.Tokens.Total.Reason)
		subagentReason = firstReason(subagentReason, row.SubagentTokens.Reason)
		rowTokens, tokensKnown := row.Tokens.Total.Value.(int64)
		attributedTokens += rowTokens
		if row.Kind == "unattributed" {
			continue
		}
		if row.Start == nil {
			tokenReason = firstReason(tokenReason, "a turn has no covered start")
		}
		if tokensKnown && (tokenLeader == nil || rowTokens > mostTokens) {
			tokenLeader, mostTokens = row, rowTokens
		}
		if activity, ok := row.ObservedActivity.Value.(int64); ok && (activityLeader == nil || activity > mostActivity) {
			activityLeader, mostActivity = row, activity
		}
	}

	subagentReason = firstReason(subagentReason, report.Unassigned.Tokens.Reason)
	unassigned, _ := report.Unassigned.Tokens.Value.(int64)
	if unassigned > 0 {
		tokenReason = firstReason(tokenReason, report.Unassigned.Reason, "some reported tokens have no proven turn ownership")
	}
	// Cumulative usage can account for more tokens than the covered rows explain.
	if total, ok := totalTokens.Value.(int64); ok && total > attributedTokens {
		tokenReason = firstReason(tokenReason, "some reported tokens have no proven turn ownership")
	}

	noTurns := firstReason(report.Reason, noConcentrationTurns)
	if len(s.Turns) == 0 {
		tokenReason, activityReason, subagentReason = noTurns, noTurns, noTurns
	}
	tokenID := concentrationLeaderID("top_token_turn_id", tokenLeader, tokenReason)
	activityID := concentrationLeaderID("top_activity_turn_id", activityLeader, activityReason)
	tokenShare := concentrationShare("top_token_turn_share", mostTokens, totalTokens, tokenID.Reason)
	activityShare := concentrationShare("top_activity_turn_share", mostActivity, totalActivity, activityID.Reason)
	subagentTotal, _ := subagentTokens.Value.(int64)
	subagentShare := concentrationShare("subagent_token_share", subagentTotal, totalTokens, firstReason(subagentReason, subagentTokens.Reason))

	f := Finding{
		ID:    "turn-concentration",
		Title: "Turn concentration",
		Summary: concentrationSummary(tokenID, tokenShare, "reported the most tokens", "Token-leading turn") + " " +
			concentrationSummary(activityID, activityShare, "had the longest observed activity", "Observed-activity leader") + " " +
			subagentShareSummary(subagentShare),
		Measurements: []Measurement{tokenID, tokenShare, activityID, activityShare, subagentShare},
	}
	if tokenID.Basis != Unavailable {
		addConcentrationLeaderEvidence(&f, tokenLeader)
	}
	if activityID.Basis != Unavailable {
		if tokenID.Basis == Unavailable || activityLeader != tokenLeader {
			addConcentrationLeaderEvidence(&f, activityLeader)
		}
		addConcentrationEvidence(&f, *activityLeader.activityEnd,
			fmt.Sprintf("turn %s: end of observed activity (%s)", activityLeader.ID, formatMS(mostActivity)))
	}
	slices.SortStableFunc(f.evidence, func(a, b EvidenceItem) int {
		if a.Log == b.Log {
			return cmp.Compare(a.Line, b.Line)
		}
		return cmp.Compare(slices.Index(s.Logs, a.Log), slices.Index(s.Logs, b.Log))
	})
	return f
}

func addConcentrationLeaderEvidence(f *Finding, leader *TurnRow) {
	addConcentrationEvidence(f, *leader.Start, fmt.Sprintf("turn %s: start", leader.ID))
	if response := leader.largestResponse; response != nil {
		addConcentrationEvidence(f, response.Ref, fmt.Sprintf("turn %s: largest attributable response reported %d tokens", leader.ID, response.Usage.Total))
	}
}

func addConcentrationEvidence(f *Finding, ref logref.Ref, detail string) {
	for i := range f.evidence {
		item := &f.evidence[i]
		if item.Log == ref.Log && item.Line == ref.Line {
			item.Detail = capRunes(item.Detail+". "+detail, maxDetail)
			return
		}
	}
	f.evidence = append(f.evidence, evidence(ref, detail))
}

func concentrationLeaderID(name string, leader *TurnRow, reason string) Measurement {
	if reason != "" {
		return unavailable(name, "", reason)
	}
	if leader == nil {
		return unavailable(name, "", noConcentrationTurns)
	}
	if leader.ID == "" {
		return unavailable(name, "", "the leading turn has no recorded id")
	}
	return Measurement{Name: name, Value: leader.ID, Basis: Recorded}
}

func concentrationShare(name string, numerator int64, denominator Measurement, reason string) Measurement {
	if reason = firstReason(reason, denominator.Reason); reason != "" {
		return unavailable(name, "fraction", reason)
	}
	total, ok := denominator.Value.(int64)
	if !ok || total <= 0 {
		return unavailable(name, "fraction", "session "+denominator.Name+" is zero or unavailable")
	}
	return Measurement{Name: name, Value: float64(numerator) / float64(total), Unit: "fraction", Basis: Derived}
}

func concentrationSummary(id, share Measurement, description, label string) string {
	if id.Basis == Unavailable {
		return label + " is unavailable."
	}
	if share.Basis == Unavailable {
		return fmt.Sprintf("Turn %s %s (session share unavailable).", id.Value, description)
	}
	return fmt.Sprintf("Turn %s %s (%.3g%% of the session).", id.Value, description, 100*share.Value.(float64))
}

func subagentShareSummary(share Measurement) string {
	if share.Basis == Unavailable {
		return "Subagent token share is unavailable."
	}
	return fmt.Sprintf("Subagents accounted for %.3g%% of session tokens.", 100*share.Value.(float64))
}
