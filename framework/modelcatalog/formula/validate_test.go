package formula

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidate_AcceptsValidFormulas(t *testing.T) {
	valid := []string{
		"0.04",
		"prompt_tokens * 0.0000025 + completion_tokens * 0.00001",
		`service_tier == "priority" ? 0.10 : 0.05`,
		"math.max(0.001, prompt_tokens * 0.0000025)",
		"(image_width * image_height / 1000000.0) * 0.005",
		`resolution == "1080p" ? duration_seconds * 0.20 : duration_seconds * 0.10`,
		"generate_audio ? duration_seconds * 0.2 : duration_seconds * 0.15",
		"5 + 3",
	}
	for _, expr := range valid {
		err := Validate(expr)
		assert.NoError(t, err, "expected %q to validate", expr)
	}
}

func TestValidate_RejectsInvalidFormulas(t *testing.T) {
	cases := map[string]string{
		"empty":           "",
		"whitespace_only": "   ",
		"syntax_error":    "prompt_tokens *",
		"unknown_var":     "frobnicator * 2.0",
		"boolean_output":  "prompt_tokens > 0.0",
		"string_output":   `"not a number"`,
	}
	for name, expr := range cases {
		t.Run(name, func(t *testing.T) {
			err := Validate(expr)
			require.Error(t, err, "expected %q to fail validation", expr)
		})
	}
}
