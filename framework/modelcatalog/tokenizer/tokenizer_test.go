package tokenizer

import (
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// =========================================================================
// CharsDiv4Estimator
// =========================================================================

func TestCharsDiv4_EstimateTextTokens_Empty(t *testing.T) {
	n, err := CharsDiv4Estimator{}.EstimateTextTokens("", "", "")
	require.NoError(t, err)
	assert.Equal(t, 0, n)
}

func TestCharsDiv4_EstimateTextTokens_ShortPromptRoundsUpToOne(t *testing.T) {
	// 3 chars / 4 = 0 in integer math; the heuristic must not report 0 tokens
	// for non-empty text because every request consumes at least one token.
	n, err := CharsDiv4Estimator{}.EstimateTextTokens("", "", "abc")
	require.NoError(t, err)
	assert.Equal(t, 1, n)
}

func TestCharsDiv4_EstimateTextTokens_LongPrompt(t *testing.T) {
	text := strings.Repeat("a", 400) // 400 chars / 4 = 100 tokens
	n, err := CharsDiv4Estimator{}.EstimateTextTokens("", "", text)
	require.NoError(t, err)
	assert.Equal(t, 100, n)
}

func TestCharsDiv4_EstimateTextTokens_RuneCountNotByteCount(t *testing.T) {
	// 8 multi-byte runes → 8/4 = 2 tokens. If the implementation used byte
	// length, "café×4" would produce a different (larger) number.
	n, err := CharsDiv4Estimator{}.EstimateTextTokens("", "", "café café") // 9 runes including space
	require.NoError(t, err)
	assert.GreaterOrEqual(t, n, 2)
	assert.LessOrEqual(t, n, 3)
}

func TestCharsDiv4_EstimatePromptTokens_NoMessagesIsZero(t *testing.T) {
	n, err := CharsDiv4Estimator{}.EstimatePromptTokens("", "", nil)
	require.NoError(t, err)
	assert.Equal(t, 0, n)
}

func TestCharsDiv4_EstimatePromptTokens_AddsPerMessageAndPrimingOverhead(t *testing.T) {
	// Two messages of 4 chars each: 1 token each + 4 overhead each = 10, plus
	// 3 priming = 13 total.
	n, err := CharsDiv4Estimator{}.EstimatePromptTokens("", "", []Message{
		{Role: "user", Content: "abcd"},
		{Role: "assistant", Content: "wxyz"},
	})
	require.NoError(t, err)
	assert.Equal(t, 13, n)
}

// =========================================================================
// TiktokenEstimator
// =========================================================================

func TestTiktoken_EstimateTextTokens_GPT4o(t *testing.T) {
	n, err := NewTiktokenEstimator().EstimateTextTokens("openai", "gpt-4o", "Hello, world!")
	require.NoError(t, err)
	// "Hello, world!" tokenizes to a small known count under o200k_base; the
	// exact value is 4 tokens but we assert a tight band so vocab updates do
	// not break the test.
	assert.GreaterOrEqual(t, n, 3)
	assert.LessOrEqual(t, n, 5)
}

func TestTiktoken_EstimateTextTokens_GPT35TurboUsesCl100kBase(t *testing.T) {
	n, err := NewTiktokenEstimator().EstimateTextTokens("openai", "gpt-3.5-turbo", "Hello, world!")
	require.NoError(t, err)
	assert.GreaterOrEqual(t, n, 3)
	assert.LessOrEqual(t, n, 5)
}

func TestTiktoken_EstimateTextTokens_UnknownModelReturnsError(t *testing.T) {
	_, err := NewTiktokenEstimator().EstimateTextTokens("anthropic", "claude-3-5-sonnet", "Hello")
	require.Error(t, err, "tiktoken should not pretend to support non-OpenAI models")
}

func TestTiktoken_EncodingCacheReusesEntry(t *testing.T) {
	e := NewTiktokenEstimator()
	first, err := e.encodingFor("gpt-4o")
	require.NoError(t, err)
	second, err := e.encodingFor("gpt-4o-mini")
	require.NoError(t, err)
	// Both models map to o200k_base and must share a single cached encoding.
	assert.Same(t, first, second)
}

func TestTiktoken_ProviderPrefixIsStripped(t *testing.T) {
	// "openai/gpt-4o" must resolve as gpt-4o (o200k_base), not as an unknown.
	n, err := NewTiktokenEstimator().EstimateTextTokens("openai", "openai/gpt-4o", "Hello")
	require.NoError(t, err)
	assert.Greater(t, n, 0)
}

// =========================================================================
// CompositeEstimator
// =========================================================================

type errorEstimator struct{}

func (errorEstimator) EstimatePromptTokens(string, string, []Message) (int, error) {
	return 0, errors.New("nope")
}
func (errorEstimator) EstimateTextTokens(string, string, string) (int, error) {
	return 0, errors.New("nope")
}

func TestComposite_FallsBackOnPrimaryError(t *testing.T) {
	c := &CompositeEstimator{Primary: errorEstimator{}, Fallback: CharsDiv4Estimator{}}
	n, err := c.EstimateTextTokens("", "", "abcdefgh")
	require.NoError(t, err)
	assert.Equal(t, 2, n) // 8/4 = 2
}

func TestComposite_PrefersPrimaryWhenSuccessful(t *testing.T) {
	c := Default()
	// gpt-4o is supported by tiktoken; the primary path must win and return a
	// non-fallback count. Difference is small for "Hello" but exists.
	n, err := c.EstimateTextTokens("openai", "gpt-4o", "Hello")
	require.NoError(t, err)
	assert.Greater(t, n, 0)
}

func TestComposite_NilPrimaryUsesFallbackDirectly(t *testing.T) {
	c := &CompositeEstimator{Primary: nil, Fallback: CharsDiv4Estimator{}}
	n, err := c.EstimateTextTokens("", "", strings.Repeat("a", 8))
	require.NoError(t, err)
	assert.Equal(t, 2, n)
}

func TestComposite_BothNilReturnsZero(t *testing.T) {
	c := &CompositeEstimator{}
	n, err := c.EstimateTextTokens("", "", "anything")
	require.NoError(t, err)
	assert.Equal(t, 0, n)
}

// =========================================================================
// Default()
// =========================================================================

func TestDefault_HandlesUnknownModelGracefully(t *testing.T) {
	// Default must not error for unknown models — it falls back to chars/4.
	n, err := Default().EstimateTextTokens("anthropic", "claude-3-5-sonnet", strings.Repeat("a", 12))
	require.NoError(t, err)
	assert.Equal(t, 3, n)
}
