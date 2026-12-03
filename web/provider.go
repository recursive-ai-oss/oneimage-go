package web

import (
	"context"
	"io"
	"io/fs"
	"strings"
	"time"
)

// notFoundError is [ErrNotFound]: it also matches [fs.ErrNotExist].
type notFoundError struct{}

func (notFoundError) Error() string        { return "web: source not found" }
func (notFoundError) Is(target error) bool { return target == fs.ErrNotExist }

// ErrNotFound is what a [Provider] returns when it has no source for a path.
// errors.Is(ErrNotFound, fs.ErrNotExist) holds, so a provider may return
// either, and an error from the file system works as a miss.
var ErrNotFound error = notFoundError{}

// Source is one image a [Provider] found: its version and a way to read it.
type Source struct {
	// ModTime and Size are the source's version. A request is answered from
	// the cache only while both are unchanged, so they must change when the
	// content does. Size -1 means unknown (it is then measured on reading).
	ModTime time.Time
	// Size is the length in bytes, or -1 when unknown.
	Size int64
	// Open returns the source's bytes. The processor reads at most
	// MaxSourceBytes+1 of them and closes the reader.
	Open func(ctx context.Context) (io.ReadCloser, error)
}

// Provider finds the source image for a URL path (decoded, starting with "/").
// Providers are asked in the order they were added until one has the source.
// A provider decides which paths it serves; one that never returns anything
// outside its own store cannot be used to read other files. Find returns
// [ErrNotFound] (or any error matching [fs.ErrNotExist]) for a path it does not
// serve; any other error is a failure of the store and ends the request with a
// 502.
type Provider interface {
	// Find returns the source for urlPath, or an error matching ErrNotFound.
	Find(ctx context.Context, urlPath string) (Source, error)
}

// ProviderFunc adapts a function to a [Provider].
type ProviderFunc func(ctx context.Context, urlPath string) (Source, error)

// Find calls f.
func (f ProviderFunc) Find(ctx context.Context, urlPath string) (Source, error) {
	return f(ctx, urlPath)
}

// FSProvider serves the regular files of a file system under a URL prefix.
// Use [os.DirFS] for a folder, an embed.FS or any other fs.FS. Paths with a
// ".." or empty element, with a NUL, and any file or folder whose name starts
// with a dot are never served. The prefix is removed from the URL path first;
// a path outside the prefix is not found.
func FSProvider(fsys fs.FS, prefix string) Provider {
	prefix = strings.TrimSuffix(prefix, "/")
	return ProviderFunc(func(ctx context.Context, urlPath string) (Source, error) {
		if !strings.HasPrefix(urlPath, prefix+"/") {
			return Source{}, ErrNotFound
		}
		name := strings.TrimPrefix(urlPath[len(prefix):], "/")
		if !fs.ValidPath(name) || name == "." || strings.IndexByte(name, 0) >= 0 {
			return Source{}, ErrNotFound
		}
		for _, el := range strings.Split(name, "/") {
			if strings.HasPrefix(el, ".") {
				return Source{}, ErrNotFound
			}
		}
		st, err := fs.Stat(fsys, name)
		if err != nil || !st.Mode().IsRegular() {
			return Source{}, ErrNotFound
		}
		return Source{ModTime: st.ModTime(), Size: st.Size(), Open: func(context.Context) (io.ReadCloser, error) {
			return fsys.Open(name)
		}}, nil
	})
}

// imageExtensions are the extensions the middleware looks at; a request for
// any other path is left to the next handler.
var imageExtensions = map[string]bool{
	".jpg": true, ".jpeg": true, ".jpe": true, ".png": true, ".gif": true, ".bmp": true, ".webp": true,
	".tif": true, ".tiff": true, ".ico": true,
}

func webHasImageExtension(path string) bool {
	i := strings.LastIndexByte(path, '.')
	if i < 0 || strings.IndexByte(path[i:], '/') >= 0 {
		return false
	}
	return imageExtensions[webFold(path[i:])]
}
