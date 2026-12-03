package text

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"runtime"
)

// MaxFontFiles bounds how many font files [FontCollection.AddFS] reads in one
// call, so a huge or hostile tree cannot run unbounded.
const MaxFontFiles = 20000

// AddFS adds every font file under root in fsys, the way a system's installed
// fonts are made available: files ending in .ttf, .otf, .ttc, .otc, .woff or
// .woff2 (compared without regard to ASCII case), found by walking the tree in
// lexical order, so the same tree always gives the same families. Collections
// add every face. Pass the directories of [StandardFontDirs] opened with
// os.DirFS for the machine's fonts; the library itself never opens files.
//
// A file that cannot be read or parsed is skipped, and the walk goes on; the
// returned error then joins one error per skipped file (and is nil when none
// failed). More than [MaxFontFiles] font files, or a walk that fails, stops
// it with an error. The families added, in order, are returned either way.
func (c *FontCollection) AddFS(fsys fs.FS, root string) ([]*FontFamily, error) {
	var added []*FontFamily
	var errs []error
	files := 0
	walkErr := fs.WalkDir(fsys, root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if d != nil && d.IsDir() {
				errs = append(errs, fmt.Errorf("%s: %w", p, err))
				return fs.SkipDir
			}
			errs = append(errs, fmt.Errorf("%s: %w", p, err))
			return nil
		}
		if d.IsDir() || !isFontFileName(d.Name()) {
			return nil
		}
		if files++; files > MaxFontFiles {
			return fmt.Errorf("%w: more than %d font files", ErrLimit, MaxFontFiles)
		}
		f, err := fsys.Open(p)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", p, err))
			return nil
		}
		fams, err := c.AddCollectionReader(f)
		f.Close()
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", path.Clean(p), err))
			return nil
		}
		added = append(added, fams...)
		return nil
	})
	if walkErr != nil {
		errs = append(errs, walkErr)
	}
	return added, errors.Join(errs...)
}

// isFontFileName reports whether name ends in a font file extension, ignoring
// ASCII case.
func isFontFileName(name string) bool {
	dot := -1
	for i := len(name) - 1; i >= 0; i-- {
		if name[i] == '.' {
			dot = i
			break
		}
		if name[i] == '/' {
			break
		}
	}
	if dot < 0 {
		return false
	}
	ext := make([]byte, 0, 6)
	for _, b := range []byte(name[dot:]) {
		if b >= 'A' && b <= 'Z' {
			b += 'a' - 'A'
		}
		ext = append(ext, b)
	}
	switch string(ext) {
	case ".ttf", ".otf", ".ttc", ".otc", ".woff", ".woff2":
		return true
	}
	return false
}

// StandardFontDirs is a table of operating-system font paths, for the caller to
// open; the library itself never opens them. It returns the directories where
// the running operating system
// installs fonts, as absolute paths that may or may not exist: on Linux
// /usr/share/fonts, /usr/local/share/fonts and ~-less system locations; on
// macOS /System/Library/Fonts, /Library/Fonts; on Windows C:\Windows\Fonts.
// Per-user font directories need the home directory, which the library does
// not look up; callers add them themselves. Open one with os.DirFS and give it
// to [FontCollection.AddFS].
func StandardFontDirs() []string {
	switch runtime.GOOS {
	case "windows":
		return []string{`C:\Windows\Fonts`}
	case "darwin":
		return []string{"/System/Library/Fonts", "/Library/Fonts"}
	}
	return []string{"/usr/share/fonts", "/usr/local/share/fonts"}
}
