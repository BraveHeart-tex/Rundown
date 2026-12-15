package analysis

import "github.com/BraveHeart-tex/Rundown/internal/accounting"

// TokenSplit reports the token measurements supported by the source.
type TokenSplit struct {
	Input, UncachedInput, CachedInput, CacheWriteInput Measurement
	Output, ReasoningOutput, Total                     Measurement
}

// tokenSplit states each field of an accounting total as a measurement.
func tokenSplit(t accounting.Tokens) TokenSplit {
	return TokenSplit{
		Input:           accounted("input_tokens", "tokens", t.Input),
		UncachedInput:   accounted("uncached_input_tokens", "tokens", t.UncachedInput),
		CachedInput:     accounted("cached_input_tokens", "tokens", t.CachedInput),
		CacheWriteInput: accounted("cache_write_input_tokens", "tokens", t.CacheWriteInput),
		Output:          accounted("output_tokens", "tokens", t.Output),
		ReasoningOutput: accounted("reasoning_output_tokens", "tokens", t.ReasoningOutput),
		Total:           accounted("total_tokens", "tokens", t.Total),
	}
}
