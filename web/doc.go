// Package web serves resized, converted and recompressed images over HTTP,
// driven by commands in the URL's query string, and caches the results. It is
// a net/http middleware built on oneimage: a thumbnail of a 24 MP JPEG is
// decoded at reduced size, not in full.
//
//	p, err := web.New(
//		web.WithProvider(web.FSProvider(os.DirFS("/srv/photos"), "/photos")),
//		web.WithCache(cache),
//	)
//	http.Handle("/", p.Handler(http.FileServer(http.Dir("/srv/static"))))
//
// Now /photos/cat.jpg?width=400 is 400 pixels wide, /photos/cat.jpg?w=300&h=300&fit=cover
// is a 300 by 300 crop, and /photos/cat.jpg?width=800&format=webp&q=80 is WebP.
// A request without commands, for another method, for a path without an image
// extension or without a source goes to the next handler untouched. The
// package never fetches anything: sources come from the [Provider]s the caller
// supplies, and it makes no outbound requests.
//
// # Commands
//
// Names are matched ignoring ASCII case; a command may be spelled once, or
// twice with the same value.
//
//	width, w, height, h   1 to the size limit; the other side follows the aspect ratio
//	fit                   contain (default), cover (crop), stretch, pad
//	anchor, ranchor       center, top, bottom, left, right, topleft, topright,
//	                      bottomleft, bottomright, smart
//	focus, xy             x,y each 0 to 1: the centre of a cover crop (replaces anchor)
//	upscale               1/0/true/false; allow enlarging (default off)
//	filter, rsampler      auto (default), nearest, box, bilinear (triangle),
//	                      catmullrom (bicubic), mitchell, lanczos2, lanczos3
//	bg, bgcolor, color    padding colour, and what transparency is flattened onto
//	                      for formats without alpha: rgb, rgba, rrggbb, rrggbbaa
//	                      hex (send # as %23), r,g,b[,a] numbers, or white, black,
//	                      transparent, red, green, blue, yellow, gray
//	format, fm            jpeg (jpg), png, webp, gif, bmp; default the source's
//	                      format when allowed, else PNG
//	quality, q            1 to 100 for JPEG and WebP
//	orient, autoorient    1 or 0; apply the Exif orientation (default 1)
//	preset                a name from [WithPresets]; explicit commands override it
//
// The spellings used by other image middleware are accepted alongside: rmode crop, pad,
// boxpad, max, min and stretch map onto fit and upscale; rsampler, ranchor,
// xy, color, bgcolor and autoorient are aliases; compand is accepted and
// ignored. rmode=manual and the filters welch, hermite, spline, robidoux,
// lanczos5 and lanczos8 are not available and are answered 400. An invalid
// value is a 400, never clamped. Unknown parameters are ignored and take no
// part in the cache key unless [WithRejectUnknown] is set.
//
// # Defaults that protect a public endpoint
//
// Requested and resulting sizes are at most 4096 by 4096 and 16,777,216
// pixels; sources at most 64 MiB (413) and within the decoding limits (413); a
// query at most 1024 bytes; at most as many images are processed at once as
// there are processors. Exif, XMP and IPTC are removed from results (they can
// hold GPS positions) and colour spaces other than sRGB are converted. Error
// answers are fixed short texts that never echo input. Without a signing key
// or [WithPresetsOnly], every valid combination of commands makes a cache
// entry, so use one of them on a public site.
//
// # Signed URLs
//
// With [WithSigner], every request that carries commands needs an hmac
// parameter, else it is answered 403. The token is the lower-case hex HMAC
// (SHA-256, SHA-384 or SHA-512) of the decoded path, a question mark and the
// raw query without the hmac parameter, exactly as sent, so any change of path
// or query, including parameter order, invalidates it. There is no expiry;
// rotate the key to revoke. [Signer.Sign] makes signed URLs.
//
// # Caching
//
// The cache key is the request path, a newline and the canonical command
// string ([Commands.String]), plus the salt if one is set; its SHA-256 names
// the entry. Aliases, order, case and unknown parameters do not make separate
// entries. [DiskCache] keeps "ab/cd/abcd….img" and a ".meta" record beside it
// holding the full hash and the source's modification time and size; a changed
// source reprocesses. Responses carry an ETag derived from the key and the
// source version, Last-Modified, Cache-Control and X-Content-Type-Options;
// If-None-Match (weak comparison, "*") and If-Modified-Since are answered 304
// without reading the cache. Identical concurrent requests are processed once;
// a client that goes away does not cancel the work.
//
// # Status codes
//
// 200 and 304 serve; 400 is an invalid, conflicting, unknown (when rejecting)
// or over-limit command, a long query, or a result over the size limits; 403 a
// missing or wrong signature; 413 a source over the byte or decoding limits;
// 415 a source that is not a readable image; 422 an image that could not be
// processed; 502 a provider that failed.
package web
