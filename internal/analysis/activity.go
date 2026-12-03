package analysis

import "fmt"

func withObservedActivity(s *Session, f Finding) Finding {
	reason := s.OwnWorkUnavailableReason
	if reason == "" && !s.TracksObservedActivity {
		reason = "observed activity endpoints are unavailable for this log source"
	}

	totalReason, injectedReason := reason, reason
	var measured int
	var totalMS, longestMS, injectedMS int64
	var longest *Turn

	if reason == "" {
		for _, t := range s.Turns {
			if why := missingActivity(t); why != "" {
				if totalReason == "" {
					totalReason = why
				}
				if t.Injected && injectedReason == "" {
					injectedReason = why
				}
				continue
			}

			ms := t.ActivityEnd.Timestamp.Sub(t.Started.Timestamp).Milliseconds()
			totalMS += ms
			if t.Injected {
				injectedMS += ms
			} else {
				measured++
			}
			if longest == nil || ms > longestMS {
				longest, longestMS = t, ms
			}
			f.evidence = append(f.evidence,
				evidence(*t.Started, fmt.Sprintf("turn %s: start of observed activity", t.ID)),
				evidence(*t.ActivityEnd, fmt.Sprintf("turn %s: end of observed activity (%s)", t.ID, formatMS(ms))),
			)
		}
		if totalReason == "" {
			f.Summary += fmt.Sprintf(" Total observed activity was %s.", formatMS(totalMS))
		} else {
			f.Summary += " Total observed activity is unavailable."
		}
	}

	longestReason := totalReason
	if longestReason == "" && longest == nil {
		longestReason = "no turn has measurable observed activity"
	}
	idReason := longestReason
	var id string
	if longest != nil {
		id = longest.ID
		if idReason == "" && id == "" {
			idReason = "the turn with the longest observed activity has no recorded id"
		}
	}
	for _, m := range []struct {
		name, unit string
		value      any
		basis      Basis
		reason     string
	}{
		{"observed_activity_turns", "turns", measured, Derived, reason},
		{"total_observed_activity_ms", "ms", totalMS, Derived, totalReason},
		{"longest_observed_activity_ms", "ms", longestMS, Derived, longestReason},
		{"longest_observed_activity_turn_id", "", id, Recorded, idReason},
		{"injected_observed_activity_ms", "ms", injectedMS, Derived, injectedReason},
	} {
		if m.reason != "" {
			f.Measurements = append(f.Measurements, unavailable(m.name, m.unit, m.reason))
		} else {
			f.Measurements = append(f.Measurements, Measurement{Name: m.name, Unit: m.unit, Value: m.value, Basis: m.basis})
		}
	}
	return f
}

func missingActivity(t *Turn) string {
	switch {
	case t.Started == nil || t.Started.Timestamp.IsZero():
		return "a turn is missing a timestamped start"
	case t.ActivityEnd == nil || t.ActivityEnd.Timestamp.IsZero():
		return "a turn is missing a later eligible timestamped record"
	case t.ActivityEnd.Timestamp.Before(t.Started.Timestamp):
		return "a turn's last eligible record has a timestamp before its start"
	default:
		return ""
	}
}
