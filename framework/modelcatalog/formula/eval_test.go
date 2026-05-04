package formula

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// evalExpr is a test helper that compiles and evaluates an expression in one step.
func evalExpr(t *testing.T, expr string, vars map[string]any) (float64, error) {
	t.Helper()
	prog, err := Compile(expr)
	if err != nil {
		return 0, err
	}
	return Eval(prog, vars)
}

func TestEval_NilProgram(t *testing.T) {
	_, err := Eval(nil, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "nil")
}

func TestEval_LinearChatFormula(t *testing.T) {
	cost, err := evalExpr(t,
		"prompt_tokens * 0.0000025 + completion_tokens * 0.00001",
		map[string]any{
			VarPromptTokens:     1000.0,
			VarCompletionTokens: 500.0,
		},
	)
	require.NoError(t, err)
	// 1000 * 2.5e-6 = 0.0025; 500 * 1e-5 = 0.005; sum = 0.0075
	assert.InDelta(t, 0.0075, cost, 1e-12)
}

func TestEval_ConstantFormula(t *testing.T) {
	cost, err := evalExpr(t, "0.04", map[string]any{})
	require.NoError(t, err)
	assert.Equal(t, 0.04, cost)
}

func TestEval_TernaryByServiceTier(t *testing.T) {
	expr := `service_tier == "priority" ? prompt_tokens * 0.000005 : prompt_tokens * 0.0000025`

	priority, err := evalExpr(t, expr, map[string]any{
		VarServiceTier:  "priority",
		VarPromptTokens: 1000.0,
	})
	require.NoError(t, err)
	assert.InDelta(t, 0.005, priority, 1e-12)

	standard, err := evalExpr(t, expr, map[string]any{
		VarServiceTier:  "default",
		VarPromptTokens: 1000.0,
	})
	require.NoError(t, err)
	assert.InDelta(t, 0.0025, standard, 1e-12)
}

func TestEval_VideoPerSecondFormula(t *testing.T) {
	// Seedance-style: rate per second varies by resolution.
	expr := `resolution == "1080p" ? duration_seconds * 0.20 :
		resolution == "720p"  ? duration_seconds * 0.15 :
		duration_seconds * 0.10`

	cases := []struct {
		resolution string
		duration   float64
		want       float64
	}{
		{"480p", 5.0, 0.50},
		{"720p", 5.0, 0.75},
		{"1080p", 5.0, 1.00},
		{"480p", 15.0, 1.50},
	}
	for _, c := range cases {
		got, err := evalExpr(t, expr, map[string]any{
			VarResolution:      c.resolution,
			VarDurationSeconds: c.duration,
		})
		require.NoError(t, err, "resolution=%s duration=%f", c.resolution, c.duration)
		assert.InDelta(t, c.want, got, 1e-12, "resolution=%s duration=%f", c.resolution, c.duration)
	}
}

func TestEval_ImagePerMegapixelFormula(t *testing.T) {
	// FLUX-style: linear cost per megapixel.
	expr := "(image_width * image_height / 1000000.0) * 0.005"
	cost, err := evalExpr(t, expr, map[string]any{
		VarImageWidth:  1024.0,
		VarImageHeight: 1024.0,
	})
	require.NoError(t, err)
	// 1024*1024 / 1e6 = 1.048576; * 0.005 ≈ 0.00524288
	assert.InDelta(t, 0.00524288, cost, 1e-9)
}

func TestEval_MathMaxEnforcesMinimumCharge(t *testing.T) {
	expr := "math.max(0.001, prompt_tokens * 0.0000025)"

	tiny, err := evalExpr(t, expr, map[string]any{
		VarPromptTokens: 100.0, // 100 * 2.5e-6 = 2.5e-4 < 0.001
	})
	require.NoError(t, err)
	assert.Equal(t, 0.001, tiny)

	large, err := evalExpr(t, expr, map[string]any{
		VarPromptTokens: 1000000.0, // 2.5 > 0.001
	})
	require.NoError(t, err)
	assert.InDelta(t, 2.5, large, 1e-9)
}

func TestEval_MathMin(t *testing.T) {
	cost, err := evalExpr(t, "math.min(10.0, video_seconds * 1.5)", map[string]any{
		VarVideoSeconds: 4.0,
	})
	require.NoError(t, err)
	assert.Equal(t, 6.0, cost)

	cost, err = evalExpr(t, "math.min(10.0, video_seconds * 1.5)", map[string]any{
		VarVideoSeconds: 100.0,
	})
	require.NoError(t, err)
	assert.Equal(t, 10.0, cost)
}

func TestEval_BooleanGenerateAudioBranch(t *testing.T) {
	expr := "generate_audio ? duration_seconds * 0.20 : duration_seconds * 0.15"

	withAudio, err := evalExpr(t, expr, map[string]any{
		VarGenerateAudio:   true,
		VarDurationSeconds: 5.0,
	})
	require.NoError(t, err)
	assert.InDelta(t, 1.0, withAudio, 1e-12)

	silent, err := evalExpr(t, expr, map[string]any{
		VarGenerateAudio:   false,
		VarDurationSeconds: 5.0,
	})
	require.NoError(t, err)
	assert.InDelta(t, 0.75, silent, 1e-12)
}

func TestEval_IntegerLiteralResult(t *testing.T) {
	// "5 + 3" returns int per CEL; refValToFloat64 must accept it.
	cost, err := evalExpr(t, "5 + 3", map[string]any{})
	require.NoError(t, err)
	assert.Equal(t, 8.0, cost)
}

func TestEval_DivisionByZeroReturnsInfinity(t *testing.T) {
	// CEL double-division by zero yields +/-Inf, not an error. We accept this
	// as caller's responsibility — formulas should guard against it explicitly.
	cost, err := evalExpr(t, "1.0 / prompt_tokens", map[string]any{
		VarPromptTokens: 0.0,
	})
	require.NoError(t, err)
	assert.True(t, math.IsInf(cost, 1))
}

func TestEval_MissingVariableTreatedAsZero(t *testing.T) {
	// CEL needs all referenced variables present; absence is an error. Verify
	// the contract so callers know to always populate the full vars map.
	_, err := evalExpr(t, "prompt_tokens * 0.0000025", map[string]any{})
	require.Error(t, err)
}
