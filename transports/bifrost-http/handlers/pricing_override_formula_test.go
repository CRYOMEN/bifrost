package handlers

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/maximhq/bifrost/core/schemas"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/valyala/fasthttp"
)

// invokeTestFormula constructs a minimal RequestCtx, calls the handler, and
// returns the parsed JSON response and HTTP status. The handler depends only
// on PostBody and the formula package — no store or governance manager is
// touched, so test fixtures stay tiny.
func invokeTestFormula(t *testing.T, body string) (int, map[string]any) {
	t.Helper()
	h := &GovernanceHandler{}
	ctx := &fasthttp.RequestCtx{}
	ctx.Request.SetBody([]byte(body))

	h.testPricingOverrideFormula(ctx)

	status := ctx.Response.StatusCode()
	var parsed map[string]any
	require.NoError(t, json.Unmarshal(ctx.Response.Body(), &parsed))
	return status, parsed
}

func TestTestPricingOverrideFormula_ValidLinearChat(t *testing.T) {
	body := `{
		"formula": "prompt_tokens * 0.000003 + completion_tokens * 0.000015",
		"request_type": "chat_completion",
		"variables": {
			"prompt_tokens": 1000,
			"completion_tokens": 500
		}
	}`
	status, resp := invokeTestFormula(t, body)
	require.Equal(t, fasthttp.StatusOK, status, "body=%s", resp)

	cost, ok := resp["cost"].(float64)
	require.True(t, ok, "expected numeric cost, got %T", resp["cost"])
	assert.InDelta(t, 0.0105, cost, 1e-9)
}

func TestTestPricingOverrideFormula_VideoPerSecondTiered(t *testing.T) {
	body := `{
		"formula": "resolution == \"1080p\" ? duration_seconds * 0.20 : resolution == \"720p\" ? duration_seconds * 0.15 : duration_seconds * 0.10",
		"request_type": "video_generation",
		"variables": {
			"resolution": "720p",
			"duration_seconds": 5
		}
	}`
	status, resp := invokeTestFormula(t, body)
	require.Equal(t, fasthttp.StatusOK, status, "body=%s", resp)
	assert.InDelta(t, 0.75, resp["cost"].(float64), 1e-9)
}

func TestTestPricingOverrideFormula_RoutingKeyVariablesAvailable(t *testing.T) {
	// model/provider/request_type are populated from top-level fields, not
	// just from the variables map; verify the formula can compare against them.
	body := `{
		"formula": "provider == \"byteplus\" ? 0.10 : 0.20",
		"provider": "byteplus",
		"model": "seedance-2.0",
		"request_type": "video_generation",
		"variables": {}
	}`
	status, resp := invokeTestFormula(t, body)
	require.Equal(t, fasthttp.StatusOK, status, "body=%s", resp)
	assert.Equal(t, 0.10, resp["cost"].(float64))
}

func TestTestPricingOverrideFormula_EmptyFormulaIs400(t *testing.T) {
	status, resp := invokeTestFormula(t, `{"formula": ""}`)
	assert.Equal(t, fasthttp.StatusBadRequest, status)
	assert.Contains(t, strings.ToLower(asString(resp["error"])), "formula is required")
}

func TestTestPricingOverrideFormula_SyntaxErrorIs400(t *testing.T) {
	status, resp := invokeTestFormula(t, `{"formula": "prompt_tokens *"}`)
	assert.Equal(t, fasthttp.StatusBadRequest, status)
	assert.Contains(t, strings.ToLower(asString(resp["error"])), "compile")
}

func TestTestPricingOverrideFormula_UnknownVariableIs400(t *testing.T) {
	status, resp := invokeTestFormula(t, `{"formula": "frobnicator * 2.0"}`)
	assert.Equal(t, fasthttp.StatusBadRequest, status)
	assert.Contains(t, strings.ToLower(asString(resp["error"])), "compile")
}

func TestTestPricingOverrideFormula_NonNumericOutputIs400(t *testing.T) {
	status, resp := invokeTestFormula(t, `{"formula": "prompt_tokens > 0.0"}`)
	assert.Equal(t, fasthttp.StatusBadRequest, status)
	assert.Contains(t, strings.ToLower(asString(resp["error"])), "numeric")
}

func TestTestPricingOverrideFormula_InvalidJSONIs400(t *testing.T) {
	status, _ := invokeTestFormula(t, `{not valid json`)
	assert.Equal(t, fasthttp.StatusBadRequest, status)
}

func TestTestPricingOverrideFormula_VariableTypePromotion(t *testing.T) {
	// JSON numbers decode to float64 by default; verify the handler accepts
	// them without manual coercion.
	body := `{
		"formula": "duration_seconds * 0.2",
		"request_type": "video_generation",
		"variables": {"duration_seconds": 7}
	}`
	status, resp := invokeTestFormula(t, body)
	require.Equal(t, fasthttp.StatusOK, status, "body=%s", resp)
	assert.InDelta(t, 1.4, resp["cost"].(float64), 1e-9)
}

func TestTestPricingOverrideFormula_RequestTypeSurfacedToFormula(t *testing.T) {
	// A formula that branches on request_type must see the canonical string.
	body := `{
		"formula": "request_type == \"video_generation\" ? 1.0 : 0.0",
		"request_type": "` + string(schemas.VideoGenerationRequest) + `"
	}`
	status, resp := invokeTestFormula(t, body)
	require.Equal(t, fasthttp.StatusOK, status, "body=%s", resp)
	assert.Equal(t, 1.0, resp["cost"].(float64))
}

// TestTestPricingOverrideFormula_DivisionByZeroIs400NotEncoderCrash is a
// regression test for a CEL gotcha: 1/0 in CEL doubles produces +Inf rather
// than an error, and the JSON encoder rejects +Inf with "json: unsupported
// value". The handler must guard against non-finite results and surface a
// 400 with a fix hint, never let the encoder fail with a 500.
func TestTestPricingOverrideFormula_DivisionByZeroIs400NotEncoderCrash(t *testing.T) {
	body := `{
		"formula": "1.0 / duration_seconds",
		"request_type": "video_generation",
		"variables": {}
	}`
	status, resp := invokeTestFormula(t, body)
	require.Equal(t, fasthttp.StatusBadRequest, status, "body=%s", resp)
	msg := asString(resp["error"])
	assert.Contains(t, strings.ToLower(msg), "non-finite")
	assert.Contains(t, msg, "math.max")
}

func TestTestPricingOverrideFormula_NaNIs400(t *testing.T) {
	// 0.0 / 0.0 is NaN under IEEE-754 / CEL doubles. Same handling as +Inf.
	body := `{
		"formula": "duration_seconds / duration_seconds",
		"request_type": "video_generation",
		"variables": {"duration_seconds": 0}
	}`
	status, resp := invokeTestFormula(t, body)
	require.Equal(t, fasthttp.StatusBadRequest, status, "body=%s", resp)
	msg := asString(resp["error"])
	assert.Contains(t, strings.ToLower(msg), "non-finite")
}

// TestTestPricingOverrideFormula_FormulaReferencingUndeclaredUserVarsStillEvaluates
// is a regression test for a real bug encountered during UI testing: a
// formula referencing duration_seconds was rejected with "no such attribute"
// when the variables map didn't include it, even though duration_seconds is
// a declared CEL variable. The handler now seeds defaults for every declared
// variable, so a formula can freely reference any documented variable
// regardless of whether the test panel populated it.
func TestTestPricingOverrideFormula_FormulaReferencingUndeclaredUserVarsStillEvaluates(t *testing.T) {
	body := `{
		"formula": "duration_seconds * 0.15 + num_reference_images * 0.05",
		"request_type": "video_generation",
		"variables": {}
	}`
	status, resp := invokeTestFormula(t, body)
	require.Equal(t, fasthttp.StatusOK, status, "body=%s", resp)
	// All defaults zero → cost should be exactly 0, not an error.
	assert.Equal(t, 0.0, resp["cost"].(float64))
}

func TestTestPricingOverrideFormula_PartialVariablesUseDefaultsForRest(t *testing.T) {
	// Only duration_seconds supplied; resolution/generate_audio/etc fall back
	// to their declared defaults. Formula multiplies a constant by an unset
	// variable to assert the default really is 0 (i.e. the result depends on
	// the supplied variable alone).
	body := `{
		"formula": "duration_seconds * 0.15 + num_reference_images * 0.05",
		"request_type": "video_generation",
		"variables": {"duration_seconds": 10}
	}`
	status, resp := invokeTestFormula(t, body)
	require.Equal(t, fasthttp.StatusOK, status, "body=%s", resp)
	assert.InDelta(t, 1.5, resp["cost"].(float64), 1e-9)
}

func TestTestPricingOverrideFormula_BoolDefaultIsFalseNotZero(t *testing.T) {
	// generate_audio defaults to false (not 0); the formula's ternary should
	// take the else branch and return 0.10, not error out on a numeric bool.
	body := `{
		"formula": "generate_audio ? 1.0 : 0.10",
		"request_type": "video_generation",
		"variables": {}
	}`
	status, resp := invokeTestFormula(t, body)
	require.Equal(t, fasthttp.StatusOK, status, "body=%s", resp)
	assert.Equal(t, 0.10, resp["cost"].(float64))
}

// asString extracts the human-readable message from a SendError response
// body. SendError wraps the message in BifrostError → {"error": {"message":
// "..."}}; this helper digs through that shape so tests can assert on text.
func asString(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	if m, ok := v.(map[string]any); ok {
		if s, ok := m["message"].(string); ok {
			return s
		}
	}
	return ""
}
