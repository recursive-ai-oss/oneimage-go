package metafile

import (
	"recursiveai.org/go/oneimage"
)

// EMFFormat returns the oneimage format for EMF files.
func EMFFormat() oneimage.Format {
	return oneimage.Format{Name: "emf", MIMEType: "image/emf", Extensions: []string{".emf"}, Sniff: IsEMF}
}

// WMFFormat returns the oneimage format for WMF files.
func WMFFormat() oneimage.Format {
	return oneimage.Format{Name: "wmf", MIMEType: "image/wmf", Extensions: []string{".wmf"}, Sniff: IsWMF}
}
