package formula

// DefaultVars returns a map containing every variable declared in the formula
// CEL environment populated with its zero value, plus the routing-key fields
// populated from arguments. CEL errors at eval time when a referenced
// variable is missing from the variables map ("no such attribute"), so
// callers that don't know the full request shape — most notably the
// live-preview test-formula endpoint — must start from this map and overlay
// only the values they actually have.
//
// Numeric variables are typed as float64 because the CEL environment
// declares them as DoubleType; passing int would still work in many cases
// but float64 keeps the type identical to the post-response and pre-request
// builders for parity.
func DefaultVars(model, provider, requestType string) map[string]any {
	return map[string]any{
		VarModel:       model,
		VarProvider:    provider,
		VarRequestType: requestType,

		// Text / chat / responses / embedding / rerank
		VarPromptTokens:      0.0,
		VarCompletionTokens:  0.0,
		VarCachedReadTokens:  0.0,
		VarCachedWriteTokens: 0.0,
		VarTotalTokens:       0.0,
		VarServiceTier:       "",
		VarReasoningEffort:   "",
		VarNumSearchQueries:  0.0,

		// Image
		VarImageCount:        0.0,
		VarImageWidth:        0.0,
		VarImageHeight:       0.0,
		VarImageQuality:      "",
		VarImageInputTokens:  0.0,
		VarImageOutputTokens: 0.0,

		// Audio
		VarAudioSeconds:      0.0,
		VarAudioInputChars:   0.0,
		VarAudioInputTokens:  0.0,
		VarAudioOutputTokens: 0.0,

		// Video
		VarVideoSeconds:                0.0,
		VarDurationSeconds:             0.0,
		VarResolution:                  "",
		VarRatio:                       "",
		VarGenerateAudio:               false,
		VarNumReferenceImages:          0.0,
		VarNumReferenceVideos:          0.0,
		VarTotalReferenceVideoSeconds:  0.0,
		VarNumReferenceAudios:          0.0,
		VarTotalReferenceAudioSeconds:  0.0,

		// OCR
		VarPagesProcessed: 0.0,
		VarIsAnnotated:    false,
	}
}
