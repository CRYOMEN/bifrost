package tokenizer

// CompositeEstimator tries Primary first; on error it silently falls back to
// Fallback. This is the production default — tiktoken handles OpenAI-family
// models accurately, and chars/4 catches everything else without breaking
// the cost-routing path.
type CompositeEstimator struct {
	Primary  Estimator
	Fallback Estimator
}

// EstimatePromptTokens delegates with fallback semantics. Primary errors are
// not propagated to the caller because they typically mean "I do not know
// this model"; the cost-routing path expects a number, not a failure.
func (c *CompositeEstimator) EstimatePromptTokens(provider, model string, messages []Message) (int, error) {
	if c.Primary != nil {
		if n, err := c.Primary.EstimatePromptTokens(provider, model, messages); err == nil {
			return n, nil
		}
	}
	if c.Fallback == nil {
		return 0, nil
	}
	return c.Fallback.EstimatePromptTokens(provider, model, messages)
}

// EstimateTextTokens delegates with the same fallback semantics as
// EstimatePromptTokens.
func (c *CompositeEstimator) EstimateTextTokens(provider, model, text string) (int, error) {
	if c.Primary != nil {
		if n, err := c.Primary.EstimateTextTokens(provider, model, text); err == nil {
			return n, nil
		}
	}
	if c.Fallback == nil {
		return 0, nil
	}
	return c.Fallback.EstimateTextTokens(provider, model, text)
}
