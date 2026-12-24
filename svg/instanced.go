package svg

// A document can be far cheaper to write than to draw: one long attribute
// behind many references is read again for each of them. What is read again
// is added up and held to Limits.MaxInstancedContent. An element counts 16,
// and each of its attributes and properties 16 more than its characters, each
// time it is drawn through use, a marker, a pattern, a mask or a clip path,
// each time it is measured for a bounding box through use, and each time a
// gradient, pattern, filter or text path refers to it. Each child counts 1
// besides.

// reread counts one more reading of n: its attributes, and one for each child,
// since finding what to draw passes over ignored children too. The sum is
// checked by cancelled, which every element drawn and the end of the render
// call.
func (r *renderer) reread(n *node) {
	w := 16 + int64(len(n.kids))
	for i := range n.attrs {
		w += int64(len(n.attrs[i].value)) + 16
	}
	r.budget.read.Add(w)
}

// rereadUsed counts n when it is drawn for a reference.
func (r *renderer) rereadUsed(n *node) {
	if r.inUse > 0 {
		r.reread(n)
	}
}
