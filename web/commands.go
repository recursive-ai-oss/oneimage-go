package web

import (
	"errors"
	"fmt"
	"image/color"
	"net/url"
	"strconv"
	"strings"

	"recursiveai.org/go/oneimage"
)

// ErrNoCommands is returned by [Processor.ParseQuery] for a query without any
// recognized command: such a request is not processed.
var ErrNoCommands = errors.New("web: no image commands in the query")

// ErrInvalidCommand matches, with errors.Is, every error that rejects a
// request's commands: an unknown or out-of-range value, two spellings of one
// command that disagree, a name the processor was told to reject, a query
// over the length limit.
var ErrInvalidCommand = errors.New("web: invalid image command")

// CommandError reports a rejected command.
type CommandError struct {
	// Name is the command as the request spelled it, empty for a problem with
	// the query as a whole.
	Name string
	// Reason says what is wrong, in plain words that never echo the value.
	Reason string
}

// Error returns "web: invalid image command", with the command's name when
// there is one, and the reason.
func (e *CommandError) Error() string {
	if e.Name == "" {
		return "web: invalid image command: " + e.Reason
	}
	return "web: invalid image command " + strconv.Quote(e.Name) + ": " + e.Reason
}

// Is makes errors.Is(err, ErrInvalidCommand) true.
func (e *CommandError) Is(target error) bool { return target == ErrInvalidCommand }

func badCommand(name, format string, a ...any) error {
	return &CommandError{Name: name, Reason: fmt.Sprintf(format, a...)}
}

// Commands is a request's processing instructions with every default applied.
// Its String form is the canonical command string: spellings, aliases, case,
// parameter order and unknown parameters have no effect on it, and two
// different Commands never share one. It is the middle part of the cache key.
type Commands struct {
	// Width and Height are the target box; 0 leaves that side free. Both zero
	// keeps the source size.
	Width, Height int
	// Fit says how the image fills a box with both sides set: FitContain,
	// FitCover, FitStretch, FitPad or FitMin.
	Fit oneimage.Fit
	// Anchor places a cover crop's window or a pad's image.
	Anchor oneimage.Anchor
	// HasFocus makes FocusX and FocusY (each 0 to 1) the centre of a cover crop
	// in place of Anchor.
	HasFocus bool
	// FocusX and FocusY are the focus point, each from 0 to 1.
	FocusX, FocusY float64
	// Upscale allows enlarging past the source size.
	Upscale bool
	// Filter is the resampling filter: FilterAuto, FilterNearest, FilterBox,
	// FilterBilinear, FilterCatmullRom, FilterMitchell, FilterLanczos2 or
	// FilterLanczos3.
	Filter oneimage.Filter
	// Background is the padding colour and the colour transparency is
	// flattened onto for formats without alpha; HasBackground says it was set.
	Background color.NRGBA
	// HasBackground reports that Background was set by the request.
	HasBackground bool
	// Format is "jpeg", "png", "webp", "gif" or "bmp"; empty means the source's
	// format when it is allowed, else "png".
	Format string
	// Quality is 1 to 100 for JPEG and WebP; 0 is the encoder's default (75).
	Quality int
	// AutoOrient applies the stored Exif orientation.
	AutoOrient bool
	// KeepMetadata keeps Exif, XMP and IPTC; the ICC profile always stays.
	KeepMetadata bool
}

var webFitNames = [...]string{oneimage.FitContain: "Contain", oneimage.FitCover: "Cover", oneimage.FitStretch: "Stretch",
	oneimage.FitPad: "Pad", oneimage.FitBoxPad: "BoxPad", oneimage.FitMin: "Min"}

var webAnchorNames = [...]string{oneimage.AnchorCenter: "Center", oneimage.AnchorTopLeft: "TopLeft", oneimage.AnchorTop: "Top",
	oneimage.AnchorTopRight: "TopRight", oneimage.AnchorLeft: "Left", oneimage.AnchorRight: "Right",
	oneimage.AnchorBottomLeft: "BottomLeft", oneimage.AnchorBottom: "Bottom", oneimage.AnchorBottomRight: "BottomRight",
	oneimage.AnchorSmart: "Smart"}

var webFilterNames = map[oneimage.Filter]string{oneimage.FilterAuto: "Auto", oneimage.FilterNearest: "Nearest",
	oneimage.FilterBox: "Box", oneimage.FilterBilinear: "Bilinear", oneimage.FilterCatmullRom: "CatmullRom",
	oneimage.FilterMitchell: "Mitchell", oneimage.FilterLanczos2: "Lanczos2", oneimage.FilterLanczos3: "Lanczos3"}

// String returns the canonical command string, for example
// "v1;w=400;fit=Contain;anchor=Center;filter=Auto;up=0;fmt=webp;q=80;orient=1;meta=0".
// A format left to the source reads "fmt=src".
func (c Commands) String() string {
	var b strings.Builder
	b.WriteString("v1")
	if c.Width > 0 {
		b.WriteString(";w=" + strconv.Itoa(c.Width))
	}
	if c.Height > 0 {
		b.WriteString(";h=" + strconv.Itoa(c.Height))
	}
	b.WriteString(";fit=" + webFitNames[c.Fit])
	if c.HasFocus {
		b.WriteString(";focus=" + webFocus(c.FocusX, c.FocusY))
	} else {
		b.WriteString(";anchor=" + webAnchorNames[c.Anchor])
	}
	b.WriteString(";filter=" + webFilterNames[c.Filter])
	b.WriteString(";up=" + webBit(c.Upscale))
	if c.HasBackground {
		b.WriteString(";bg=" + webHexColor(c.Background))
	}
	f := c.Format
	if f == "" {
		f = "src"
	}
	b.WriteString(";fmt=" + f)
	b.WriteString(";q=" + strconv.Itoa(c.Quality))
	b.WriteString(";orient=" + webBit(c.AutoOrient))
	b.WriteString(";meta=" + webBit(c.KeepMetadata))
	return b.String()
}

func webBit(v bool) string {
	if v {
		return "1"
	}
	return "0"
}

func webFocus(x, y float64) string {
	return strconv.FormatFloat(x, 'g', -1, 64) + "," + strconv.FormatFloat(y, 'g', -1, 64)
}

func webHexColor(c color.NRGBA) string {
	const hexd = "0123456789abcdef"
	b := [8]byte{}
	for i, v := range [4]uint8{c.R, c.G, c.B, c.A} {
		b[2*i], b[2*i+1] = hexd[v>>4], hexd[v&15]
	}
	return string(b[:])
}

// The command names of the URL language, by canonical name.
const (
	cmdWidth   = "width"
	cmdHeight  = "height"
	cmdFit     = "fit"
	cmdAnchor  = "anchor"
	cmdFocus   = "focus"
	cmdUpscale = "upscale"
	cmdFilter  = "filter"
	cmdBg      = "bg"
	cmdFormat  = "format"
	cmdQuality = "quality"
	cmdOrient  = "orient"
	cmdPreset  = "preset"
)

// webNames maps every accepted spelling (lower case) to its command. The
// spellings of other image middleware are included; rmode is handled apart because it sets
// two commands, and compand is accepted and ignored.
var webNames = map[string]string{
	"width": cmdWidth, "w": cmdWidth, "height": cmdHeight, "h": cmdHeight,
	"fit": cmdFit, "rmode": "rmode", "anchor": cmdAnchor, "ranchor": cmdAnchor,
	"focus": cmdFocus, "xy": cmdFocus, "upscale": cmdUpscale,
	"filter": cmdFilter, "rsampler": cmdFilter,
	"bg": cmdBg, "bgcolor": cmdBg, "color": cmdBg,
	"format": cmdFormat, "fm": cmdFormat, "quality": cmdQuality, "q": cmdQuality,
	"orient": cmdOrient, "autoorient": cmdOrient, "preset": cmdPreset, "compand": "compand",
}

// queryPair is one parameter of a query: its lower-case name and decoded value.
type queryPair struct{ name, value string }

// scanQuery splits a raw query into decoded pairs. A malformed escape is an
// error, as is a query with more than limit parameters.
func scanQuery(raw string, limit int) ([]queryPair, error) {
	var out []queryPair
	for len(raw) > 0 {
		seg := raw
		if i := strings.IndexByte(raw, '&'); i >= 0 {
			seg, raw = raw[:i], raw[i+1:]
		} else {
			raw = ""
		}
		if seg == "" {
			continue
		}
		if len(out) >= limit {
			return nil, badCommand("", "too many parameters")
		}
		k, v, _ := strings.Cut(seg, "=")
		kk, err1 := url.QueryUnescape(k)
		vv, err2 := url.QueryUnescape(v)
		if err1 != nil || err2 != nil {
			return nil, badCommand("", "malformed escape")
		}
		out = append(out, queryPair{webFold(kk), vv})
	}
	return out, nil
}

// cmdSet is a set of commands in normalised text form. Normal forms make two
// spellings of one value compare equal.
type cmdSet map[string]string

func (s cmdSet) put(spelled, name, norm string) error {
	if old, ok := s[name]; ok && old != norm {
		return badCommand(spelled, "conflicts with another spelling of the same command")
	}
	s[name] = norm
	return nil
}

// parseSet reads the pairs into a command set. preset is the value of the
// preset parameter, if any. Unknown names are returned for the caller's
// policy.
func (p *Processor) parseSet(pairs []queryPair, inPreset bool) (set cmdSet, preset string, unknown []string, err error) {
	set = cmdSet{}
	hasPreset := false
	for _, kv := range pairs {
		name, ok := webNames[kv.name]
		if !ok {
			if kv.name != "hmac" {
				unknown = append(unknown, kv.name)
			}
			continue
		}
		v := kv.value
		switch name {
		case "compand":
		case cmdPreset:
			if inPreset {
				return nil, "", nil, badCommand(kv.name, "a preset cannot name a preset")
			}
			if hasPreset && preset != v {
				return nil, "", nil, badCommand(kv.name, "two different presets")
			}
			hasPreset, preset = true, v
		case "rmode":
			err = p.parseRmode(set, kv.name, v)
		case cmdWidth, cmdHeight:
			var n int
			if n, err = webInt(v, 1, p.maxDim(name)); err != nil {
				err = badCommand(kv.name, "must be a whole number from 1 to %d", p.maxDim(name))
			} else {
				err = set.put(kv.name, name, strconv.Itoa(n))
			}
		case cmdFit:
			var f string
			if f, err = webParseFit(v); err == nil {
				err = set.put(kv.name, name, f)
			} else {
				err = badCommand(kv.name, "unknown fit")
			}
		case cmdAnchor:
			var a string
			if a, err = webParseAnchor(v); err == nil {
				err = set.put(kv.name, name, a)
			} else {
				err = badCommand(kv.name, "unknown anchor")
			}
		case cmdFocus:
			var f string
			if f, err = webParseFocus(v); err == nil {
				err = set.put(kv.name, name, f)
			} else {
				err = badCommand(kv.name, "must be x,y with each from 0 to 1")
			}
		case cmdUpscale, cmdOrient:
			switch webFold(v) {
			case "1", "true":
				err = set.put(kv.name, name, "1")
			case "0", "false":
				err = set.put(kv.name, name, "0")
			default:
				err = badCommand(kv.name, "must be 1, 0, true or false")
			}
		case cmdFilter:
			var f string
			if f, err = webParseFilter(v); err == nil {
				err = set.put(kv.name, name, f)
			} else {
				err = badCommand(kv.name, "unknown or unsupported filter")
			}
		case cmdBg:
			var c color.NRGBA
			if c, err = webParseColor(v); err == nil {
				err = set.put(kv.name, name, webHexColor(c))
			} else {
				err = badCommand(kv.name, "not a colour")
			}
		case cmdFormat:
			var f string
			if f, err = webParseFormat(v); err == nil && !p.allowed[f] {
				err = errors.New("format not allowed")
			}
			if err == nil {
				err = set.put(kv.name, name, f)
			} else if !errors.Is(err, ErrInvalidCommand) {
				err = badCommand(kv.name, "unknown or disallowed format")
			}
		case cmdQuality:
			var n int
			if n, err = webInt(v, 1, 100); err != nil {
				err = badCommand(kv.name, "must be a whole number from 1 to 100")
			} else {
				err = set.put(kv.name, name, strconv.Itoa(n))
			}
		}
		if err != nil {
			return nil, "", nil, err
		}
	}
	return set, preset, unknown, nil
}

func (p *Processor) maxDim(name string) int {
	if name == cmdWidth {
		return p.maxWidth
	}
	return p.maxHeight
}

// parseRmode maps the resize modes of other image middleware onto fit and upscale. Its
// "manual" mode has no equivalent and is rejected.
func (p *Processor) parseRmode(set cmdSet, spelled, v string) error {
	var fit, up string
	switch webFold(v) {
	case "crop":
		fit, up = "Cover", "1"
	case "pad":
		fit = "Pad"
	case "boxpad":
		fit, up = "Pad", "0"
	case "max":
		fit, up = "Contain", "0"
	case "min":
		fit, up = "Min", "0"
	case "stretch":
		fit, up = "Stretch", "0"
	default:
		return badCommand(spelled, "unknown or unsupported resize mode")
	}
	if err := set.put(spelled, cmdFit, fit); err != nil {
		return err
	}
	if up != "" {
		return set.put(spelled, cmdUpscale, up)
	}
	return nil
}

func webInt(s string, lo, hi int) (int, error) {
	if s == "" || len(s) > 9 {
		return 0, errors.New("bad number")
	}
	n := 0
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, errors.New("bad number")
		}
		n = n*10 + int(s[i]-'0')
	}
	if n < lo || n > hi {
		return 0, errors.New("out of range")
	}
	return n, nil
}

func webParseFit(s string) (string, error) {
	switch webFold(s) {
	case "contain":
		return "Contain", nil
	case "cover", "crop":
		return "Cover", nil
	case "stretch":
		return "Stretch", nil
	case "pad":
		return "Pad", nil
	}
	return "", errors.New("unknown fit")
}

func webParseAnchor(s string) (string, error) {
	s = webFold(s)
	s = strings.NewReplacer("-", "", "_", "").Replace(s)
	for i, n := range webAnchorNames {
		if webFold(n) == s {
			return webAnchorNames[i], nil
		}
	}
	return "", errors.New("unknown anchor")
}

func webParseFocus(s string) (string, error) {
	xs, ys, ok := strings.Cut(s, ",")
	if !ok {
		return "", errors.New("bad focus")
	}
	x, err1 := strconv.ParseFloat(strings.TrimSpace(xs), 64)
	y, err2 := strconv.ParseFloat(strings.TrimSpace(ys), 64)
	if err1 != nil || err2 != nil || !(x >= 0 && x <= 1) || !(y >= 0 && y <= 1) {
		return "", errors.New("bad focus")
	}
	return webFocus(x, y), nil
}

func webParseFilter(s string) (string, error) {
	switch webFold(s) {
	case "auto":
		return "Auto", nil
	case "nearest":
		return "Nearest", nil
	case "box":
		return "Box", nil
	case "bilinear", "triangle":
		return "Bilinear", nil
	case "catmullrom", "bicubic":
		return "CatmullRom", nil
	case "mitchell":
		return "Mitchell", nil
	case "lanczos2":
		return "Lanczos2", nil
	case "lanczos3":
		return "Lanczos3", nil
	}
	return "", errors.New("unknown filter")
}

func webParseFormat(s string) (string, error) {
	switch webFold(s) {
	case "jpeg", "jpg":
		return "jpeg", nil
	case "png":
		return "png", nil
	case "webp":
		return "webp", nil
	case "gif":
		return "gif", nil
	case "bmp":
		return "bmp", nil
	}
	return "", errors.New("unknown format")
}

var webColorNames = map[string]color.NRGBA{
	"white": {255, 255, 255, 255}, "black": {0, 0, 0, 255}, "transparent": {0, 0, 0, 0},
	"red": {255, 0, 0, 255}, "green": {0, 128, 0, 255}, "blue": {0, 0, 255, 255},
	"yellow": {255, 255, 0, 255}, "gray": {128, 128, 128, 255}, "grey": {128, 128, 128, 255},
}

// webParseColor reads rgb, rgba, rrggbb or rrggbbaa hex (with or without a
// leading #), "r,g,b[,a]" numbers from 0 to 255, or a colour name.
func webParseColor(s string) (color.NRGBA, error) {
	s = strings.TrimSpace(s)
	if strings.Contains(s, ",") {
		parts := strings.Split(s, ",")
		if len(parts) != 3 && len(parts) != 4 {
			return color.NRGBA{}, errors.New("bad colour")
		}
		c := [4]uint8{0, 0, 0, 255}
		for i, p := range parts {
			n, err := webInt(strings.TrimSpace(p), 0, 255)
			if err != nil {
				return color.NRGBA{}, err
			}
			c[i] = uint8(n)
		}
		return color.NRGBA{c[0], c[1], c[2], c[3]}, nil
	}
	if c, ok := webColorNames[webFold(s)]; ok {
		return c, nil
	}
	s = strings.TrimPrefix(s, "#")
	switch len(s) {
	case 3, 4, 6, 8:
	default:
		return color.NRGBA{}, errors.New("bad colour")
	}
	var v [8]uint8
	n := 0
	for i := 0; i < len(s); i++ {
		d, ok := webHexDigit(s[i])
		if !ok {
			return color.NRGBA{}, errors.New("bad colour")
		}
		v[n] = d
		n++
	}
	c := [4]uint8{0, 0, 0, 255}
	if len(s) <= 4 {
		for i := 0; i < len(s); i++ {
			c[i] = v[i]<<4 | v[i]
		}
	} else {
		for i := 0; i < len(s)/2; i++ {
			c[i] = v[2*i]<<4 | v[2*i+1]
		}
	}
	return color.NRGBA{c[0], c[1], c[2], c[3]}, nil
}

func webHexDigit(c byte) (uint8, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	}
	return 0, false
}

// build turns a command set into Commands with the processor's defaults.
func (p *Processor) build(set cmdSet) (Commands, error) {
	c := Commands{
		Fit: p.defaultFit, Upscale: p.upscale, AutoOrient: p.autoOrient, KeepMetadata: p.keepMetadata,
		Filter: oneimage.FilterAuto,
	}
	for name, v := range set {
		switch name {
		case cmdWidth:
			c.Width, _ = strconv.Atoi(v)
		case cmdHeight:
			c.Height, _ = strconv.Atoi(v)
		case cmdFit:
			c.Fit = webFitFromName(v)
		case cmdAnchor:
			a, _ := webParseAnchor(v)
			for i, n := range webAnchorNames {
				if n == a {
					c.Anchor = oneimage.Anchor(i)
				}
			}
		case cmdFocus:
			xs, ys, _ := strings.Cut(v, ",")
			c.FocusX, _ = strconv.ParseFloat(xs, 64)
			c.FocusY, _ = strconv.ParseFloat(ys, 64)
			c.HasFocus = true
		case cmdUpscale:
			c.Upscale = v == "1"
		case cmdOrient:
			c.AutoOrient = v == "1"
		case cmdFilter:
			for f, n := range webFilterNames {
				if n == v {
					c.Filter = f
				}
			}
		case cmdBg:
			c.Background, _ = webParseColor(v)
			c.HasBackground = true
		case cmdFormat:
			c.Format = v
		case cmdQuality:
			c.Quality, _ = strconv.Atoi(v)
		}
	}
	if c.HasFocus && !(c.Fit == oneimage.FitCover && c.Width > 0 && c.Height > 0) {
		// A focal point only steers a cover crop to a full box.
		c.HasFocus = false
	}
	return c, nil
}

func webFitFromName(n string) oneimage.Fit {
	for i, s := range webFitNames {
		if s == n {
			return oneimage.Fit(i)
		}
	}
	return oneimage.FitContain
}
