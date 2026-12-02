package flate

// AdlerCombineForTest exposes adlerCombine to the external test package.
func AdlerCombineForTest(a, b uint32, lenB int) uint32 { return adlerCombine(a, b, lenB) }
