package oneimage

// ReadExif parses the common tags of m.Exif (see [ParseExif]). An image
// without an Exif block returns a [*FormatError].
func (m Metadata) ReadExif() (ExifFields, error) {
	if len(m.Exif) == 0 {
		return ExifFields{}, &FormatError{Format: "exif", Msg: "no Exif block"}
	}
	return ParseExif(m.Exif)
}

// ColorProfile parses the embedded ICC profile. ok is false when there is none
// or it cannot be read.
func (m Metadata) ColorProfile() (p *Profile, ok bool) {
	if len(m.ICC) == 0 {
		return nil, false
	}
	p, err := ParseProfile(m.ICC)
	return p, err == nil
}
