// Package formula provides a CEL-based pricing formula evaluator. Pricing overrides
// may attach a formula expression that returns a computed cost (double) given the
// usage variables of the current request. The package exposes a singleton CEL
// environment, a compile cache, and validation helpers used both at admin-write
// time (validation) and at runtime (cost calculation).
package formula

import (
	"math"
	"sync"

	"github.com/google/cel-go/cel"
	"github.com/google/cel-go/common/types"
	"github.com/google/cel-go/common/types/ref"
)

// Variable names used in formula expressions. Centralized so that callers
// building variable maps and tests can reference them without typos.
const (
	// Universal context
	VarModel       = "model"
	VarProvider    = "provider"
	VarRequestType = "request_type"

	// Text / chat / responses / embedding / rerank
	VarPromptTokens      = "prompt_tokens"
	VarCompletionTokens  = "completion_tokens"
	VarCachedReadTokens  = "cached_read_tokens"
	VarCachedWriteTokens = "cached_write_tokens"
	VarTotalTokens       = "total_tokens"
	VarServiceTier       = "service_tier"
	VarReasoningEffort   = "reasoning_effort"
	VarNumSearchQueries  = "num_search_queries"

	// Image
	VarImageCount        = "image_count"
	VarImageWidth        = "image_width"
	VarImageHeight       = "image_height"
	VarImageQuality      = "image_quality"
	VarImageInputTokens  = "image_input_tokens"
	VarImageOutputTokens = "image_output_tokens"

	// Audio
	VarAudioSeconds      = "audio_seconds"
	VarAudioInputChars   = "audio_input_chars"
	VarAudioInputTokens  = "audio_input_tokens"
	VarAudioOutputTokens = "audio_output_tokens"

	// Video
	VarVideoSeconds                = "video_seconds"
	VarDurationSeconds             = "duration_seconds"
	VarResolution                  = "resolution"
	VarRatio                       = "ratio"
	VarGenerateAudio               = "generate_audio"
	VarNumReferenceImages          = "num_reference_images"
	VarNumReferenceVideos          = "num_reference_videos"
	VarTotalReferenceVideoSeconds  = "total_reference_video_seconds"
	VarNumReferenceAudios          = "num_reference_audios"
	VarTotalReferenceAudioSeconds  = "total_reference_audio_seconds"

	// OCR
	VarPagesProcessed = "pages_processed"
	VarIsAnnotated    = "is_annotated"
)

var (
	envOnce sync.Once
	envInst *cel.Env
	envErr  error
)

// env returns the singleton CEL environment used to compile and evaluate
// pricing formulas. Numeric variables are declared as double so that arithmetic
// mixes naturally with double literals (CEL does not auto-promote int to double).
func env() (*cel.Env, error) {
	envOnce.Do(func() {
		envInst, envErr = cel.NewEnv(
			cel.Variable(VarModel, cel.StringType),
			cel.Variable(VarProvider, cel.StringType),
			cel.Variable(VarRequestType, cel.StringType),

			cel.Variable(VarPromptTokens, cel.DoubleType),
			cel.Variable(VarCompletionTokens, cel.DoubleType),
			cel.Variable(VarCachedReadTokens, cel.DoubleType),
			cel.Variable(VarCachedWriteTokens, cel.DoubleType),
			cel.Variable(VarTotalTokens, cel.DoubleType),
			cel.Variable(VarServiceTier, cel.StringType),
			cel.Variable(VarReasoningEffort, cel.StringType),
			cel.Variable(VarNumSearchQueries, cel.DoubleType),

			cel.Variable(VarImageCount, cel.DoubleType),
			cel.Variable(VarImageWidth, cel.DoubleType),
			cel.Variable(VarImageHeight, cel.DoubleType),
			cel.Variable(VarImageQuality, cel.StringType),
			cel.Variable(VarImageInputTokens, cel.DoubleType),
			cel.Variable(VarImageOutputTokens, cel.DoubleType),

			cel.Variable(VarAudioSeconds, cel.DoubleType),
			cel.Variable(VarAudioInputChars, cel.DoubleType),
			cel.Variable(VarAudioInputTokens, cel.DoubleType),
			cel.Variable(VarAudioOutputTokens, cel.DoubleType),

			cel.Variable(VarVideoSeconds, cel.DoubleType),
			cel.Variable(VarDurationSeconds, cel.DoubleType),
			cel.Variable(VarResolution, cel.StringType),
			cel.Variable(VarRatio, cel.StringType),
			cel.Variable(VarGenerateAudio, cel.BoolType),
			cel.Variable(VarNumReferenceImages, cel.DoubleType),
			cel.Variable(VarNumReferenceVideos, cel.DoubleType),
			cel.Variable(VarTotalReferenceVideoSeconds, cel.DoubleType),
			cel.Variable(VarNumReferenceAudios, cel.DoubleType),
			cel.Variable(VarTotalReferenceAudioSeconds, cel.DoubleType),

			cel.Variable(VarPagesProcessed, cel.DoubleType),
			cel.Variable(VarIsAnnotated, cel.BoolType),

			mathMaxFunc(),
			mathMinFunc(),
		)
	})
	return envInst, envErr
}

// mathMaxFunc registers math.max(a, b) returning the greater of two doubles.
// Useful for enforcing minimum charges in formulas, e.g. math.max(0.001, ...).
func mathMaxFunc() cel.EnvOption {
	return cel.Function("math.max",
		cel.Overload("math_max_double_double",
			[]*cel.Type{cel.DoubleType, cel.DoubleType},
			cel.DoubleType,
			cel.BinaryBinding(func(lhs, rhs ref.Val) ref.Val {
				a, ok := lhs.(types.Double)
				if !ok {
					return types.NewErr("math.max: lhs must be double")
				}
				b, ok := rhs.(types.Double)
				if !ok {
					return types.NewErr("math.max: rhs must be double")
				}
				return types.Double(math.Max(float64(a), float64(b)))
			}),
		),
	)
}

// mathMinFunc registers math.min(a, b) returning the lesser of two doubles.
func mathMinFunc() cel.EnvOption {
	return cel.Function("math.min",
		cel.Overload("math_min_double_double",
			[]*cel.Type{cel.DoubleType, cel.DoubleType},
			cel.DoubleType,
			cel.BinaryBinding(func(lhs, rhs ref.Val) ref.Val {
				a, ok := lhs.(types.Double)
				if !ok {
					return types.NewErr("math.min: lhs must be double")
				}
				b, ok := rhs.(types.Double)
				if !ok {
					return types.NewErr("math.min: rhs must be double")
				}
				return types.Double(math.Min(float64(a), float64(b)))
			}),
		),
	)
}
