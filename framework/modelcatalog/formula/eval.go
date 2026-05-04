package formula

import (
	"fmt"

	"github.com/google/cel-go/cel"
	"github.com/google/cel-go/common/types"
	"github.com/google/cel-go/common/types/ref"
)

// Eval evaluates a compiled formula program against the provided variable map
// and returns the resulting cost as a float64. Missing variables are treated
// as their zero value by the underlying CEL runtime when the variable name
// matches the environment declarations. Returns an error if the program is
// nil, evaluation fails, or the result cannot be converted to float64.
func Eval(program cel.Program, vars map[string]any) (float64, error) {
	if program == nil {
		return 0, fmt.Errorf("formula program is nil")
	}

	out, _, err := program.Eval(vars)
	if err != nil {
		return 0, fmt.Errorf("formula evaluation error: %w", err)
	}

	return refValToFloat64(out)
}

// refValToFloat64 converts a CEL result value to float64. Both double and int
// outputs are accepted because numeric expressions can legally type-check to
// either depending on the literal types used by the formula author.
func refValToFloat64(v ref.Val) (float64, error) {
	switch t := v.(type) {
	case types.Double:
		return float64(t), nil
	case types.Int:
		return float64(t), nil
	}
	return 0, fmt.Errorf("formula returned non-numeric value of type %T", v.Value())
}
