// Package layers is the layered-document model: a [Document] holds a tree of
// pixel, group, fill and adjustment layers with opacity, blend modes, masks,
// clipping and Photoshop-style layer styles, and renders them to a
// [oneimage.Pixmap] on demand, tile by tile, so a change recomputes only the
// tiles it touches.
//
// The model knows nothing of any file format. A format package that reads
// layered files (such as oneimage/psd) keeps what it cannot express in a
// layer's [Layer.Extra] slot and writes it back from there.
//
// Pixels are [oneimage.NRGBA8], [oneimage.NRGBA16] or [oneimage.NRGBAF32]
// (straight alpha); colours and geometry are the root package's: [oneimage.Vec2]
// and [oneimage.Matrix3x2] (see the root package documentation for the
// conventions). Cancellation follows the root package: [Document.RenderContext]
// and the other Context forms stop with the context's error.
package layers
