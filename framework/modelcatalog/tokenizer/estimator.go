// Package tokenizer estimates the number of tokens that a prompt will consume
// on a given (provider, model) pair. The output is used by the cost-formula
// path during pre-request estimation, NOT for authoritative billing — real
// charges always come from the provider's reported usage in the response.
//
// The package favors safe-by-default behavior: an estimator that has no
// vocabulary for the requested model returns a chars/4 heuristic rather than
// failing the request. This keeps the cost-routing path resilient to new
// model releases while letting administrators ship more accurate formulas
// once a real tokenizer is available for the provider in question.
package tokenizer

// Message is the minimal chat-message shape needed for token counting. The
// content is treated as plain text; multimodal parts are the caller's
// responsibility — they should pass only text fragments here. Role is kept
// because chat completions add a small per-message overhead in OpenAI's
// counting convention.
type Message struct {
	Role    string
	Content string
}

// Estimator is the contract every token-counting strategy implements. The
// methods are independent so callers can use whichever is appropriate for
// their request type; chat callers prefer EstimatePromptTokens (which adds
// the per-message overhead), embedding/text callers prefer EstimateTextTokens.
type Estimator interface {
	// EstimatePromptTokens counts tokens for a chat-style prompt.
	// provider/model identify which tokenizer to load; messages carry the
	// already-flattened text per turn. Returns a non-negative count and an
	// error only when the input is structurally invalid (never returns an
	// error for "unknown model" — the implementation should fall back).
	EstimatePromptTokens(provider, model string, messages []Message) (int, error)

	// EstimateTextTokens counts tokens for a single text blob (embedding,
	// rerank, text-completion). Same contract as EstimatePromptTokens with
	// respect to error semantics.
	EstimateTextTokens(provider, model, text string) (int, error)
}

// Default returns the production estimator: tiktoken when the model maps to
// a known OpenAI encoding, chars/4 for anything else.
func Default() Estimator {
	return &CompositeEstimator{
		Primary:  NewTiktokenEstimator(),
		Fallback: CharsDiv4Estimator{},
	}
}
