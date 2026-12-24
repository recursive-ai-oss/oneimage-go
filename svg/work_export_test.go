package svg

// SetFreePaint sets what any picture may paint and returns a function that
// puts the old value back.
func SetFreePaint(v int64) func() {
	old := freePaint
	freePaint = v
	return func() { freePaint = old }
}
