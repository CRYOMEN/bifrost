package formula

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCompile_EmptyExpression(t *testing.T) {
	cases := []string{"", "   ", "\n\t"}
	for _, expr := range cases {
		_, err := Compile(expr)
		require.Error(t, err, "expected error for expression %q", expr)
		assert.Contains(t, err.Error(), "empty")
	}
}

func TestCompile_ValidArithmetic(t *testing.T) {
	prog, err := Compile("prompt_tokens * 0.0000025 + completion_tokens * 0.00001")
	require.NoError(t, err)
	require.NotNil(t, prog)
}

func TestCompile_ValidConstant(t *testing.T) {
	prog, err := Compile("0.04")
	require.NoError(t, err)
	require.NotNil(t, prog)
}

func TestCompile_ValidIntegerOutput(t *testing.T) {
	// Pure integer arithmetic should still compile — it's numeric, just int.
	prog, err := Compile("5 + 3")
	require.NoError(t, err)
	require.NotNil(t, prog)
}

func TestCompile_ValidWithMathFunctions(t *testing.T) {
	prog, err := Compile("math.max(0.001, prompt_tokens * 0.0000025)")
	require.NoError(t, err)
	require.NotNil(t, prog)

	prog, err = Compile("math.min(10.0, video_seconds * 0.5)")
	require.NoError(t, err)
	require.NotNil(t, prog)
}

func TestCompile_ValidWithTernary(t *testing.T) {
	expr := `service_tier == "priority" ? prompt_tokens * 0.0000050 : prompt_tokens * 0.0000025`
	prog, err := Compile(expr)
	require.NoError(t, err)
	require.NotNil(t, prog)
}

func TestCompile_IntDoubleMixSurfacesHint(t *testing.T) {
	// CEL has no implicit numeric promotion; multiplying an int literal by a
	// double variable (or vice versa) is a compile error. The handler should
	// dress the raw CEL error with a hint that points the admin at the fix.
	_, err := Compile("5 * prompt_tokens")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Hint: CEL does not auto-promote int to double")
	assert.Contains(t, err.Error(), "5.0")
}

func TestCompile_RejectsSyntaxError(t *testing.T) {
	_, err := Compile("prompt_tokens *")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "compile error")
}

func TestCompile_RejectsUnknownVariable(t *testing.T) {
	_, err := Compile("unknown_variable * 2.0")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "compile error")
}

func TestCompile_RejectsBooleanOutput(t *testing.T) {
	_, err := Compile("prompt_tokens > 100.0")
	require.Error(t, err)
	assert.Contains(t, strings.ToLower(err.Error()), "numeric")
}

func TestCompile_RejectsStringOutput(t *testing.T) {
	_, err := Compile(`"hello"`)
	require.Error(t, err)
	assert.Contains(t, strings.ToLower(err.Error()), "numeric")
}

func TestCompile_CacheReusesProgramForSameExpression(t *testing.T) {
	expr := "prompt_tokens * 0.0000025"
	first, err := Compile(expr)
	require.NoError(t, err)

	second, err := Compile(expr)
	require.NoError(t, err)

	// The cache stores cel.Program interfaces; identical expression must yield
	// the same program instance so we don't pay the compile cost twice.
	assert.Same(t, first, second)
}

func TestCompile_CacheKeyIsTrimmed(t *testing.T) {
	a, err := Compile("prompt_tokens * 0.0000025")
	require.NoError(t, err)
	b, err := Compile("  prompt_tokens * 0.0000025  ")
	require.NoError(t, err)
	assert.Same(t, a, b)
}

func TestCompile_DifferentExpressionsHaveDifferentPrograms(t *testing.T) {
	a, err := Compile("prompt_tokens * 0.0000025")
	require.NoError(t, err)
	b, err := Compile("prompt_tokens * 0.0000050")
	require.NoError(t, err)
	assert.NotSame(t, a, b)
}
