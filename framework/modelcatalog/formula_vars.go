package modelcatalog

import (
	"strconv"
	"strings"

	"github.com/maximhq/bifrost/core/schemas"
	"github.com/maximhq/bifrost/framework/modelcatalog/formula"
)

// buildPostResponseFormulaVars assembles the CEL variable map used to evaluate
// a pricing formula at post-response cost calculation time. Variables that
// cannot be derived from the response usage (e.g. reasoning_effort, which is a
// request-side parameter) are populated with their zero value so formulas can
// safely reference them. Numeric variables are passed as float64 because the
// formula CEL environment declares all numeric variables as cel.DoubleType.
func buildPostResponseFormulaVars(input costInput, provider, model string, requestType schemas.RequestType) map[string]any {
	vars := map[string]any{
		formula.VarModel:       model,
		formula.VarProvider:    provider,
		formula.VarRequestType: string(requestType),

		formula.VarPromptTokens:      0.0,
		formula.VarCompletionTokens:  0.0,
		formula.VarCachedReadTokens:  0.0,
		formula.VarCachedWriteTokens: 0.0,
		formula.VarTotalTokens:       0.0,
		formula.VarServiceTier:       serviceTierString(input.tier),
		formula.VarReasoningEffort:   "",
		formula.VarNumSearchQueries:  0.0,

		formula.VarImageCount:        0.0,
		formula.VarImageWidth:        0.0,
		formula.VarImageHeight:       0.0,
		formula.VarImageQuality:      input.imageQuality,
		formula.VarImageInputTokens:  0.0,
		formula.VarImageOutputTokens: 0.0,

		formula.VarAudioSeconds:      0.0,
		formula.VarAudioInputChars:   float64(input.audioTextInputChars),
		formula.VarAudioInputTokens:  0.0,
		formula.VarAudioOutputTokens: 0.0,

		formula.VarVideoSeconds:                0.0,
		formula.VarDurationSeconds:             0.0,
		formula.VarResolution:                  "",
		formula.VarRatio:                       "",
		formula.VarGenerateAudio:               false,
		formula.VarNumReferenceImages:          0.0,
		formula.VarNumReferenceVideos:          0.0,
		formula.VarTotalReferenceVideoSeconds:  0.0,
		formula.VarNumReferenceAudios:          0.0,
		formula.VarTotalReferenceAudioSeconds:  0.0,

		formula.VarPagesProcessed: 0.0,
		formula.VarIsAnnotated:    false,
	}

	if input.usage != nil {
		vars[formula.VarPromptTokens] = float64(input.usage.PromptTokens)
		vars[formula.VarCompletionTokens] = float64(input.usage.CompletionTokens)
		vars[formula.VarTotalTokens] = float64(input.usage.TotalTokens)
		if input.usage.PromptTokensDetails != nil {
			vars[formula.VarCachedReadTokens] = float64(input.usage.PromptTokensDetails.CachedReadTokens)
			vars[formula.VarCachedWriteTokens] = float64(input.usage.PromptTokensDetails.CachedWriteTokens)
			vars[formula.VarAudioInputTokens] = float64(input.usage.PromptTokensDetails.AudioTokens)
		}
		if input.usage.CompletionTokensDetails != nil {
			vars[formula.VarAudioOutputTokens] = float64(input.usage.CompletionTokensDetails.AudioTokens)
			if input.usage.CompletionTokensDetails.NumSearchQueries != nil {
				vars[formula.VarNumSearchQueries] = float64(*input.usage.CompletionTokensDetails.NumSearchQueries)
			}
		}
	}

	if input.imageUsage != nil {
		// image_count exposes the number of generated images (used for per-image
		// pricing). NumInputImages is the input side; OutputTokensDetails.NImages
		// is the output count populated from the response Data array.
		var imageCount int
		if input.imageUsage.OutputTokensDetails != nil {
			imageCount = input.imageUsage.OutputTokensDetails.NImages
		}
		vars[formula.VarImageCount] = float64(imageCount)
		vars[formula.VarImageInputTokens] = float64(input.imageUsage.InputTokens)
		vars[formula.VarImageOutputTokens] = float64(input.imageUsage.OutputTokens)
	}
	if w, h, ok := parseImageSize(input.imageSize); ok {
		vars[formula.VarImageWidth] = float64(w)
		vars[formula.VarImageHeight] = float64(h)
	}

	if input.audioSeconds != nil {
		vars[formula.VarAudioSeconds] = float64(*input.audioSeconds)
	}
	if input.audioTokenDetails != nil {
		// Transcription request: audio token details are split between text and audio inputs.
		vars[formula.VarAudioInputTokens] = float64(input.audioTokenDetails.AudioTokens)
	}

	if input.videoSeconds != nil {
		vars[formula.VarVideoSeconds] = float64(*input.videoSeconds)
		vars[formula.VarDurationSeconds] = float64(*input.videoSeconds)
	}

	if input.ocrProcessedPages != nil {
		vars[formula.VarPagesProcessed] = float64(*input.ocrProcessedPages)
	}
	if input.ocrIsAnnotated != nil {
		vars[formula.VarIsAnnotated] = *input.ocrIsAnnotated
	}

	return vars
}

// buildEstimateFormulaVars assembles the CEL variable map for pre-request
// (estimation) cost evaluation. Same variable names as the post-response
// builder so that formulas are agnostic to which path provided the values;
// the only practical difference is that prompt-token estimation is a future
// addition (the current value is whatever the caller put in EstimateInput,
// typically 0 when no local tokenizer is available).
func buildEstimateFormulaVars(in *EstimateInput) map[string]any {
	return map[string]any{
		formula.VarModel:       in.Model,
		formula.VarProvider:    in.Provider,
		formula.VarRequestType: string(in.RequestType),

		formula.VarPromptTokens:      float64(in.PromptTokens),
		formula.VarCompletionTokens:  float64(in.MaxCompletionTokens),
		formula.VarCachedReadTokens:  float64(in.CachedReadTokens),
		formula.VarCachedWriteTokens: float64(in.CachedWriteTokens),
		formula.VarTotalTokens:       float64(in.PromptTokens + in.MaxCompletionTokens),
		formula.VarServiceTier:       in.ServiceTier,
		formula.VarReasoningEffort:   in.ReasoningEffort,
		formula.VarNumSearchQueries:  float64(in.NumSearchQueries),

		formula.VarImageCount:        float64(in.ImageCount),
		formula.VarImageWidth:        float64(in.ImageWidth),
		formula.VarImageHeight:       float64(in.ImageHeight),
		formula.VarImageQuality:      in.ImageQuality,
		formula.VarImageInputTokens:  float64(in.ImageInputTokens),
		formula.VarImageOutputTokens: float64(in.ImageOutputTokens),

		formula.VarAudioSeconds:      float64(in.AudioSeconds),
		formula.VarAudioInputChars:   float64(in.AudioInputChars),
		formula.VarAudioInputTokens:  float64(in.AudioInputTokens),
		formula.VarAudioOutputTokens: float64(in.AudioOutputTokens),

		formula.VarVideoSeconds:                float64(in.VideoSeconds),
		formula.VarDurationSeconds:             float64(in.DurationSeconds),
		formula.VarResolution:                  in.Resolution,
		formula.VarRatio:                       in.Ratio,
		formula.VarGenerateAudio:               in.GenerateAudio,
		formula.VarNumReferenceImages:          float64(in.NumReferenceImages),
		formula.VarNumReferenceVideos:          float64(in.NumReferenceVideos),
		formula.VarTotalReferenceVideoSeconds:  float64(in.TotalReferenceVideoSeconds),
		formula.VarNumReferenceAudios:          float64(in.NumReferenceAudios),
		formula.VarTotalReferenceAudioSeconds:  float64(in.TotalReferenceAudioSeconds),

		formula.VarPagesProcessed: float64(in.PagesProcessed),
		formula.VarIsAnnotated:    in.IsAnnotated,
	}
}

// serviceTierString converts the internal serviceTier struct back to the
// canonical string form used by formulas. An empty string represents the
// default tier so that formulas can use the idiomatic
// `service_tier == "priority"` check.
func serviceTierString(tier serviceTier) string {
	switch {
	case tier.isPriority:
		return "priority"
	case tier.isFlex:
		return "flex"
	}
	return ""
}

// parseImageSize parses a "WxH" string (e.g. "1024x1024") into width and height
// integers. Returns ok=false when the input is empty or malformed.
func parseImageSize(size string) (int, int, bool) {
	if size == "" {
		return 0, 0, false
	}
	parts := strings.SplitN(strings.ToLower(size), "x", 2)
	if len(parts) != 2 {
		return 0, 0, false
	}
	w, err := strconv.Atoi(strings.TrimSpace(parts[0]))
	if err != nil {
		return 0, 0, false
	}
	h, err := strconv.Atoi(strings.TrimSpace(parts[1]))
	if err != nil {
		return 0, 0, false
	}
	return w, h, true
}
