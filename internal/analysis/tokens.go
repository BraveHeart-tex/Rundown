package analysis

// TokenSplit reports the token measurements supported by the source.
type TokenSplit struct {
	Input, UncachedInput, CachedInput, CacheWriteInput Measurement
	Output, ReasoningOutput, Total                     Measurement
}

const claudeCacheWriteMissing = "cache_creation_input_tokens is missing from at least one message"

// Claude Code totals are calculated from all three input fields and output.
func incompleteTurnTotal(agent string, usage TokenUsage) string {
	if agent == "claude-code" && usage.CacheWriteMissing {
		return claudeCacheWriteMissing
	}
	return ""
}

func tokenMeasurements(agent string, totals TokenUsage, basis Basis, unavailableReason, reasoningReason string) TokenSplit {
	tokenCount := func(name string, v int64) Measurement {
		if basis == Unavailable {
			return unavailable(name, "tokens", unavailableReason)
		}
		return Measurement{Name: name, Value: v, Unit: "tokens", Basis: basis}
	}
	uncached := tokenCount("uncached_input_tokens", totals.UncachedInput)
	cacheWrite := tokenCount("cache_write_input_tokens", totals.CacheWriteInput)
	if basis != Unavailable {
		if agent == "codex" {
			uncached.Basis = Derived
			if totals.CacheWriteMissing {
				const reason = "cache_write_input_tokens is missing from at least one usage record"
				uncached = unavailable("uncached_input_tokens", "tokens", reason)
				cacheWrite = unavailable("cache_write_input_tokens", "tokens", reason)
			}
		} else if agent != "claude-code" {
			const reason = "the input token split is not supported for this source"
			uncached = unavailable("uncached_input_tokens", "tokens", reason)
			cacheWrite = unavailable("cache_write_input_tokens", "tokens", reason)
		} else if totals.CacheWriteMissing {
			cacheWrite = unavailable("cache_write_input_tokens", "tokens", claudeCacheWriteMissing)
		}
	}
	reasoning := tokenCount("reasoning_output_tokens", totals.ReasoningOutput)
	if basis != Unavailable && reasoningReason != "" {
		reasoning = unavailable("reasoning_output_tokens", "tokens", reasoningReason)
	}
	return TokenSplit{
		Input: tokenCount("input_tokens", totals.Input), UncachedInput: uncached,
		CachedInput: tokenCount("cached_input_tokens", totals.CachedInput), CacheWriteInput: cacheWrite,
		Output: tokenCount("output_tokens", totals.Output), ReasoningOutput: reasoning,
		Total: tokenCount("total_tokens", totals.Total),
	}
}
