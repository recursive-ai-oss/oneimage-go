package oneimage

// The option types are sealed interfaces: only this package can make options,
// so a single value can serve several calls. [WithParallelism] and
// [WithLimits] work for decoding, encoding, operations and colour conversion
// alike; each call reads the ones it has a use for and ignores the rest.

type decodeOptFunc func(*decodeConfig)

func (f decodeOptFunc) applyDecode(c *decodeConfig) { f(c) }

type encodeOptFunc func(*encodeConfig)

func (f encodeOptFunc) applyEncode(c *encodeConfig) { f(c) }

type opOptFunc func(*opConfig)

func (f opOptFunc) applyOp(c *opConfig) { f(c) }

// namedOpOption is an operation option that records its name on the config,
// so [Describe] can report the options an operation does not read.
type namedOpOption struct {
	name string
	f    func(*opConfig)
}

func (o namedOpOption) applyOp(c *opConfig) {
	c.setOpts = append(c.setOpts, o.name)
	o.f(c)
}

func opOpt(name string, f func(*opConfig)) OpOption { return namedOpOption{name, f} }

type colorOptFunc func(*colorConfig)

func (f colorOptFunc) applyColor(c *colorConfig) { f(c) }

// CommonOption is an option every kind of call accepts: it is a
// [DecodeOption], an [EncodeOption], an [OpOption] and a [ColorOption] at
// once. [WithParallelism] and [WithLimits] return one.
type CommonOption interface {
	DecodeOption
	EncodeOption
	OpOption
	ColorOption
}

type commonOption struct {
	dec func(*decodeConfig)
	enc func(*encodeConfig)
	op  func(*opConfig)
	col func(*colorConfig)
}

func (o commonOption) applyDecode(c *decodeConfig) {
	if o.dec != nil {
		o.dec(c)
	}
}
func (o commonOption) applyEncode(c *encodeConfig) {
	if o.enc != nil {
		o.enc(c)
	}
}
func (o commonOption) applyOp(c *opConfig) {
	if o.op != nil {
		o.op(c)
	}
}
func (o commonOption) applyColor(c *colorConfig) {
	if o.col != nil {
		o.col(c)
	}
}

// WithParallelism caps the goroutines one call uses at n: 1 keeps the work on
// the calling goroutine, 0 (the default) uses the process-wide setting
// ([SetParallelism], by default runtime.GOMAXPROCS), and a negative value uses
// runtime.GOMAXPROCS whatever [SetParallelism] says. It is accepted by
// [Decode], [Open], [Thumbnail] and the other decoding calls, by [Encode], by
// every operation that can use several goroutines (resize, filters,
// compositing, colour conversion) and by [NewColorTransform]. It changes speed
// only: pixels and encoded bytes are identical for every n. For a
// [ColorTransform] the value is fixed when the transform is built.
func WithParallelism(n int) CommonOption {
	return commonOption{
		dec: func(c *decodeConfig) { c.par = n },
		enc: func(c *encodeConfig) { c.par = n },
		op:  func(c *opConfig) { c.par = n },
		col: func(c *colorConfig) { c.par = n },
	}
}

// WithLimits sets the resource limits of one call; the default is
// [DefaultLimits]. A decode checks sizes against them before allocating, an
// encode checks the image (frame count, size, total pixels, metadata) and
// hands them to a plug-in encoder, and an operation checks the size of the
// images it would create. It is accepted wherever [WithParallelism] is,
// except by colour conversion, which ignores it.
func WithLimits(l Limits) CommonOption {
	return commonOption{
		dec: func(c *decodeConfig) { c.req.Limits, c.limitsSet = l, true },
		enc: func(c *encodeConfig) { c.limits = l },
		op:  func(c *opConfig) { c.limits = l },
	}
}
