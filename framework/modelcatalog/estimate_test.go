package modelcatalog

import (
	"testing"

	"github.com/maximhq/bifrost/core/schemas"
	configstoreTables "github.com/maximhq/bifrost/framework/configstore/tables"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// installEstimateOverride registers a global, exact-match override carrying
// the given formula for use by EstimateCost tests.
func installEstimateOverride(t *testing.T, mc *ModelCatalog, model, formulaCEL string, rt schemas.RequestType) {
	t.Helper()
	require.NoError(t, mc.SetPricingOverrides([]configstoreTables.TablePricingOverride{
		{
			ID:               "test-estimate-override",
			Name:             "test-estimate-override",
			ScopeKind:        string(ScopeKindGlobal),
			MatchType:        string(MatchTypeExact),
			Pattern:          model,
			RequestTypes:     []schemas.RequestType{rt},
			PricingPatchJSON: "{}",
			FormulaCEL:       &formulaCEL,
		},
	}))
}

// =========================================================================
// EstimateCost — happy paths
// =========================================================================

func TestEstimateCost_VideoPerSecond(t *testing.T) {
	const model = "seedance-2-test"
	mc := newTestCatalog(nil, nil)
	mc.logger = noOpLogger{}
	installEstimateOverride(t, mc,
		model,
		`resolution == "1080p" ? duration_seconds * 0.20 :
		 resolution == "720p"  ? duration_seconds * 0.15 :
		 duration_seconds * 0.10`,
		schemas.VideoGenerationRequest)

	cost, err := mc.EstimateCost(&EstimateInput{
		Provider:        "byteplus",
		Model:           model,
		RequestType:     schemas.VideoGenerationRequest,
		Resolution:      "720p",
		DurationSeconds: 5,
	}, PricingLookupScopes{Provider: "byteplus"})
	require.NoError(t, err)
	assert.InDelta(t, 0.75, cost, 1e-12)
}

func TestEstimateCost_SeedanceMultimodal(t *testing.T) {
	const model = "seedance-2-test"
	mc := newTestCatalog(nil, nil)
	mc.logger = noOpLogger{}
	installEstimateOverride(t, mc,
		model,
		// Base cost per second + premium for each reference (image / video / audio)
		// + premium for generated audio.
		`duration_seconds * 0.15
		 + num_reference_images * 0.01
		 + num_reference_videos * 0.05
		 + num_reference_audios * 0.02
		 + (generate_audio ? duration_seconds * 0.05 : 0.0)`,
		schemas.VideoGenerationRequest)

	cost, err := mc.EstimateCost(&EstimateInput{
		Provider:           "byteplus",
		Model:              model,
		RequestType:        schemas.VideoGenerationRequest,
		Resolution:         "720p",
		DurationSeconds:    10,
		GenerateAudio:      true,
		NumReferenceImages: 3,
		NumReferenceVideos: 1,
		NumReferenceAudios: 1,
	}, PricingLookupScopes{Provider: "byteplus"})
	require.NoError(t, err)
	// 10*0.15 + 3*0.01 + 1*0.05 + 1*0.02 + 10*0.05 = 1.5 + 0.03 + 0.05 + 0.02 + 0.5 = 2.10
	assert.InDelta(t, 2.10, cost, 1e-12)
}

func TestEstimateCost_ImagePerMegapixel(t *testing.T) {
	const model = "flux-test"
	mc := newTestCatalog(nil, nil)
	mc.logger = noOpLogger{}
	installEstimateOverride(t, mc,
		model,
		"image_count * (image_width * image_height / 1000000.0) * 0.025",
		schemas.ImageGenerationRequest)

	cost, err := mc.EstimateCost(&EstimateInput{
		Provider:    "fal",
		Model:       model,
		RequestType: schemas.ImageGenerationRequest,
		ImageCount:  4,
		ImageWidth:  1024,
		ImageHeight: 1024,
	}, PricingLookupScopes{Provider: "fal"})
	require.NoError(t, err)
	// 4 * (1024*1024 / 1e6) * 0.025 ≈ 4 * 1.048576 * 0.025 ≈ 0.1048576
	assert.InDelta(t, 0.1048576, cost, 1e-9)
}

func TestEstimateCost_ChatWorstCase(t *testing.T) {
	const model = "gpt-cost-test"
	mc := newTestCatalog(nil, nil)
	mc.logger = noOpLogger{}
	// Worst-case chat estimate: assume max_completion_tokens are emitted and
	// prompt_tokens is unknown (0); formula priced only on the output bound.
	installEstimateOverride(t, mc,
		model,
		"completion_tokens * 0.00001",
		schemas.ChatCompletionRequest)

	cost, err := mc.EstimateCost(&EstimateInput{
		Provider:            "openai",
		Model:               model,
		RequestType:         schemas.ChatCompletionRequest,
		MaxCompletionTokens: 1000,
	}, PricingLookupScopes{Provider: "openai"})
	require.NoError(t, err)
	assert.InDelta(t, 0.01, cost, 1e-12)
}

// =========================================================================
// EstimateCost — error paths
// =========================================================================

func TestEstimateCost_NilInput(t *testing.T) {
	mc := newTestCatalog(nil, nil)
	mc.logger = noOpLogger{}
	_, err := mc.EstimateCost(nil, PricingLookupScopes{})
	require.Error(t, err)
}

func TestEstimateCost_NoOverridesLoaded(t *testing.T) {
	mc := newTestCatalog(nil, nil)
	mc.logger = noOpLogger{}
	_, err := mc.EstimateCost(&EstimateInput{
		Provider:    "openai",
		Model:       "gpt-4o",
		RequestType: schemas.ChatCompletionRequest,
	}, PricingLookupScopes{})
	require.Error(t, err)
}

func TestEstimateCost_NoMatchingOverride(t *testing.T) {
	mc := newTestCatalog(nil, nil)
	mc.logger = noOpLogger{}
	installEstimateOverride(t, mc, "other-model", "0.01", schemas.ChatCompletionRequest)

	_, err := mc.EstimateCost(&EstimateInput{
		Provider:    "openai",
		Model:       "gpt-4o",
		RequestType: schemas.ChatCompletionRequest,
	}, PricingLookupScopes{Provider: "openai"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no pricing override found")
}

func TestEstimateCost_OverrideWithoutFormulaIsRejected(t *testing.T) {
	const model = "no-formula-model"
	mc := newTestCatalog(nil, nil)
	mc.logger = noOpLogger{}
	require.NoError(t, mc.SetPricingOverrides([]configstoreTables.TablePricingOverride{
		{
			ID:               "no-formula",
			Name:             "no-formula",
			ScopeKind:        string(ScopeKindGlobal),
			MatchType:        string(MatchTypeExact),
			Pattern:          model,
			RequestTypes:     []schemas.RequestType{schemas.ChatCompletionRequest},
			PricingPatchJSON: `{"input_cost_per_token":1}`,
			// FormulaCEL deliberately nil — numeric-only override.
		},
	}))

	_, err := mc.EstimateCost(&EstimateInput{
		Provider:    "openai",
		Model:       model,
		RequestType: schemas.ChatCompletionRequest,
	}, PricingLookupScopes{Provider: "openai"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "has no formula")
}

// =========================================================================
// ExtractEstimateInputFromBifrostRequest — typed extractor
// =========================================================================

func TestExtractEstimateInputFromBifrostRequest_Chat(t *testing.T) {
	maxTokens := 500
	tier := "priority"
	effort := "high"
	req := &schemas.BifrostRequest{
		RequestType: schemas.ChatCompletionRequest,
		ChatRequest: &schemas.BifrostChatRequest{
			Provider: schemas.OpenAI,
			Model:    "gpt-4o",
			Params: &schemas.ChatParameters{
				MaxCompletionTokens: &maxTokens,
				ServiceTier:         &tier,
				Reasoning:           &schemas.ChatReasoning{Effort: &effort},
			},
		},
	}
	in, err := newTestCatalog(nil, nil).ExtractEstimateInputFromBifrostRequest(req)
	require.NoError(t, err)
	assert.Equal(t, "openai", in.Provider)
	assert.Equal(t, "gpt-4o", in.Model)
	assert.Equal(t, schemas.ChatCompletionRequest, in.RequestType)
	assert.Equal(t, 500, in.MaxCompletionTokens)
	assert.Equal(t, "priority", in.ServiceTier)
	assert.Equal(t, "high", in.ReasoningEffort)
}

func TestExtractEstimateInputFromBifrostRequest_VideoGeneration(t *testing.T) {
	seconds := "5"
	audio := true
	imgRef := "https://example.com/start.png"
	req := &schemas.BifrostRequest{
		RequestType: schemas.VideoGenerationRequest,
		VideoGenerationRequest: &schemas.BifrostVideoGenerationRequest{
			Provider: schemas.OpenAI, // Sora-style; Bifrost-native shape
			Model:    "sora-2",
			Input:    &schemas.VideoGenerationInput{InputReference: &imgRef},
			Params: &schemas.VideoGenerationParameters{
				Seconds: &seconds,
				Size:    "720p",
				Audio:   &audio,
			},
		},
	}
	in, err := newTestCatalog(nil, nil).ExtractEstimateInputFromBifrostRequest(req)
	require.NoError(t, err)
	assert.Equal(t, 5, in.DurationSeconds)
	assert.Equal(t, 5, in.VideoSeconds)
	assert.Equal(t, "720p", in.Resolution)
	assert.True(t, in.GenerateAudio)
	assert.Equal(t, 1, in.NumReferenceImages, "input_reference must count as 1 reference image")
}

func TestExtractEstimateInputFromBifrostRequest_ImageGeneration(t *testing.T) {
	n := 3
	size := "1024x1024"
	quality := "high"
	req := &schemas.BifrostRequest{
		RequestType: schemas.ImageGenerationRequest,
		ImageGenerationRequest: &schemas.BifrostImageGenerationRequest{
			Provider: schemas.OpenAI,
			Model:    "gpt-image-1",
			Params: &schemas.ImageGenerationParameters{
				N:       &n,
				Size:    &size,
				Quality: &quality,
			},
		},
	}
	in, err := newTestCatalog(nil, nil).ExtractEstimateInputFromBifrostRequest(req)
	require.NoError(t, err)
	assert.Equal(t, 3, in.ImageCount)
	assert.Equal(t, 1024, in.ImageWidth)
	assert.Equal(t, 1024, in.ImageHeight)
	assert.Equal(t, "high", in.ImageQuality)
}

func TestExtractEstimateInputFromBifrostRequest_Speech(t *testing.T) {
	const text = "Hello, world! こんにちは"
	req := &schemas.BifrostRequest{
		RequestType: schemas.SpeechRequest,
		SpeechRequest: &schemas.BifrostSpeechRequest{
			Provider: schemas.OpenAI,
			Model:    "tts-1",
			Input:    &schemas.SpeechInput{Input: text},
		},
	}
	in, err := newTestCatalog(nil, nil).ExtractEstimateInputFromBifrostRequest(req)
	require.NoError(t, err)
	// Multi-byte Japanese chars must be counted as runes, not bytes.
	assert.Equal(t, 19, in.AudioInputChars, "rune count of %q", text)
}

func TestExtractEstimateInputFromBifrostRequest_NilRequest(t *testing.T) {
	_, err := newTestCatalog(nil, nil).ExtractEstimateInputFromBifrostRequest(nil)
	require.Error(t, err)
}

// =========================================================================
// ExtractEstimateInputFromBody — raw body extractor
// =========================================================================

func TestExtractEstimateInputFromBody_SeedanceMultimodal(t *testing.T) {
	// Real-shape Seedance 2.0 multimodal video request body.
	body := map[string]any{
		"model": "dreamina-seedance-2-0-260128",
		"content": []any{
			map[string]any{"type": "text", "text": "promo video"},
			map[string]any{"type": "image_url", "role": "reference_image", "image_url": map[string]any{"url": "https://example.com/1.png"}},
			map[string]any{"type": "image_url", "role": "reference_image", "image_url": map[string]any{"url": "https://example.com/2.png"}},
			map[string]any{"type": "video_url", "role": "reference_video", "video_url": map[string]any{"url": "https://example.com/v.mp4", "duration": 4.0}},
			map[string]any{"type": "audio_url", "role": "reference_audio", "audio_url": map[string]any{"url": "https://example.com/a.mp3", "duration": 6.0}},
		},
		"resolution":     "720p",
		"ratio":          "16:9",
		"duration":       10.0, // JSON numbers decode as float64
		"generate_audio": true,
		"service_tier":   "default",
	}
	in, err := newTestCatalog(nil, nil).ExtractEstimateInputFromBody(body, schemas.VideoGenerationRequest, "byteplus", "dreamina-seedance-2-0-260128")
	require.NoError(t, err)
	assert.Equal(t, "byteplus", in.Provider)
	assert.Equal(t, "dreamina-seedance-2-0-260128", in.Model)
	assert.Equal(t, "720p", in.Resolution)
	assert.Equal(t, "16:9", in.Ratio)
	assert.Equal(t, 10, in.DurationSeconds)
	assert.True(t, in.GenerateAudio)
	assert.Equal(t, "default", in.ServiceTier)
	assert.Equal(t, 2, in.NumReferenceImages)
	assert.Equal(t, 1, in.NumReferenceVideos)
	assert.Equal(t, 4, in.TotalReferenceVideoSeconds)
	assert.Equal(t, 1, in.NumReferenceAudios)
	assert.Equal(t, 6, in.TotalReferenceAudioSeconds)
}

func TestExtractEstimateInputFromBody_OpenAICompatibleVideo(t *testing.T) {
	body := map[string]any{
		"model":   "sora-2",
		"size":    "720p",
		"seconds": "8",
	}
	in, err := newTestCatalog(nil, nil).ExtractEstimateInputFromBody(body, schemas.VideoGenerationRequest, "openai", "sora-2")
	require.NoError(t, err)
	assert.Equal(t, "720p", in.Resolution)
	assert.Equal(t, 8, in.DurationSeconds)
}

func TestExtractEstimateInputFromBody_ChatParams(t *testing.T) {
	body := map[string]any{
		"model": "gpt-4o",
		"params": map[string]any{
			"max_completion_tokens": 256.0,
			"service_tier":          "flex",
			"reasoning": map[string]any{
				"effort": "high",
			},
		},
	}
	in, err := newTestCatalog(nil, nil).ExtractEstimateInputFromBody(body, schemas.ChatCompletionRequest, "openai", "gpt-4o")
	require.NoError(t, err)
	assert.Equal(t, 256, in.MaxCompletionTokens)
	assert.Equal(t, "flex", in.ServiceTier)
	assert.Equal(t, "high", in.ReasoningEffort)
}

func TestExtractEstimateInputFromBody_ImageGeneration(t *testing.T) {
	body := map[string]any{
		"model":   "gpt-image-1",
		"n":       4.0,
		"size":    "512x512",
		"quality": "medium",
	}
	in, err := newTestCatalog(nil, nil).ExtractEstimateInputFromBody(body, schemas.ImageGenerationRequest, "openai", "gpt-image-1")
	require.NoError(t, err)
	assert.Equal(t, 4, in.ImageCount)
	assert.Equal(t, 512, in.ImageWidth)
	assert.Equal(t, 512, in.ImageHeight)
	assert.Equal(t, "medium", in.ImageQuality)
}

func TestExtractEstimateInputFromBody_NilBody(t *testing.T) {
	_, err := newTestCatalog(nil, nil).ExtractEstimateInputFromBody(nil, schemas.ChatCompletionRequest, "openai", "gpt-4o")
	require.Error(t, err)
}

// =========================================================================
// End-to-end: extractor + EstimateCost together
// =========================================================================

func TestEstimateCost_EndToEnd_SeedanceFromBody(t *testing.T) {
	const model = "dreamina-seedance-2-0-260128"
	mc := newTestCatalog(nil, nil)
	mc.logger = noOpLogger{}
	installEstimateOverride(t, mc,
		model,
		`(resolution == "1080p" ? duration_seconds * 0.20 :
		  resolution == "720p"  ? duration_seconds * 0.15 :
		  duration_seconds * 0.10)
		 + num_reference_images * 0.01
		 + num_reference_videos * 0.05`,
		schemas.VideoGenerationRequest)

	body := map[string]any{
		"model": model,
		"content": []any{
			map[string]any{"type": "image_url", "role": "reference_image"},
			map[string]any{"type": "image_url", "role": "reference_image"},
			map[string]any{"type": "video_url", "role": "reference_video"},
		},
		"resolution": "720p",
		"duration":   5.0,
	}
	in, err := mc.ExtractEstimateInputFromBody(body, schemas.VideoGenerationRequest, "byteplus", model)
	require.NoError(t, err)

	cost, err := mc.EstimateCost(in, PricingLookupScopes{Provider: "byteplus"})
	require.NoError(t, err)
	// 5 * 0.15 + 2*0.01 + 1*0.05 = 0.75 + 0.02 + 0.05 = 0.82
	assert.InDelta(t, 0.82, cost, 1e-12)
}
