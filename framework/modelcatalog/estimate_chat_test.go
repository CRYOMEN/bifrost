package modelcatalog

import (
	"testing"

	"github.com/maximhq/bifrost/core/schemas"
	configstoreTables "github.com/maximhq/bifrost/framework/configstore/tables"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// =========================================================================
// Chat token estimation: typed BifrostRequest path
// =========================================================================

func TestExtractEstimate_Chat_TokenizesPromptViaTiktoken(t *testing.T) {
	mc := newTestCatalog(nil, nil)
	helloMessage := schemas.ChatMessage{
		Role: schemas.ChatMessageRoleUser,
		Content: &schemas.ChatMessageContent{
			ContentStr: ptrStr("Hello, how are you today?"),
		},
	}
	req := &schemas.BifrostRequest{
		RequestType: schemas.ChatCompletionRequest,
		ChatRequest: &schemas.BifrostChatRequest{
			Provider: schemas.OpenAI,
			Model:    "gpt-4o",
			Input:    []schemas.ChatMessage{helloMessage},
		},
	}
	in, err := mc.ExtractEstimateInputFromBifrostRequest(req)
	require.NoError(t, err)
	// "Hello, how are you today?" is around 7 tokens under o200k_base, plus
	// role/delimiter overhead (4) plus role tokens (1) plus assistant
	// priming (3); the exact value drifts with tiktoken updates so we assert
	// a tight band that catches both "no tokenization happened" (==0) and
	// "absurdly large" (>100).
	assert.Greater(t, in.PromptTokens, 5)
	assert.Less(t, in.PromptTokens, 30)
}

func TestExtractEstimate_Chat_MultipartContentExtractsTextOnly(t *testing.T) {
	// Multimodal user turn: text + image. Token estimate must reflect the
	// text part only — image accounting belongs to per-image variables.
	mc := newTestCatalog(nil, nil)
	textPart := schemas.ChatContentBlock{
		Type: schemas.ChatContentBlockTypeText,
		Text: ptrStr("Describe this picture for me, please."),
	}
	imagePart := schemas.ChatContentBlock{
		Type: schemas.ChatContentBlockTypeImage,
	}
	req := &schemas.BifrostRequest{
		RequestType: schemas.ChatCompletionRequest,
		ChatRequest: &schemas.BifrostChatRequest{
			Provider: schemas.OpenAI,
			Model:    "gpt-4o",
			Input: []schemas.ChatMessage{
				{
					Role: schemas.ChatMessageRoleUser,
					Content: &schemas.ChatMessageContent{
						ContentBlocks: []schemas.ChatContentBlock{textPart, imagePart},
					},
				},
			},
		},
	}
	in, err := mc.ExtractEstimateInputFromBifrostRequest(req)
	require.NoError(t, err)
	assert.Greater(t, in.PromptTokens, 0)
}

func TestExtractEstimate_Chat_UnknownProviderUsesCharsDiv4Fallback(t *testing.T) {
	// Anthropic models are not mapped in tiktoken's encoding table, so the
	// composite estimator must fall back to chars/4. Verify a non-zero
	// positive token count still emerges (formula authors must be able to
	// price chat regardless of provider).
	mc := newTestCatalog(nil, nil)
	req := &schemas.BifrostRequest{
		RequestType: schemas.ChatCompletionRequest,
		ChatRequest: &schemas.BifrostChatRequest{
			Provider: schemas.Anthropic,
			Model:    "claude-3-5-sonnet",
			Input: []schemas.ChatMessage{
				{
					Role: schemas.ChatMessageRoleUser,
					Content: &schemas.ChatMessageContent{
						ContentStr: ptrStr("This is a longer message with several words to count."),
					},
				},
			},
		},
	}
	in, err := mc.ExtractEstimateInputFromBifrostRequest(req)
	require.NoError(t, err)
	assert.Greater(t, in.PromptTokens, 0)
}

// =========================================================================
// Chat token estimation: raw HTTP body path
// =========================================================================

func TestExtractEstimate_Body_Chat_StringContent(t *testing.T) {
	mc := newTestCatalog(nil, nil)
	body := map[string]any{
		"model": "gpt-4o",
		"messages": []any{
			map[string]any{"role": "user", "content": "Tell me a short joke about programmers."},
		},
	}
	in, err := mc.ExtractEstimateInputFromBody(body, schemas.ChatCompletionRequest, "openai", "gpt-4o")
	require.NoError(t, err)
	assert.Greater(t, in.PromptTokens, 0)
}

func TestExtractEstimate_Body_Chat_MultipartContent(t *testing.T) {
	mc := newTestCatalog(nil, nil)
	body := map[string]any{
		"model": "gpt-4o",
		"messages": []any{
			map[string]any{
				"role": "user",
				"content": []any{
					map[string]any{"type": "text", "text": "What's in this image?"},
					map[string]any{"type": "image_url", "image_url": map[string]any{"url": "https://example.com/cat.jpg"}},
				},
			},
		},
	}
	in, err := mc.ExtractEstimateInputFromBody(body, schemas.ChatCompletionRequest, "openai", "gpt-4o")
	require.NoError(t, err)
	assert.Greater(t, in.PromptTokens, 0)
}

func TestExtractEstimate_Body_TextCompletion_PromptString(t *testing.T) {
	// Legacy text-completion shape — top-level "prompt" string.
	mc := newTestCatalog(nil, nil)
	body := map[string]any{
		"model":  "gpt-3.5-turbo-instruct",
		"prompt": "Once upon a time, in a land far far away,",
	}
	in, err := mc.ExtractEstimateInputFromBody(body, schemas.TextCompletionRequest, "openai", "gpt-3.5-turbo-instruct")
	require.NoError(t, err)
	assert.Greater(t, in.PromptTokens, 0)
}

func TestExtractEstimate_Body_Embedding_StringInput(t *testing.T) {
	mc := newTestCatalog(nil, nil)
	body := map[string]any{
		"model": "text-embedding-3-small",
		"input": "The quick brown fox jumps over the lazy dog.",
	}
	in, err := mc.ExtractEstimateInputFromBody(body, schemas.EmbeddingRequest, "openai", "text-embedding-3-small")
	require.NoError(t, err)
	assert.Greater(t, in.PromptTokens, 0)
}

func TestExtractEstimate_Body_Embedding_ArrayInput(t *testing.T) {
	mc := newTestCatalog(nil, nil)
	body := map[string]any{
		"model": "text-embedding-3-small",
		"input": []any{"first sentence", "second sentence", "third sentence"},
	}
	in, err := mc.ExtractEstimateInputFromBody(body, schemas.EmbeddingRequest, "openai", "text-embedding-3-small")
	require.NoError(t, err)
	assert.Greater(t, in.PromptTokens, 0)
}

func TestExtractEstimate_Body_Chat_LongerPromptCountsHigher(t *testing.T) {
	// Token count must scale with input length. Two bodies with the same
	// model — the longer one should report more tokens.
	mc := newTestCatalog(nil, nil)
	short := map[string]any{
		"model": "gpt-4o",
		"messages": []any{
			map[string]any{"role": "user", "content": "Hi."},
		},
	}
	long := map[string]any{
		"model": "gpt-4o",
		"messages": []any{
			map[string]any{
				"role":    "user",
				"content": "Please write a detailed paragraph explaining the history of the printing press, including its inventor, approximate date of invention, and major societal impacts.",
			},
		},
	}
	shortIn, err := mc.ExtractEstimateInputFromBody(short, schemas.ChatCompletionRequest, "openai", "gpt-4o")
	require.NoError(t, err)
	longIn, err := mc.ExtractEstimateInputFromBody(long, schemas.ChatCompletionRequest, "openai", "gpt-4o")
	require.NoError(t, err)
	assert.Greater(t, longIn.PromptTokens, shortIn.PromptTokens)
}

// =========================================================================
// End-to-end: cheapest selector across two providers using prompt_tokens
// =========================================================================

func TestEstimateCost_EndToEnd_ChatCheapestByPromptTokens(t *testing.T) {
	// Provider A: $0.01 per 1k input tokens. Provider B: $0.005 per 1k input
	// tokens. For any non-empty prompt, B should win.
	mc := newTestCatalog(nil, nil)
	mc.logger = noOpLogger{}
	require.NoError(t, mc.SetPricingOverrides([]configstoreTables.TablePricingOverride{
		{
			ID:               "expensive",
			Name:             "expensive",
			ScopeKind:        string(ScopeKindProvider),
			ProviderID:       ptrStr("expensive_provider"),
			MatchType:        string(MatchTypeExact),
			Pattern:          "gpt-4o",
			RequestTypes:     []schemas.RequestType{schemas.ChatCompletionRequest},
			PricingPatchJSON: "{}",
			FormulaCEL:       ptrStr("prompt_tokens * 0.00001"),
		},
		{
			ID:               "cheap",
			Name:             "cheap",
			ScopeKind:        string(ScopeKindProvider),
			ProviderID:       ptrStr("cheap_provider"),
			MatchType:        string(MatchTypeExact),
			Pattern:          "gpt-4o",
			RequestTypes:     []schemas.RequestType{schemas.ChatCompletionRequest},
			PricingPatchJSON: "{}",
			FormulaCEL:       ptrStr("prompt_tokens * 0.000005"),
		},
	}))

	body := map[string]any{
		"model": "gpt-4o",
		"messages": []any{
			map[string]any{"role": "user", "content": "Tell me a joke."},
		},
	}
	expensiveIn, err := mc.ExtractEstimateInputFromBody(body, schemas.ChatCompletionRequest, "expensive_provider", "gpt-4o")
	require.NoError(t, err)
	cheapIn, err := mc.ExtractEstimateInputFromBody(body, schemas.ChatCompletionRequest, "cheap_provider", "gpt-4o")
	require.NoError(t, err)

	expensiveCost, err := mc.EstimateCost(expensiveIn, PricingLookupScopes{Provider: "expensive_provider"})
	require.NoError(t, err)
	cheapCost, err := mc.EstimateCost(cheapIn, PricingLookupScopes{Provider: "cheap_provider"})
	require.NoError(t, err)

	assert.Greater(t, expensiveCost, 0.0)
	assert.Greater(t, cheapCost, 0.0)
	assert.Greater(t, expensiveCost, cheapCost, "expensive provider must report the higher cost")
	// Cheap provider's rate is exactly half of expensive provider's; both
	// formulas operate on the same prompt_tokens count, so the ratio must be
	// 2.0 within floating-point noise.
	assert.InDelta(t, 2.0, expensiveCost/cheapCost, 1e-9)
}

// ptrStr is a local helper used by the chat-tokenization tests; the package
// has bifrost.Ptr but these tests prefer keeping each fixture self-contained.
func ptrStr(s string) *string { return &s }
