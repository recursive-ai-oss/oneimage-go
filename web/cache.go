package web

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// CacheEntry is one processed image in a [Cache], with the version of the
// source it was made from.
type CacheEntry struct {
	// ContentType is the MIME type of Data.
	ContentType string
	// Data is the encoded image.
	Data []byte
	// SourceModTime and SourceSize identify the source version the entry was
	// made from. A request whose source differs reprocesses.
	SourceModTime time.Time
	// SourceSize is the source's size in bytes.
	SourceSize int64
	// Created is when the entry was stored; Set fills it in when zero.
	Created time.Time
}

// Cache stores processed images by the lower-case hex SHA-256 of their cache
// key. Implementations must be safe for concurrent use. A Get that finds
// nothing returns ok false and a nil error; an error means the store itself
// failed, and the processor then treats it as a miss.
type Cache interface {
	// Get returns the entry stored under hash.
	Get(ctx context.Context, hash string) (e CacheEntry, ok bool, err error)
	// Set stores e under hash, replacing an entry already there.
	Set(ctx context.Context, hash string, e CacheEntry) error
}

// PathCacheKey is the default cache key: the request path, a newline and the
// canonical command string.
func PathCacheKey(path, commands string) string { return path + "\n" + commands }

// HostPathCacheKey adds the request host, for servers that serve several
// sites from one cache.
func HostPathCacheKey(host, path, commands string) string {
	return host + "\n" + path + "\n" + commands
}

// CacheHash returns the lower-case hex SHA-256 of a cache key, the name a
// [Cache] files the entry under.
func CacheHash(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

// DiskCache is a [Cache] on a folder. An entry is two files named by the first
// HashLength characters of its hash, spread over nested folders named by the
// hash's leading characters: "ab/cd/abcd….img" holds the image and
// "ab/cd/abcd….meta" a small text record with the full hash, the content type
// and the source version. The record is written last, after the image, and
// both go through a temporary file and a rename, so a reader never sees a
// partial entry and several processes can share a folder. The record carries
// the full hash, so two keys that collide on the shortened name cause a
// reprocess, never a wrong image. DiskCache never deletes anything; removing
// files from the folder is always safe.
type DiskCache struct {
	dir     string
	hashLen int
	depth   int
	nameLen int
}

// DiskCacheOption configures [NewDiskCache].
type DiskCacheOption func(*DiskCache) error

// WithHashLength sets how many hex characters of the hash name an entry,
// from 12 to 64. The default is 32.
func WithHashLength(n int) DiskCacheOption {
	return func(c *DiskCache) error {
		if n < 12 || n > 64 {
			return errors.New("web: cache hash length must be 12 to 64")
		}
		c.hashLen = n
		return nil
	}
}

// WithFolderDepth sets the number of nested folders, from 0 to 8. The
// default is 2.
func WithFolderDepth(n int) DiskCacheOption {
	return func(c *DiskCache) error {
		if n < 0 || n > 8 {
			return errors.New("web: cache folder depth must be 0 to 8")
		}
		c.depth = n
		return nil
	}
}

// WithFolderNameLength sets the characters in each folder's name, from 1 to
// 8. The default is 2.
func WithFolderNameLength(n int) DiskCacheOption {
	return func(c *DiskCache) error {
		if n < 1 || n > 8 {
			return errors.New("web: cache folder name length must be 1 to 8")
		}
		c.nameLen = n
		return nil
	}
}

// NewDiskCache returns a cache that keeps its files under dir, creating
// folders as entries are written. The folder should not be reachable by URL.
func NewDiskCache(dir string, opts ...DiskCacheOption) (*DiskCache, error) {
	if dir == "" {
		return nil, errors.New("web: empty cache folder")
	}
	c := &DiskCache{dir: dir, hashLen: 32, depth: 2, nameLen: 2}
	for _, o := range opts {
		if err := o(c); err != nil {
			return nil, err
		}
	}
	if c.depth*c.nameLen > c.hashLen {
		return nil, errors.New("web: cache folders use more characters than the hash name has")
	}
	return c, nil
}

// base returns the path of the entry without its extension, or "" when hash is
// not a plausible hash (it is only ever hex, which keeps names inside dir).
func (c *DiskCache) base(hash string) string {
	if len(hash) < c.hashLen {
		return ""
	}
	for i := 0; i < len(hash); i++ {
		if _, ok := webHexDigit(hash[i]); !ok {
			return ""
		}
	}
	parts := []string{c.dir}
	for i := 0; i < c.depth; i++ {
		parts = append(parts, hash[i*c.nameLen:(i+1)*c.nameLen])
	}
	parts = append(parts, hash[:c.hashLen])
	return filepath.Join(parts...)
}

const diskMetaLimit = 4096

// Get reads the entry for hash. A missing, damaged or foreign file is a miss.
func (c *DiskCache) Get(ctx context.Context, hash string) (CacheEntry, bool, error) {
	var e CacheEntry
	base := c.base(hash)
	if base == "" {
		return e, false, nil
	}
	mf, err := os.OpenFile(base+".meta", os.O_RDONLY, 0)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return e, false, nil
		}
		return e, false, err
	}
	raw, err := io.ReadAll(io.LimitReader(mf, diskMetaLimit))
	mf.Close()
	if err != nil {
		return e, false, err
	}
	var full string
	var length int64 = -1
	sc := bufio.NewScanner(bytes.NewReader(raw))
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), ": ")
		if !ok {
			continue
		}
		switch k {
		case "hash":
			full = v
		case "content-type":
			e.ContentType = v
		case "content-length":
			length, _ = strconv.ParseInt(v, 10, 64)
		case "source-length":
			e.SourceSize, _ = strconv.ParseInt(v, 10, 64)
		case "source-modified":
			e.SourceModTime, _ = time.Parse(time.RFC3339Nano, v)
		case "created":
			e.Created, _ = time.Parse(time.RFC3339Nano, v)
		}
	}
	if full != hash || length < 0 {
		return CacheEntry{}, false, nil
	}
	f, err := os.OpenFile(base+".img", os.O_RDONLY, 0)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return CacheEntry{}, false, nil
		}
		return CacheEntry{}, false, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, length+1))
	if err != nil {
		return CacheEntry{}, false, err
	}
	if int64(len(data)) != length {
		return CacheEntry{}, false, nil // a half-replaced pair: reprocess
	}
	e.Data = data
	return e, true, nil
}

// Set writes the entry for hash, replacing an older one.
func (c *DiskCache) Set(ctx context.Context, hash string, e CacheEntry) error {
	base := c.base(hash)
	if base == "" {
		return fmt.Errorf("web: %q is not a cache hash", hash)
	}
	if e.Created.IsZero() {
		e.Created = time.Now()
	}
	dir := filepath.Dir(base)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := diskWrite(dir, base+".img", e.Data); err != nil {
		return err
	}
	var m strings.Builder
	m.WriteString("hash: " + hash + "\n")
	m.WriteString("content-type: " + strings.NewReplacer("\r", "", "\n", "").Replace(e.ContentType) + "\n")
	m.WriteString("content-length: " + strconv.Itoa(len(e.Data)) + "\n")
	m.WriteString("source-length: " + strconv.FormatInt(e.SourceSize, 10) + "\n")
	m.WriteString("source-modified: " + e.SourceModTime.UTC().Format(time.RFC3339Nano) + "\n")
	m.WriteString("created: " + e.Created.UTC().Format(time.RFC3339Nano) + "\n")
	return diskWrite(dir, base+".meta", []byte(m.String()))
}

// diskWrite writes data to a temporary file next to name and renames it into
// place.
func diskWrite(dir, name string, data []byte) error {
	f, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(tmp, 0o644)
	}
	if err == nil {
		err = os.Rename(tmp, name)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}

var _ Cache = (*DiskCache)(nil)
