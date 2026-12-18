package analysis

import (
	"fmt"

	"github.com/BraveHeart-tex/Rundown/internal/accounting"
	"github.com/BraveHeart-tex/Rundown/internal/logref"
)

const (
	noConcentrationTurns = "the session has no covered turns"
	unownedTokens        = "some reported tokens have no proven turn ownership"
)

func turnConcentration(s *Session, timing *Finding) Finding {
	report := BuildTurnReport(s)
	totalTokens := sessionTotalTokens(report.accounting)
	subagentTokens := accounted("subagent_total_tokens", "tokens", report.accounting.Totals(accounting.AllRuns()).Total)
	totalActivity, _ := measurement(timing, "total_observed_activity_ms")

	tokenReason := firstReason(report.Reason, tokenRankingReason(report))
	activityReason := firstReason(report.Reason, totalActivity.Reason, unreadRecords(s))
	subagentReason := firstReason(report.Reason, subagentTokens.Reason)
	var tokenLeader, activityLeader *TurnRow
	var mostTokens, mostActivity int64
	for i := range report.Rows {
		row := &report.Rows[i]
		if row.Kind == "unattributed" {
			continue
		}
		if row.Start == nil {
			tokenReason = firstReason(tokenReason, "a turn has no covered start")
		}
		if tokens, ok := row.Tokens.Total.Value.(int64); ok && (tokenLeader == nil || tokens > mostTokens) {
			tokenLeader, mostTokens = row, tokens
		}
		if activity, ok := row.ObservedActivity.Value.(int64); ok && (activityLeader == nil || activity > mostActivity) {
			activityLeader, mostActivity = row, activity
		}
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
	subagentShare := concentrationShare("subagent_token_share", subagentTotal, totalTokens, subagentReason)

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
	sortByLog(s, f.evidence)
	return f
}

// tokenRankingReason explains why the rows cannot rank turns by tokens, or is
// empty when they account for every session token: unassigned runs used none,
// and the session total leaves no remainder. A remainder is unavailable when
// any row is, or when the rows exceed the session total.
func tokenRankingReason(report TurnReport) string {
	if tokens, ok := report.Unassigned.Tokens.Value.(int64); ok && tokens > 0 {
		return firstReason(report.Unassigned.Reason, unownedTokens)
	}
	remainder := report.accounting.Remainder().Total
	if remainder.Basis != accounting.Unavailable && remainder.N > 0 {
		return unownedTokens
	}
	return remainder.Reason
}

func addConcentrationLeaderEvidence(f *Finding, leader *TurnRow) {
	addConcentrationEvidence(f, *leader.Start, fmt.Sprintf("turn %s: start", leader.ID))
	if response := leader.largestResponse; response != nil {
		addConcentrationEvidence(f, response.Ref, fmt.Sprintf("turn %s: largest attributable response reported %d tokens", leader.ID, response.Total))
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

// sessionTotalTokens is the session's total_tokens, the denominator of token
// shares.
func sessionTotalTokens(acct *accounting.Accounting) Measurement {
	return accounted("total_tokens", "tokens", acct.Totals(accounting.Session()).Total)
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
