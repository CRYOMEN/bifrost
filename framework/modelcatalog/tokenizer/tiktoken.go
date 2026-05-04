package tokenizer

import (
	"fmt"
	"strings"
	"sync"

	"github.com/pkoukk/tiktoken-go"
	tiktoken_loader "github.com/pkoukk/tiktoken-go-loader"
)

// tiktokenLoaderInit ensures the offline BPE loader is registered exactly
// once for the process. SetBpeLoader is global state in tiktoken-go; we want
// startup to be deterministic (no network calls) regardless of which package
// imports us first.
var tiktokenLoaderInit sync.Once

func registerOfflineLoader() {
	tiktokenLoaderInit.Do(func() {
		tiktoken.SetBpeLoader(tiktoken_loader.NewOfflineLoader())
	})
}

// TiktokenEstimator counts tokens using tiktoken-go for OpenAI-family models.
// Encodings are loaded lazily (on first request for a given model name) and
// cached for the lifetime of the estimator. ModelToEncoding maps model names
// to encoding identifiers; unknown models return an error so a composite
// estimator can fall through.
type TiktokenEstimator struct {
	encodingCache sync.Map // string (encoding name) → *tiktoken.Tiktoken
}

// NewTiktokenEstimator constructs the estimator and registers the offline
// loader so callers don't need to manage tiktoken's global state.
func NewTiktokenEstimator() *TiktokenEstimator {
	registerOfflineLoader()
	return &TiktokenEstimator{}
}

// EstimatePromptTokens tokenizes a chat-style prompt. OpenAI's spec adds a
// small fixed overhead per message and a final priming overhead for the
// assistant turn — those constants approximate the JSONL-style framing the
// OpenAI servers count internally, and have been stable across cl100k_base
// and o200k_base.
func (t *TiktokenEstimator) EstimatePromptTokens(provider, model string, messages []Message) (int, error) {
	enc, err := t.encodingFor(model)
	if err != nil {
		return 0, err
	}
	total := 0
	for _, m := range messages {
		total += len(enc.Encode(m.Content, nil, nil))
		total += len(enc.Encode(m.Role, nil, nil))
		total += 4 // role + delimiter overhead per OpenAI's counting convention
	}
	if total > 0 {
		total += 3 // assistant priming
	}
	return total, nil
}

// EstimateTextTokens tokenizes a flat text blob. Used for embedding, rerank,
// and text-completion request types where there is no message structure.
func (t *TiktokenEstimator) EstimateTextTokens(_ string, model, text string) (int, error) {
	enc, err := t.encodingFor(model)
	if err != nil {
		return 0, err
	}
	return len(enc.Encode(text, nil, nil)), nil
}

// encodingFor resolves the model name to an encoding identifier and returns a
// cached *tiktoken.Tiktoken. Returns an error when the model does not map to
// a known encoding so a CompositeEstimator can fall back.
func (t *TiktokenEstimator) encodingFor(model string) (*tiktoken.Tiktoken, error) {
	encName, ok := encodingForModel(model)
	if !ok {
		return nil, fmt.Errorf("tiktoken: no encoding mapped for model %q", model)
	}
	if cached, ok := t.encodingCache.Load(encName); ok {
		return cached.(*tiktoken.Tiktoken), nil
	}
	enc, err := tiktoken.GetEncoding(encName)
	if err != nil {
		return nil, fmt.Errorf("tiktoken: failed to load encoding %q: %w", encName, err)
	}
	actual, _ := t.encodingCache.LoadOrStore(encName, enc)
	return actual.(*tiktoken.Tiktoken), nil
}

// encodingForModel maps a model name to a tiktoken encoding identifier. The
// rules are:
//   - "gpt-4o*", "gpt-5*", "o1*", "o3*", "chatgpt-4o*" → o200k_base
//   - "gpt-4*", "gpt-3.5*", "text-embedding-*" → cl100k_base
//   - Anything else → not supported (returns false; caller falls back)
//
// Provider prefixes ("openai/", "azure/") are stripped before matching so
// models registered under aliases still resolve.
func encodingForModel(model string) (string, bool) {
	m := strings.ToLower(strings.TrimSpace(model))
	if i := strings.Index(m, "/"); i >= 0 {
		m = m[i+1:]
	}
	switch {
	case strings.HasPrefix(m, "gpt-4o"),
		strings.HasPrefix(m, "gpt-5"),
		strings.HasPrefix(m, "chatgpt-4o"),
		strings.HasPrefix(m, "o1"),
		strings.HasPrefix(m, "o3"),
		strings.HasPrefix(m, "o4"):
		return "o200k_base", true
	case strings.HasPrefix(m, "gpt-4"),
		strings.HasPrefix(m, "gpt-3.5"),
		strings.HasPrefix(m, "text-embedding-"),
		strings.HasPrefix(m, "ada-"),
		strings.HasPrefix(m, "babbage-"),
		strings.HasPrefix(m, "curie-"),
		strings.HasPrefix(m, "davinci-"):
		return "cl100k_base", true
	}
	return "", false
}
