package library

import (
	"cmp"
	"crypto/rand"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/parser"
)

// diskFile is a media file found on disk.
type diskFile struct {
	path   string
	rel    string // slash-separated, relative to the walked folder
	format string
	size   int64
}

// collect returns the files of media type mt at path (a file or a folder), in
// natural order of their relative paths. Hidden entries are skipped.
func collect(path string, mt model.MediaType) ([]diskFile, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	var out []diskFile
	if !info.IsDir() {
		if format, t, ok := parser.FormatFromPath(path); ok && t == mt && info.Mode().IsRegular() {
			out = append(out, diskFile{path: path, rel: info.Name(), format: format, size: info.Size()})
		}
		return out, nil
	}
	// The trailing separator makes WalkDir follow a symlinked folder.
	root := path + string(filepath.Separator)
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == root {
			return nil
		}
		if strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		format, t, ok := parser.FormatFromPath(p)
		if !ok || t != mt {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(path, p)
		if err != nil {
			return err
		}
		out = append(out, diskFile{path: p, rel: filepath.ToSlash(rel), format: format, size: info.Size()})
		return nil
	})
	slices.SortFunc(out, func(a, b diskFile) int { return naturalCompare(a.rel, b.rel) })
	return out, err
}

// naturalCompare orders slash-separated paths case-insensitively with digit
// runs compared as numbers, so "Disc 2/9" < "Disc 2/10" < "Disc 10/1".
func naturalCompare(a, b string) int {
	digit := func(c byte) bool { return c >= '0' && c <= '9' }
	// Separators sort first, keeping the files of one folder together.
	fold := func(c byte) byte {
		switch {
		case c == '/':
			return 0
		case c >= 'A' && c <= 'Z':
			return c + 'a' - 'A'
		}
		return c
	}
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		if digit(a[i]) && digit(b[j]) {
			x, y := i, j
			for i < len(a) && digit(a[i]) {
				i++
			}
			for j < len(b) && digit(b[j]) {
				j++
			}
			na, nb := strings.TrimLeft(a[x:i], "0"), strings.TrimLeft(b[y:j], "0")
			if c := cmp.Or(cmp.Compare(len(na), len(nb)), strings.Compare(na, nb)); c != 0 {
				return c
			}
			continue
		}
		if c := cmp.Compare(fold(a[i]), fold(b[j])); c != 0 {
			return c
		}
		i++
		j++
	}
	return cmp.Or(cmp.Compare(len(a)-i, len(b)-j), strings.Compare(a, b))
}

// sameFile reports whether a and b are the same file on disk.
func sameFile(a, b string) bool {
	x, err := os.Stat(a)
	if err != nil {
		return false
	}
	y, err := os.Stat(b)
	return err == nil && os.SameFile(x, y)
}

type transfer struct{ src, dst string }

// apply performs the transfers with mode "hardlink", "copy" or "move". Each
// destination appears atomically. In move mode sources disappear only once
// every file has arrived; on failure renamed files are moved back.
func apply(transfers []transfer, mode string) (err error) {
	var renamed []transfer
	var obsolete []string // sources to remove after success (move)
	defer func() {
		if err == nil {
			return
		}
		for _, t := range renamed {
			err = errors.Join(err, os.Rename(t.dst, t.src))
		}
	}()
	for _, t := range transfers {
		if t.src == t.dst {
			continue
		}
		if sameFile(t.src, t.dst) { // already linked there
			if mode == "move" && !strings.EqualFold(t.src, t.dst) {
				obsolete = append(obsolete, t.src)
			}
			continue
		}
		switch mode {
		case "move":
			if os.Rename(t.src, t.dst) == nil {
				renamed = append(renamed, t)
				continue
			}
			if err := copyFile(t.src, t.dst); err != nil {
				return err
			}
			obsolete = append(obsolete, t.src)
		case "copy":
			if err := copyFile(t.src, t.dst); err != nil {
				return err
			}
		default: // hardlink
			if err := linkFile(t.src, t.dst); err != nil {
				if err := copyFile(t.src, t.dst); err != nil {
					return err
				}
			}
		}
	}
	for _, src := range obsolete {
		// The files are in place; a leftover in the source is harmless.
		_ = os.Remove(src)
	}
	return nil
}

func tempName(dst string) string {
	return filepath.Join(filepath.Dir(dst), ".bookarr-"+rand.Text()+".tmp")
}

func linkFile(src, dst string) error {
	// Link the target of a symlinked source, not the symlink.
	src, err := filepath.EvalSymlinks(src)
	if err != nil {
		return err
	}
	tmp := tempName(dst)
	if err := os.Link(src, tmp); err != nil {
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// copyFile streams src into a temporary file next to dst and renames it.
func copyFile(src, dst string) (err error) {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := tempName(dst)
	out, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			out.Close()
			os.Remove(tmp)
		}
	}()
	if _, err = io.Copy(out, in); err != nil {
		return err
	}
	if err = out.Sync(); err != nil {
		return err
	}
	if err = out.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, dst)
}

// parseMode reads an octal permission string; ok is false when unset or bad.
func parseMode(s string) (os.FileMode, bool) {
	v, err := strconv.ParseUint(s, 8, 32)
	if err != nil || v == 0 {
		return 0, false
	}
	return os.FileMode(v) & os.ModePerm, true
}

// mkdirAll creates dir and applies mode to every folder it had to create.
func mkdirAll(dir, mode string) error {
	var created []string
	for p := dir; ; p = filepath.Dir(p) {
		if _, err := os.Stat(p); !errors.Is(err, fs.ErrNotExist) || filepath.Dir(p) == p {
			break
		}
		created = append(created, p)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if m, ok := parseMode(mode); ok {
		for _, p := range created {
			if err := os.Chmod(p, m); err != nil {
				return err
			}
		}
	}
	return nil
}
