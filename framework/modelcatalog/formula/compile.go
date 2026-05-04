package formula

import (
	"fmt"
	"hash/fnv"
	"strings"
	"sync"

	"github.com/google/cel-go/cel"
)

// programCache stores compiled CEL programs keyed by FNV-64 hash of the source
// expression. Because the cache is keyed by expression text rather than override
// ID, identical formulas authored on different overrides share a single compiled
// program. Entries are never evicted; formulas are short-lived in admin reality
// (UI edits) and the program objects are small.
var programCache sync.Map // key: uint64 → cel.Program

// Compile compiles a pricing formula expression into an executable CEL program.
// The compiled program is cached by FNV-64 hash of the trimmed expression so
// that repeated calls for the same formula return the cached result without
// recompiling. Returns an error if the expression is empty, fails to parse,
// type-checks to a non-numeric output, or otherwise cannot produce a program.
func Compile(expr string) (cel.Program, error) {
	trimmed := strings.TrimSpace(expr)
	if trimmed == "" {
		return nil, fmt.Errorf("formula expression is empty")
	}

	key := hashExpr(trimmed)
	if cached, ok := programCache.Load(key); ok {
		return cached.(cel.Program), nil
	}

	celEnv, err := env()
	if err != nil {
		return nil, fmt.Errorf("formula environment init failed: %w", err)
	}

	ast, issues := celEnv.Compile(trimmed)
	if issues != nil && issues.Err() != nil {
		return nil, fmt.Errorf("formula compile error: %w%s", issues.Err(), compileHint(issues.Err().Error()))
	}

	out := ast.OutputType()
	if !out.IsAssignableType(cel.DoubleType) && !out.IsAssignableType(cel.IntType) {
		return nil, fmt.Errorf("formula must evaluate to a numeric value (double or int), got %s", out)
	}

	program, err := celEnv.Program(ast)
	if err != nil {
		return nil, fmt.Errorf("formula program construction failed: %w", err)
	}

	// LoadOrStore is safe under concurrent compiles of the same expression: the
	// first writer wins, later writers' programs are discarded with no harm.
	actual, _ := programCache.LoadOrStore(key, program)
	return actual.(cel.Program), nil
}

// hashExpr returns the FNV-64a hash of the expression text. FNV is sufficient
// for an in-process cache keyed by short admin-authored strings.
func hashExpr(expr string) uint64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(expr))
	return h.Sum64()
}

// compileHint inspects a CEL error message and returns a human-readable
// suffix explaining how to fix common gotchas. CEL's native error text is
// technically accurate but assumes the reader knows the language; for admins
// authoring formulas in a UI, the most common trip-up is mixing int and
// double literals (CEL has no implicit numeric promotion), so we surface a
// targeted hint when the typical "no matching overload" pattern appears.
func compileHint(msg string) string {
	if strings.Contains(msg, "no matching overload") &&
		strings.Contains(msg, "int") && strings.Contains(msg, "double") {
		return "\nHint: CEL does not auto-promote int to double. Write decimal literals as `5.0`, not `5`, when mixing with double variables (e.g. prompt_tokens, duration_seconds)."
	}
	return ""
}
