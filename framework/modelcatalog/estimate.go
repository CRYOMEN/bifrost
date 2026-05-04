package modelcatalog

import (
	"fmt"

	"github.com/maximhq/bifrost/core/schemas"
	"github.com/maximhq/bifrost/framework/modelcatalog/formula"
)

// EstimateInput carries the variables a pricing formula needs to evaluate the
// cost of a request before it is sent to a provider. Fields are flat — the same
// shape covers chat, embedding, image, audio, video, and OCR — and unset
// numeric/string/bool fields naturally map to zero values that formulas can
// safely reference. Both the typed (BifrostRequest) and raw-body (HTTP
// transport) extractors target this struct so the downstream evaluator does
// not care which path produced the input.
type EstimateInput struct {
	// Routing key — required. Identify the candidate (provider, model) that
	// the cost is being estimated for.
	Provider    string
	Model       string
	RequestType schemas.RequestType

	// Text / chat / responses / embedding / rerank
	PromptTokens        int    // 0 when not estimated; a local tokenizer integration is a future addition
	MaxCompletionTokens int    // worst-case output bound for chat estimation
	CachedReadTokens    int
	CachedWriteTokens   int
	NumSearchQueries    int
	ServiceTier         string // "default" | "priority" | "flex" | ""
	ReasoningEffort     string // "low" | "medium" | "high" | ""

	// Image generation / edit / variation
	ImageCount        int
	ImageWidth        int
	ImageHeight       int
	ImageQuality      string // "low" | "medium" | "high" | "auto" | ""
	ImageInputTokens  int
	ImageOutputTokens int

	// Audio (speech / transcription)
	AudioSeconds      int
	AudioInputChars   int
	AudioInputTokens  int
	AudioOutputTokens int

	// Video (Seedance-style)
	VideoSeconds                  int
	DurationSeconds               int
	Resolution                    string
	Ratio                         string
	GenerateAudio                 bool
	NumReferenceImages            int
	NumReferenceVideos            int
	TotalReferenceVideoSeconds    int
	NumReferenceAudios            int
	TotalReferenceAudioSeconds    int

	// OCR
	PagesProcessed int
	IsAnnotated    bool
}

// EstimateCost evaluates the pricing formula attached to the matching pricing
// override and returns the predicted cost for the request. It is used by
// pre-request paths (cost-based routing) where the response usage is not yet
// available.
//
// Errors:
//   - in is nil
//   - no pricing override matches (provider, model, request_type) under the scopes
//   - the matched override has no formula (admin opted out of pre-request estimation
//     for this scope; pure numeric overrides cannot be used here because formulas
//     are the only way to derive a cost from request-side variables)
//   - formula evaluation fails
func (mc *ModelCatalog) EstimateCost(in *EstimateInput, scopes PricingLookupScopes) (float64, error) {
	if in == nil {
		return 0, fmt.Errorf("estimate input is nil")
	}

	mc.overridesMu.RLock()
	custom := mc.customPricing
	mc.overridesMu.RUnlock()

	if custom == nil {
		return 0, fmt.Errorf("no pricing overrides loaded")
	}

	mode := normalizeRequestType(in.RequestType)
	if mode == "unknown" {
		return 0, fmt.Errorf("unsupported request_type %q for estimation", in.RequestType)
	}

	if scopes.Provider == "" {
		scopes.Provider = in.Provider
	}

	match := custom.resolve(in.Model, mode, scopes)
	if match == nil {
		return 0, fmt.Errorf("no pricing override found for provider=%s model=%s request_type=%s",
			in.Provider, in.Model, in.RequestType)
	}
	if match.FormulaProgram == nil {
		return 0, fmt.Errorf("pricing override for provider=%s model=%s request_type=%s has no formula; pre-request estimation requires a formula",
			in.Provider, in.Model, in.RequestType)
	}

	vars := buildEstimateFormulaVars(in)
	cost, err := formula.Eval(match.FormulaProgram, vars)
	if err != nil {
		return 0, fmt.Errorf("formula evaluation failed: %w", err)
	}
	return cost, nil
}
