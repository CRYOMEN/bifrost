package modelcatalog

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/maximhq/bifrost/core/schemas"
	"github.com/maximhq/bifrost/framework/modelcatalog/tokenizer"
)

// ExtractEstimateInputFromBifrostRequest builds an EstimateInput from a typed
// BifrostRequest. Only request types whose pricing depends on values knowable
// before sending the request are supported (chat, video, image, embedding,
// speech, OCR). For request types where cost is fully response-driven (e.g.
// transcription with unknown audio duration) the function still returns a
// valid input — the formula author can choose which variables to use.
//
// For chat/responses/embedding the catalog's tokenizer is consulted to
// populate prompt_tokens; the tokenizer is a CompositeEstimator that uses
// tiktoken for OpenAI-family models and falls back to a chars/4 heuristic
// for other providers. Token counts are estimates, never authoritative —
// real billing uses provider response usage.
func (mc *ModelCatalog) ExtractEstimateInputFromBifrostRequest(req *schemas.BifrostRequest) (*EstimateInput, error) {
	if req == nil {
		return nil, fmt.Errorf("bifrost request is nil")
	}

	provider, model, _ := req.GetRequestFields()
	in := &EstimateInput{
		Provider:    string(provider),
		Model:       model,
		RequestType: req.RequestType,
	}

	switch {
	case req.ChatRequest != nil:
		extractChatParams(req.ChatRequest.Params, in)
		if msgs := chatMessagesFromRequest(req.ChatRequest); len(msgs) > 0 {
			if n, err := mc.tokenizerFor().EstimatePromptTokens(in.Provider, in.Model, msgs); err == nil {
				in.PromptTokens = n
			}
		}

	case req.TextCompletionRequest != nil:
		// TextCompletion has no service_tier or reasoning; only token bounds matter.
		// The catalog's chat-side variables are used; nothing to populate here yet
		// because the legacy text-completion params do not expose max_completion_tokens
		// in a uniform way.

	case req.ResponsesRequest != nil:
		// ResponsesRequest mirrors chat for cost-relevant fields; reuse where applicable.
		// Currently no shared param accessor — leave token bounds at zero so formulas
		// degrade to constants or response-side variables.

	case req.EmbeddingRequest != nil:
		if text := embeddingInputText(req.EmbeddingRequest.Input); text != "" {
			if n, err := mc.tokenizerFor().EstimateTextTokens(in.Provider, in.Model, text); err == nil {
				in.PromptTokens = n
			}
		}

	case req.RerankRequest != nil:
		// Rerank cost is dominated by query+doc tokens, which are not separable
		// pre-request without tokenization. Leave defaults.

	case req.SpeechRequest != nil:
		if req.SpeechRequest.Input != nil {
			in.AudioInputChars = utf8.RuneCountInString(req.SpeechRequest.Input.Input)
		}

	case req.TranscriptionRequest != nil:
		// Audio duration is unknown until provider processes the file. Caller
		// can override AudioSeconds explicitly if they have it (e.g. from
		// metadata they extracted client-side).

	case req.ImageGenerationRequest != nil:
		extractImageParams(req.ImageGenerationRequest.Params, in)

	case req.ImageEditRequest != nil:
		// ImageEdit shares ImageGenerationParameters at runtime via embedded structs;
		// the parameters helper above is reused only when shapes line up. For now
		// edit/variation variants leave defaults — admins can populate via raw-body
		// extractor (future).

	case req.ImageVariationRequest != nil:

	case req.VideoGenerationRequest != nil:
		extractVideoGenerationParams(req.VideoGenerationRequest, in)

	case req.VideoRemixRequest != nil:
		// Remix reuses input video; not handled in this extractor pass.

	case req.OCRRequest != nil:
		extractOCRParams(req.OCRRequest, in)

	default:
		return nil, fmt.Errorf("estimation not supported for request_type %q", req.RequestType)
	}

	return in, nil
}

// tokenizerFor returns the catalog's configured token estimator, or the
// process-default composite estimator when the catalog was constructed
// without one (defensive — production paths always set it).
func (mc *ModelCatalog) tokenizerFor() tokenizer.Estimator {
	if mc.tokenizer != nil {
		return mc.tokenizer
	}
	return tokenizer.Default()
}

// chatMessagesFromRequest flattens a typed BifrostChatRequest's messages into
// the tokenizer's Message shape. Multimodal content parts are skipped — only
// text contributes to prompt token counts; image/audio inputs are accounted
// for separately in their respective formula variables.
func chatMessagesFromRequest(req *schemas.BifrostChatRequest) []tokenizer.Message {
	if req == nil || len(req.Input) == 0 {
		return nil
	}
	out := make([]tokenizer.Message, 0, len(req.Input))
	for _, m := range req.Input {
		text := flattenChatMessageContent(m)
		if text == "" {
			continue
		}
		out = append(out, tokenizer.Message{Role: string(m.Role), Content: text})
	}
	return out
}

// flattenChatMessageContent extracts the text portion of a single chat
// message, handling both string and multipart shapes. Non-text parts return
// the empty string for that part, which the caller's join silently drops.
func flattenChatMessageContent(m schemas.ChatMessage) string {
	if m.Content == nil {
		return ""
	}
	if m.Content.ContentStr != nil {
		return *m.Content.ContentStr
	}
	if m.Content.ContentBlocks != nil {
		var parts []string
		for _, b := range m.Content.ContentBlocks {
			if b.Type == schemas.ChatContentBlockTypeText && b.Text != nil {
				parts = append(parts, *b.Text)
			}
		}
		return strings.Join(parts, " ")
	}
	return ""
}

// embeddingInputText flattens an EmbeddingInput's text variants into a single
// blob for tokenization. Numeric (already-encoded) inputs return empty
// because their token count is determined by the slice length itself.
func embeddingInputText(input *schemas.EmbeddingInput) string {
	if input == nil {
		return ""
	}
	if input.Text != nil {
		return *input.Text
	}
	if len(input.Texts) > 0 {
		return strings.Join(input.Texts, " ")
	}
	return ""
}

func extractChatParams(p *schemas.ChatParameters, in *EstimateInput) {
	if p == nil {
		return
	}
	if p.MaxCompletionTokens != nil {
		in.MaxCompletionTokens = *p.MaxCompletionTokens
	}
	if p.ServiceTier != nil {
		in.ServiceTier = *p.ServiceTier
	}
	if p.Reasoning != nil && p.Reasoning.Effort != nil {
		in.ReasoningEffort = *p.Reasoning.Effort
	}
}

func extractImageParams(p *schemas.ImageGenerationParameters, in *EstimateInput) {
	if p == nil {
		return
	}
	if p.N != nil {
		in.ImageCount = *p.N
	} else {
		// Default per OpenAI/most providers: one image when N is unspecified.
		in.ImageCount = 1
	}
	if p.Size != nil {
		if w, h, ok := parseImageSize(*p.Size); ok {
			in.ImageWidth = w
			in.ImageHeight = h
		}
	}
	if p.Quality != nil {
		in.ImageQuality = *p.Quality
	}
}

func extractVideoGenerationParams(req *schemas.BifrostVideoGenerationRequest, in *EstimateInput) {
	// Resolution lives in Params.Size (e.g. "720p" or "1280x720" depending on provider).
	if req.Params != nil {
		if req.Params.Size != "" {
			in.Resolution = req.Params.Size
			if w, h, ok := parseImageSize(req.Params.Size); ok {
				in.ImageWidth = w
				in.ImageHeight = h
			}
		}
		if req.Params.Seconds != nil {
			if n, err := strconv.Atoi(strings.TrimSpace(*req.Params.Seconds)); err == nil {
				in.DurationSeconds = n
				in.VideoSeconds = n
			}
		}
		if req.Params.Audio != nil {
			in.GenerateAudio = *req.Params.Audio
		}
		if req.Params.VideoURI != nil && strings.TrimSpace(*req.Params.VideoURI) != "" {
			in.NumReferenceVideos = 1
		}
	}
	// Single first-frame image reference, OpenAI-compatible shape.
	if req.Input != nil && req.Input.InputReference != nil && strings.TrimSpace(*req.Input.InputReference) != "" {
		in.NumReferenceImages = 1
	}
}

func extractOCRParams(req *schemas.BifrostOCRRequest, in *EstimateInput) {
	if req.Params == nil {
		return
	}
	// When the user limits OCR to specific pages, treat that count as the worst
	// case for cost estimation. Otherwise PagesProcessed stays at 0 and formulas
	// must fall back to a constant or accept that estimation is unavailable.
	in.PagesProcessed = len(req.Params.Pages)
	if req.Params.DocumentAnnotationFormat != nil && *req.Params.DocumentAnnotationFormat != "" {
		in.IsAnnotated = true
	}
}
