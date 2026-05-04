package modelcatalog

import (
	"strconv"
	"testing"

	bifrost "github.com/maximhq/bifrost/core"
	"github.com/maximhq/bifrost/core/schemas"
	configstoreTables "github.com/maximhq/bifrost/framework/configstore/tables"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// installFormulaOverride registers a global, exact-match pricing override on
// the catalog with the given formula attached. The override matches the
// supplied (model, requestType) so that CalculateCost picks the formula path.
func installFormulaOverride(t *testing.T, mc *ModelCatalog, model, formulaCEL string, rt schemas.RequestType) {
	t.Helper()
	require.NoError(t, mc.SetPricingOverrides([]configstoreTables.TablePricingOverride{
		{
			ID:               "test-formula-override",
			Name:             "test-formula-override",
			ScopeKind:        string(ScopeKindGlobal),
			MatchType:        string(MatchTypeExact),
			Pattern:          model,
			RequestTypes:     []schemas.RequestType{rt},
			PricingPatchJSON: "{}",
			FormulaCEL:       &formulaCEL,
		},
	}))
}

// chatUsage builds a minimal text-completion usage payload.
func chatUsage(prompt, completion int) *schemas.BifrostLLMUsage {
	return &schemas.BifrostLLMUsage{
		PromptTokens:     prompt,
		CompletionTokens: completion,
		TotalTokens:      prompt + completion,
	}
}

// TestCalculateCost_Formula_ChatEquivalence proves that a CEL formula encoding
// the same per-token rates as the catalog produces an identical cost to the
// built-in computeTextCost path.
func TestCalculateCost_Formula_ChatEquivalence(t *testing.T) {
	const (
		model      = "test-chat-model"
		provider   = "test-provider"
		inputRate  = 0.000003
		outputRate = 0.000015
	)
	usage := chatUsage(2000, 500)

	// Direct numeric path
	mcDirect := testCatalogWithPricing(map[string]configstoreTables.TableModelPricing{
		makeKey(model, provider, "chat"): {
			Model:              model,
			Provider:           provider,
			Mode:               "chat",
			InputCostPerToken:  bifrost.Ptr(inputRate),
			OutputCostPerToken: bifrost.Ptr(outputRate),
		},
	})
	directCost := mcDirect.CalculateCost(makeChatResponse(provider, model, usage), nil)

	// Formula path: same rates expressed as CEL
	mcFormula := testCatalogWithPricing(map[string]configstoreTables.TableModelPricing{
		makeKey(model, provider, "chat"): {
			Model:              model,
			Provider:           provider,
			Mode:               "chat",
			InputCostPerToken:  bifrost.Ptr(inputRate),
			OutputCostPerToken: bifrost.Ptr(outputRate),
		},
	})
	installFormulaOverride(t, mcFormula, model,
		"prompt_tokens * 0.000003 + completion_tokens * 0.000015",
		schemas.ChatCompletionRequest)
	formulaCost := mcFormula.CalculateCost(makeChatResponse(provider, model, usage), nil)

	assert.InDelta(t, directCost, formulaCost, 1e-12)
}

// TestCalculateCost_Formula_EmbeddingEquivalence verifies parity for embedding
// requests, where only PromptTokens contribute to cost.
func TestCalculateCost_Formula_EmbeddingEquivalence(t *testing.T) {
	const (
		model     = "test-embed-model"
		provider  = "test-provider"
		inputRate = 0.0000001
	)
	usage := &schemas.BifrostLLMUsage{
		PromptTokens: 10000,
		TotalTokens:  10000,
	}

	mcDirect := testCatalogWithPricing(map[string]configstoreTables.TableModelPricing{
		makeKey(model, provider, "embedding"): {
			Model:             model,
			Provider:          provider,
			Mode:              "embedding",
			InputCostPerToken: bifrost.Ptr(inputRate),
		},
	})
	directCost := mcDirect.CalculateCost(makeEmbeddingResponse(provider, model, usage), nil)

	mcFormula := testCatalogWithPricing(map[string]configstoreTables.TableModelPricing{
		makeKey(model, provider, "embedding"): {
			Model:             model,
			Provider:          provider,
			Mode:              "embedding",
			InputCostPerToken: bifrost.Ptr(inputRate),
		},
	})
	installFormulaOverride(t, mcFormula, model,
		"prompt_tokens * 0.0000001",
		schemas.EmbeddingRequest)
	formulaCost := mcFormula.CalculateCost(makeEmbeddingResponse(provider, model, usage), nil)

	assert.InDelta(t, directCost, formulaCost, 1e-12)
}

// TestCalculateCost_Formula_VideoPerSecond tests a Seedance-style $/sec model.
// The formula computes cost from duration_seconds; the direct path uses
// OutputCostPerSecond on the pricing row.
func TestCalculateCost_Formula_VideoPerSecond(t *testing.T) {
	const (
		model       = "seedance-2-test"
		provider    = "byteplus"
		secondsRate = 0.20
		seconds     = 5
	)

	mcDirect := testCatalogWithPricing(map[string]configstoreTables.TableModelPricing{
		makeKey(model, provider, "video_generation"): {
			Model:               model,
			Provider:            provider,
			Mode:                "video_generation",
			OutputCostPerSecond: bifrost.Ptr(secondsRate),
		},
	})
	directResp := makeVideoResponse(provider, model, seconds)
	directCost := mcDirect.CalculateCost(directResp, nil)

	mcFormula := testCatalogWithPricing(map[string]configstoreTables.TableModelPricing{
		makeKey(model, provider, "video_generation"): {
			Model:               model,
			Provider:            provider,
			Mode:                "video_generation",
			OutputCostPerSecond: bifrost.Ptr(secondsRate),
		},
	})
	installFormulaOverride(t, mcFormula, model,
		"duration_seconds * 0.20",
		schemas.VideoGenerationRequest)
	formulaCost := mcFormula.CalculateCost(makeVideoResponse(provider, model, seconds), nil)

	assert.InDelta(t, directCost, formulaCost, 1e-12)
}

// TestCalculateCost_Formula_OCRPerPage tests a per-page OCR formula matching
// the built-in OCRCostPerPage path.
func TestCalculateCost_Formula_OCRPerPage(t *testing.T) {
	const (
		model    = "test-ocr-model"
		provider = "test-provider"
		pageRate = 0.001
		pages    = 7
	)

	mcDirect := testCatalogWithPricing(map[string]configstoreTables.TableModelPricing{
		makeKey(model, provider, "ocr"): {
			Model:          model,
			Provider:       provider,
			Mode:           "ocr",
			OCRCostPerPage: bifrost.Ptr(pageRate),
		},
	})
	directCost := mcDirect.CalculateCost(makeOCRResponse(provider, model, pages, false), nil)

	mcFormula := testCatalogWithPricing(map[string]configstoreTables.TableModelPricing{
		makeKey(model, provider, "ocr"): {
			Model:          model,
			Provider:       provider,
			Mode:           "ocr",
			OCRCostPerPage: bifrost.Ptr(pageRate),
		},
	})
	installFormulaOverride(t, mcFormula, model,
		"pages_processed * 0.001",
		schemas.OCRRequest)
	formulaCost := mcFormula.CalculateCost(makeOCRResponse(provider, model, pages, false), nil)

	assert.InDelta(t, directCost, formulaCost, 1e-12)
}

// TestCalculateCost_Formula_BeatsNumericPath verifies the formula takes
// precedence over numeric rates: the pricing row says 0.01 per token, the
// formula returns a flat 1.23, so 1.23 must win for any token count.
func TestCalculateCost_Formula_BeatsNumericPath(t *testing.T) {
	const (
		model    = "test-formula-precedence"
		provider = "test-provider"
	)

	mc := testCatalogWithPricing(map[string]configstoreTables.TableModelPricing{
		makeKey(model, provider, "chat"): {
			Model:              model,
			Provider:           provider,
			Mode:               "chat",
			InputCostPerToken:  bifrost.Ptr(0.01),
			OutputCostPerToken: bifrost.Ptr(0.01),
		},
	})
	installFormulaOverride(t, mc, model, "1.23", schemas.ChatCompletionRequest)

	cost := mc.CalculateCost(makeChatResponse(provider, model, chatUsage(100, 200)), nil)
	assert.Equal(t, 1.23, cost)
}

// TestCalculateCost_NoFormula_UsesNumericPath confirms that when no override
// carries a formula, the numeric path runs as before — the formula machinery
// is purely opt-in.
func TestCalculateCost_NoFormula_UsesNumericPath(t *testing.T) {
	const (
		model      = "test-no-formula"
		provider   = "test-provider"
		inputRate  = 0.000005
		outputRate = 0.00001
	)
	mc := testCatalogWithPricing(map[string]configstoreTables.TableModelPricing{
		makeKey(model, provider, "chat"): {
			Model:              model,
			Provider:           provider,
			Mode:               "chat",
			InputCostPerToken:  bifrost.Ptr(inputRate),
			OutputCostPerToken: bifrost.Ptr(outputRate),
		},
	})

	cost := mc.CalculateCost(makeChatResponse(provider, model, chatUsage(1000, 500)), nil)
	// 1000 * 5e-6 + 500 * 1e-5 = 0.005 + 0.005 = 0.010
	assert.InDelta(t, 0.010, cost, 1e-12)
}

// makeVideoResponse builds a minimal BifrostResponse for a video generation
// request with the given seconds. Mirrors the helper style of the other
// test-fixture builders defined in pricing_test.go.
func makeVideoResponse(provider schemas.ModelProvider, model string, seconds int) *schemas.BifrostResponse {
	secondsStr := strconv.Itoa(seconds)
	return &schemas.BifrostResponse{
		VideoGenerationResponse: &schemas.BifrostVideoGenerationResponse{
			Seconds: &secondsStr,
			ExtraFields: schemas.BifrostResponseExtraFields{
				RequestType:            schemas.VideoGenerationRequest,
				Provider:               provider,
				OriginalModelRequested: model,
			},
		},
	}
}

// makeOCRResponse builds a minimal BifrostResponse for an OCR request with the
// given page count. The response must declare PagesProcessed via UsageInfo so
// that extractCostInput populates input.ocrProcessedPages.
func makeOCRResponse(provider schemas.ModelProvider, model string, pages int, annotated bool) *schemas.BifrostResponse {
	return &schemas.BifrostResponse{
		OCRResponse: &schemas.BifrostOCRResponse{
			UsageInfo: &schemas.OCRUsageInfo{
				PagesProcessed: pages,
			},
			ExtraFields: schemas.BifrostResponseExtraFields{
				RequestType:            schemas.OCRRequest,
				Provider:               provider,
				OriginalModelRequested: model,
			},
		},
	}
}
