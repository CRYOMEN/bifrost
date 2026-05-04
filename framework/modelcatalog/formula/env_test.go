package formula

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestEnv_AllDeclaredVariablesUsable compiles a formula that references every
// variable declared in the environment. Catches regressions where a variable
// was added to the constants but not registered, or vice versa.
func TestEnv_AllDeclaredVariablesUsable(t *testing.T) {
	doubleVars := []string{
		VarPromptTokens, VarCompletionTokens, VarCachedReadTokens,
		VarCachedWriteTokens, VarTotalTokens, VarNumSearchQueries,
		VarImageCount, VarImageWidth, VarImageHeight,
		VarImageInputTokens, VarImageOutputTokens,
		VarAudioSeconds, VarAudioInputChars, VarAudioInputTokens, VarAudioOutputTokens,
		VarVideoSeconds, VarDurationSeconds,
		VarNumReferenceImages, VarNumReferenceVideos, VarTotalReferenceVideoSeconds,
		VarNumReferenceAudios, VarTotalReferenceAudioSeconds,
		VarPagesProcessed,
	}
	for _, name := range doubleVars {
		expr := name + " * 1.0"
		_, err := Compile(expr)
		require.NoError(t, err, "double variable %s should be declared", name)
	}

	stringVars := []string{
		VarModel, VarProvider, VarRequestType,
		VarServiceTier, VarReasoningEffort, VarImageQuality,
		VarResolution, VarRatio,
	}
	for _, name := range stringVars {
		expr := name + ` == "x" ? 1.0 : 0.0`
		_, err := Compile(expr)
		require.NoError(t, err, "string variable %s should be declared", name)
	}

	boolVars := []string{
		VarGenerateAudio, VarIsAnnotated,
	}
	for _, name := range boolVars {
		expr := name + " ? 1.0 : 0.0"
		_, err := Compile(expr)
		require.NoError(t, err, "bool variable %s should be declared", name)
	}
}
