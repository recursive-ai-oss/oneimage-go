package pdf

import "recursiveai.org/go/onepdf/device"

// This file is the seam for annotations.
//
// The interpreter draws an annotation's appearance through the ordinary calls
// (paths, images, text, groups) between BeginAnnotation(a) and EndAnnotation:
// a gives the subtype, the rectangle (in default user space), the flags and
// whether the appearance was generated. Nothing here changes how the content
// is painted; a device that wants per-annotation behaviour (a group for the
// appearance, a clip to the rectangle) opens and closes it with the helpers of
// device_group.go and the clip stack in device.go.

// BeginAnnotation opens an annotation's appearance.
func (d *pageDevice) BeginAnnotation(a *device.Annotation) {}

// EndAnnotation closes it.
func (d *pageDevice) EndAnnotation() {}
