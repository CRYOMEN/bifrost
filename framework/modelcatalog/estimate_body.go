package modelcatalog

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/maximhq/bifrost/core/schemas"
	"github.com/maximhq/bifrost/framework/modelcatalog/tokenizer"
)

// ExtractEstimateInputFromBody builds an EstimateInput from a raw HTTP request
// body decoded into a map. This is the path used by the routing engine, where
// requests have not yet been parsed into Bifrost's typed schema and where
// provider-specific shapes (notably Seedance multimodal video) carry pricing
// inputs in fields the typed schema does not surface.
//
// The body is read non-destructively. Unknown or unparseable fields are
// silently ignored — the extractor's job is best-effort population, and any
// field it cannot fill stays at the zero value, which formulas treat as "0"
// or "" by design.
//
// For chat/responses/embedding the catalog's tokenizer is consulted to
// populate prompt_tokens (estimate, not authoritative).
func (mc *ModelCatalog) ExtractEstimateInputFromBody(body map[string]any, requestType schemas.RequestType, provider, model string) (*EstimateInput, error) {
	if body == nil {
		return nil, fmt.Errorf("request body is nil")
	}
	in := &EstimateInput{
		Provider:    provider,
		Model:       model,
		RequestType: requestType,
	}

	// service_tier sits at the top level for many provider APIs (BytePlus,
	// OpenAI flex/priority). Try to read it generically first.
	if s, ok := bodyString(body, "service_tier"); ok {
		in.ServiceTier = s
	}

	switch requestType {
	case schemas.ChatCompletionRequest, schemas.TextCompletionRequest, schemas.ResponsesRequest:
		extractChatBody(body, in)
		if msgs := chatMessagesFromBody(body, requestType); len(msgs) > 0 {
			if n, err := mc.tokenizerFor().EstimatePromptTokens(provider, model, msgs); err == nil {
				in.PromptTokens = n
			}
		}
	case schemas.ImageGenerationRequest, schemas.ImageEditRequest, schemas.ImageVariationRequest:
		extractImageBody(body, in)
	case schemas.VideoGenerationRequest, schemas.VideoRemixRequest:
		extractVideoBody(body, in)
	case schemas.SpeechRequest:
		extractSpeechBody(body, in)
	case schemas.OCRRequest:
		extractOCRBody(body, in)
	case schemas.EmbeddingRequest:
		if text := embeddingInputTextFromBody(body); text != "" {
			if n, err := mc.tokenizerFor().EstimateTextTokens(provider, model, text); err == nil {
				in.PromptTokens = n
			}
		}
	case schemas.RerankRequest, schemas.TranscriptionRequest:
		// Rerank pricing depends on doc tokens which are not separable from
		// the query without provider-specific knowledge. Transcription cost
		// hinges on audio duration which is not knowable from the request.
		// Both rely on response-side data; pre-request estimation is best
		// served by constant formulas for these types.
	default:
		return nil, fmt.Errorf("estimation not supported for request_type %q", requestType)
	}

	return in, nil
}

// chatMessagesFromBody walks the OpenAI-shaped messages array in the body
// and produces the tokenizer's Message shape. Multimodal content parts are
// concatenated as text only — image/audio fragments contribute to other
// formula variables, not to prompt tokens.
func chatMessagesFromBody(body map[string]any, requestType schemas.RequestType) []tokenizer.Message {
	// Responses API uses "input" instead of "messages"; chat/text use "messages".
	rawKey := "messages"
	if requestType == schemas.ResponsesRequest {
		rawKey = "input"
	}
	rawMsgs, ok := body[rawKey].([]any)
	if !ok {
		// Fall back to the alternate key — providers occasionally mix shapes.
		if rawKey == "messages" {
			rawMsgs, _ = body["input"].([]any)
		} else {
			rawMsgs, _ = body["messages"].([]any)
		}
	}
	if len(rawMsgs) == 0 {
		// Last resort: a top-level "prompt" string (text-completion style).
		if s, ok := bodyString(body, "prompt"); ok && s != "" {
			return []tokenizer.Message{{Role: "user", Content: s}}
		}
		return nil
	}

	out := make([]tokenizer.Message, 0, len(rawMsgs))
	for _, raw := range rawMsgs {
		m, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		role, _ := bodyString(m, "role")
		text := flattenBodyContent(m["content"])
		if text == "" {
			continue
		}
		out = append(out, tokenizer.Message{Role: role, Content: text})
	}
	return out
}

// flattenBodyContent extracts text from a JSON-decoded message content, which
// may be a plain string or an array of typed parts. Non-text parts return ""
// (the join silently drops them).
func flattenBodyContent(content any) string {
	switch c := content.(type) {
	case string:
		return c
	case []any:
		var parts []string
		for _, raw := range c {
			part, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			if t, _ := bodyString(part, "type"); t != "text" && t != "" {
				continue
			}
			if s, ok := bodyString(part, "text"); ok && s != "" {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, " ")
	}
	return ""
}

// embeddingInputTextFromBody extracts the input text from an embedding
// request body. The OpenAI shape supports "input": string OR array of
// strings; both flatten into a single blob for tokenization.
func embeddingInputTextFromBody(body map[string]any) string {
	v, ok := body["input"]
	if !ok {
		return ""
	}
	switch t := v.(type) {
	case string:
		return t
	case []any:
		var parts []string
		for _, item := range t {
			if s, ok := item.(string); ok && s != "" {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, " ")
	}
	return ""
}

func extractChatBody(body map[string]any, in *EstimateInput) {
	// Chat-completion-style payloads put pricing inputs under "params" or at
	// the top level depending on the provider. Try params first, then fall
	// back to top-level keys.
	src := body
	if p, ok := body["params"].(map[string]any); ok {
		src = p
	}
	if n, ok := bodyInt(src, "max_completion_tokens"); ok {
		in.MaxCompletionTokens = n
	} else if n, ok := bodyInt(src, "max_tokens"); ok {
		// Legacy parameter name still used by some providers.
		in.MaxCompletionTokens = n
	}
	if s, ok := bodyString(src, "service_tier"); ok {
		in.ServiceTier = s
	}
	if r, ok := src["reasoning"].(map[string]any); ok {
		if effort, ok := bodyString(r, "effort"); ok {
			in.ReasoningEffort = effort
		}
	} else if effort, ok := bodyString(src, "reasoning_effort"); ok {
		in.ReasoningEffort = effort
	}
}

func extractImageBody(body map[string]any, in *EstimateInput) {
	if n, ok := bodyInt(body, "n"); ok {
		in.ImageCount = n
	} else {
		in.ImageCount = 1
	}
	if s, ok := bodyString(body, "size"); ok {
		if w, h, ok := parseImageSize(s); ok {
			in.ImageWidth = w
			in.ImageHeight = h
		}
	}
	if q, ok := bodyString(body, "quality"); ok {
		in.ImageQuality = q
	}
}

func extractVideoBody(body map[string]any, in *EstimateInput) {
	// BytePlus / Seedance style — pricing inputs sit at the top level.
	if s, ok := bodyString(body, "resolution"); ok {
		in.Resolution = s
	}
	if r, ok := bodyString(body, "ratio"); ok {
		in.Ratio = r
	}
	if d, ok := bodyInt(body, "duration"); ok {
		in.DurationSeconds = d
		in.VideoSeconds = d
	}
	if b, ok := bodyBool(body, "generate_audio"); ok {
		in.GenerateAudio = b
	}

	// OpenAI-compatible video — falls back to size/seconds.
	if in.Resolution == "" {
		if s, ok := bodyString(body, "size"); ok {
			in.Resolution = s
			if w, h, ok := parseImageSize(s); ok {
				in.ImageWidth = w
				in.ImageHeight = h
			}
		}
	}
	if in.DurationSeconds == 0 {
		if s, ok := bodyString(body, "seconds"); ok {
			if n, err := strconv.Atoi(strings.TrimSpace(s)); err == nil {
				in.DurationSeconds = n
				in.VideoSeconds = n
			}
		}
	}

	// content[] walk — Seedance multimodal references. Counts entries by
	// (type, role) pairs and accumulates total seconds for video/audio refs
	// when their objects expose a duration. Unknown shapes are ignored.
	if items, ok := body["content"].([]any); ok {
		for _, raw := range items {
			item, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			t, _ := bodyString(item, "type")
			role, _ := bodyString(item, "role")
			switch {
			case t == "image_url" && (role == "reference_image" || role == ""):
				// Empty role on an image_url defaults to first_frame; we count
				// only explicit reference_image. first/last frames are not
				// pricing-driving for Seedance — they are part of the base cost.
				if role == "reference_image" {
					in.NumReferenceImages++
				}
			case t == "video_url" && role == "reference_video":
				in.NumReferenceVideos++
				if vu, ok := item["video_url"].(map[string]any); ok {
					if d, ok := bodyInt(vu, "duration"); ok {
						in.TotalReferenceVideoSeconds += d
					}
				}
			case t == "audio_url" && role == "reference_audio":
				in.NumReferenceAudios++
				if au, ok := item["audio_url"].(map[string]any); ok {
					if d, ok := bodyInt(au, "duration"); ok {
						in.TotalReferenceAudioSeconds += d
					}
				}
			}
		}
	}
}

func extractSpeechBody(body map[string]any, in *EstimateInput) {
	// TTS providers price by character count of input text.
	src := body
	if input, ok := body["input"].(map[string]any); ok {
		src = input
	}
	if s, ok := bodyString(src, "input"); ok {
		in.AudioInputChars = utf8.RuneCountInString(s)
	} else if s, ok := bodyString(body, "input"); ok {
		// "input" sometimes a top-level string in OpenAI-compat shape.
		in.AudioInputChars = utf8.RuneCountInString(s)
	}
}

func extractOCRBody(body map[string]any, in *EstimateInput) {
	src := body
	if p, ok := body["params"].(map[string]any); ok {
		src = p
	}
	if pages, ok := src["pages"].([]any); ok {
		in.PagesProcessed = len(pages)
	}
	if format, ok := bodyString(src, "document_annotation_format"); ok && format != "" {
		in.IsAnnotated = true
	}
}

// ---------------------------------------------------------------------------
// type-tolerant body accessors
//
// JSON decoded into map[string]any uses float64 for numbers and string for
// strings. These helpers normalize both, and treat numeric-looking strings as
// numbers so providers that double-encode (e.g. integer fields serialized as
// strings) still round-trip correctly.
// ---------------------------------------------------------------------------

func bodyString(body map[string]any, key string) (string, bool) {
	v, ok := body[key]
	if !ok {
		return "", false
	}
	switch t := v.(type) {
	case string:
		return t, true
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64), true
	case bool:
		return strconv.FormatBool(t), true
	}
	return "", false
}

func bodyInt(body map[string]any, key string) (int, bool) {
	v, ok := body[key]
	if !ok {
		return 0, false
	}
	switch t := v.(type) {
	case float64:
		return int(t), true
	case int:
		return t, true
	case int64:
		return int(t), true
	case string:
		if n, err := strconv.Atoi(strings.TrimSpace(t)); err == nil {
			return n, true
		}
	}
	return 0, false
}

func bodyBool(body map[string]any, key string) (bool, bool) {
	v, ok := body[key]
	if !ok {
		return false, false
	}
	switch t := v.(type) {
	case bool:
		return t, true
	case string:
		if b, err := strconv.ParseBool(t); err == nil {
			return b, true
		}
	}
	return false, false
}
