package formula

// Validate compiles the expression and returns an error if it is malformed or
// does not type-check to a numeric output. It is intended for admin-write paths
// (API handlers, UI live-preview) so that bad formulas are rejected before
// being persisted. The compiled program is cached as a side effect, so a
// subsequent runtime Compile call for the same expression is a cache hit.
func Validate(expr string) error {
	_, err := Compile(expr)
	return err
}
