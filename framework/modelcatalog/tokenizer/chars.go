package tokenizer

import "unicode/utf8"

// CharsDiv4Estimator is a provider-agnostic fallback that divides the rune
// count by 4. The 4-chars-per-token approximation is the rule of thumb
// OpenAI publishes and is correct within roughly ±20% across English-heavy
// inputs and most BPE tokenizers. Non-Latin scripts (CJK) are typically
// undercounted by this heuristic; callers that care about CJK accuracy
// should plug in a tokenizer-specific Estimator.
type CharsDiv4Estimator struct{}

// EstimatePromptTokens applies the chars/4 heuristic per message and adds a
// small per-message overhead to mirror what real tokenizers do for chat
// formatting (role markers, separators).
func (CharsDiv4Estimator) EstimatePromptTokens(_ string, _ string, messages []Message) (int, error) {
	total := 0
	for _, m := range messages {
		total += charsToTokens(m.Content)
		total += 4 // role + delimiter overhead
	}
	if total > 0 {
		total += 3 // assistant priming, matching OpenAI's "every reply primed with <|start|>assistant<|message|>"
	}
	return total, nil
}

// EstimateTextTokens applies the chars/4 heuristic to a flat text blob.
func (CharsDiv4Estimator) EstimateTextTokens(_ string, _ string, text string) (int, error) {
	return charsToTokens(text), nil
}

// charsToTokens converts UTF-8 rune count to a token estimate, rounding up so
// short prompts never report zero (a request always consumes some tokens).
func charsToTokens(s string) int {
	runes := utf8.RuneCountInString(s)
	if runes == 0 {
		return 0
	}
	tokens := runes / 4
	if tokens == 0 {
		tokens = 1
	}
	return tokens
}
