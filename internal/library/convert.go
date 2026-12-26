package library

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

// Reasons EnqueueConversion refuses to start.
var (
	ErrKindleCompatible      = errors.New("a Kindle USB compatible file already exists")
	ErrNoEPUB                = errors.New("there is no EPUB file to convert")
	ErrConversionRunning     = errors.New("a conversion is already queued or running")
	ErrConversionUnavailable = errors.New("conversion is not available")
)

const (
	detectTTL      = 5 * time.Minute
	versionTimeout = 15 * time.Second
	convertTimeout = 15 * time.Minute
	killWait       = 5 * time.Second
	stderrTail     = 4 << 10
)

// converterLocations are tried when ebook-convert is not on the PATH.
var converterLocations = []string{
	"/Applications/calibre.app/Contents/MacOS/ebook-convert",
	"/opt/calibre/ebook-convert",
	"/usr/bin/ebook-convert",
	"/usr/local/bin/ebook-convert",
}

var calibreVersionRe = regexp.MustCompile(`\(calibre ([0-9][0-9.]*)\)`)

// converter is the conversion state of a Service.
type converter struct {
	// detectMu guards the cached detection result below.
	detectMu   sync.Mutex
	detectedAt time.Time
	configured string
	path       string
	version    string
	detectErr  error

	// queueMu guards the cached queue state below (see queueState).
	queueMu sync.Mutex
	queue   map[int64]queueEntry
	queueAt time.Time

	wake    chan struct{}
	workers sync.WaitGroup
}

func newConverter() converter {
	return converter{wake: make(chan struct{}, 1)}
}

// calibreEnv keeps calibre headless and away from the user's home directory.
func (s *Service) calibreEnv() (dir string, env []string) {
	base := s.ConverterDataDir
	if base == "" {
		base = os.TempDir()
	}
	if abs, err := filepath.Abs(base); err == nil {
		base = abs
	}
	dir = filepath.Join(base, "calibre")
	return dir, append(os.Environ(),
		"QT_QPA_PLATFORM=offscreen",
		"CALIBRE_CONFIG_DIRECTORY="+dir,
		"CALIBRE_CACHE_DIRECTORY="+filepath.Join(dir, "cache"))
}

// detect resolves ebook-convert and its version. The result is cached per
// configured path for detectTTL unless force is set.
func (s *Service) detect(ctx context.Context, configured string, force bool) (string, string, error) {
	c := &s.convert
	c.detectMu.Lock()
	defer c.detectMu.Unlock()
	if !force && !c.detectedAt.IsZero() && c.configured == configured && time.Since(c.detectedAt) < detectTTL {
		return c.path, c.version, c.detectErr
	}
	// A cancelled request must not be cached as a missing converter.
	path, version, err := s.probe(context.WithoutCancel(ctx), configured)
	c.detectedAt, c.configured = time.Now(), configured
	c.path, c.version, c.detectErr = path, version, err
	return path, version, err
}

func (s *Service) probe(ctx context.Context, configured string) (path, version string, err error) {
	if configured != "" {
		if path, err = exec.LookPath(configured); err != nil {
			return "", "", fmt.Errorf("%s is not an executable file", configured)
		}
	} else if path, err = exec.LookPath("ebook-convert"); err != nil {
		for _, p := range converterLocations {
			if path, err = exec.LookPath(p); err == nil {
				break
			}
		}
		if err != nil {
			return "", "", errors.New("calibre's ebook-convert was not found")
		}
	}
	if path, err = filepath.Abs(path); err != nil {
		return "", "", err
	}

	ctx, cancel := context.WithTimeout(ctx, versionTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "--version")
	_, cmd.Env = s.calibreEnv()
	cmd.WaitDelay = killWait
	out, err := cmd.Output()
	if err != nil {
		return "", "", fmt.Errorf("running %s --version: %w", path, err)
	}
	line, _, _ := strings.Cut(string(out), "\n")
	m := calibreVersionRe.FindStringSubmatch(line)
	if m == nil {
		return "", "", fmt.Errorf("%s is not calibre's ebook-convert", path)
	}
	return path, m[1], nil
}

// ConverterStatus returns the ebook-convert the settings resolve to.
func (s *Service) ConverterStatus(ctx context.Context, conv store.Conversion) (path, version string, err error) {
	return s.detect(ctx, conv.EbookConvertPath, false)
}

// TestConverter runs the converter at path ("" = auto-detect), bypassing the
// cache.
func (s *Service) TestConverter(ctx context.Context, path string) (resolvedPath, version string, err error) {
	return s.detect(ctx, path, true)
}

// KindleInfo describes the Kindle USB state of an ebook media. It is nil when
// the media has no files.
func (s *Service) KindleInfo(mediaID int64, files []store.MediaFile, conv store.Conversion) *model.KindleInfo {
	if len(files) == 0 {
		return nil
	}
	job := s.queueState(context.Background())[mediaID]
	info := &model.KindleInfo{Compatible: kindleCompatible(files), Format: conv.KindleFormat}
	if job.status == model.ConversionQueued || job.status == model.ConversionRunning {
		info.Converting, info.ConversionID = true, job.id
		info.QueuePosition, info.Progress = job.position, job.progress
	}
	if info.Compatible {
		return info
	}
	info.Error = job.lastErr
	if conv.Enabled && largestEPUB(files) != nil {
		_, _, err := s.ConverterStatus(context.Background(), conv)
		info.Convertible = err == nil
	}
	return info
}

func isKindleFile(f store.MediaFile) bool { return slices.Contains(model.KindleUSBFormats, f.Format) }

func kindleCompatible(files []store.MediaFile) bool { return slices.ContainsFunc(files, isKindleFile) }

func largestEPUB(files []store.MediaFile) *store.MediaFile {
	var best *store.MediaFile
	for i := range files {
		if f := &files[i]; f.Format == "epub" && (best == nil || f.Size > best.Size) {
			best = f
		}
	}
	return best
}

// checkConversion validates a request and returns the target format.
func (s *Service) checkConversion(ctx context.Context, mediaID int64) (format string, err error) {
	if _, err := s.st.GetMedia(ctx, mediaID); err != nil {
		return "", err
	}
	files, err := s.st.ListFiles(ctx, mediaID)
	if err != nil {
		return "", err
	}
	if kindleCompatible(files) {
		return "", ErrKindleCompatible
	}
	if largestEPUB(files) == nil {
		return "", ErrNoEPUB
	}
	conv, err := s.st.Conversion(ctx)
	if err != nil {
		return "", err
	}
	if _, err := s.converterFor(ctx, conv); err != nil {
		return "", err
	}
	return conv.KindleFormat, nil
}

// converterFor returns the ebook-convert to run, or ErrConversionUnavailable.
func (s *Service) converterFor(ctx context.Context, conv store.Conversion) (string, error) {
	if !conv.Enabled {
		return "", fmt.Errorf("%w: conversion is disabled", ErrConversionUnavailable)
	}
	bin, _, err := s.ConverterStatus(ctx, conv)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrConversionUnavailable, err)
	}
	return bin, nil
}

// runConversion converts into a temporary file, records the result and sets
// job's file ids. source is the EPUB used, "" when none was picked.
func (s *Service) runConversion(ctx context.Context, job *store.ConversionJob, progress func(percent int)) (source string, err error) {
	files, err := s.st.ListFiles(ctx, job.MediaID)
	if err != nil {
		return "", err
	}
	// Imported while waiting in the queue.
	if i := slices.IndexFunc(files, isKindleFile); i >= 0 {
		job.ResultFileID = files[i].ID
		return "", nil
	}
	epub := largestEPUB(files)
	if epub == nil {
		return "", ErrNoEPUB
	}
	conv, err := s.st.Conversion(ctx)
	if err != nil {
		return "", err
	}
	bin, err := s.converterFor(ctx, conv)
	if err != nil {
		return "", err
	}
	source, job.SourceFileID = epub.Path, epub.ID

	// The extension tells ebook-convert the output format; the leading dot
	// hides the file from library scans.
	tmp := filepath.Join(filepath.Dir(source), ".bookarr-convert-"+rand.Text()+"."+job.Format)
	defer os.Remove(tmp) // already renamed on success
	if err := s.execConvert(ctx, bin, source, tmp, progress); err != nil {
		return source, err
	}
	job.ResultFileID, err = s.recordConversion(ctx, job.MediaID, source, tmp, job.Format)
	return source, err
}

func (s *Service) execConvert(ctx context.Context, bin, source, dst string, progress func(percent int)) error {
	ctx, cancel := context.WithTimeout(ctx, convertTimeout)
	defer cancel()
	dir, env := s.calibreEnv()
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return fmt.Errorf("creating the calibre config directory: %w", err)
	}
	stderr := &tailBuffer{max: stderrTail}
	cmd := exec.CommandContext(ctx, bin, source, dst)
	cmd.Env = append(env, "PYTHONUNBUFFERED=1") // progress as it happens
	cmd.Stdout = &progressWriter{report: progress}
	cmd.Stderr = stderr
	cmd.Cancel = func() error { return cmd.Process.Kill() }
	cmd.WaitDelay = killWait
	err := cmd.Run()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("ebook-convert timed out after %s", convertTimeout)
	}
	if err != nil {
		if tail := strings.TrimSpace(string(stderr.b)); tail != "" {
			return fmt.Errorf("ebook-convert failed: %w: %s", err, tail)
		}
		return fmt.Errorf("ebook-convert failed: %w", err)
	}
	return nil
}

// recordConversion moves tmp next to source and adds it to the media.
func (s *Service) recordConversion(ctx context.Context, mediaID int64, source, tmp, format string) (int64, error) {
	s.diskMu.Lock()
	defer s.diskMu.Unlock()
	// The book or its EPUB may have been removed or replaced meanwhile.
	m, err := s.st.GetMedia(ctx, mediaID)
	if err != nil {
		return 0, err
	}
	files, err := s.st.ListFiles(ctx, mediaID)
	if err != nil {
		return 0, err
	}
	if !slices.ContainsFunc(files, func(f store.MediaFile) bool { return f.Path == source }) {
		return 0, errors.New("the EPUB was removed during the conversion")
	}
	info, err := os.Stat(tmp)
	if err != nil || info.Size() == 0 {
		return 0, errors.New("ebook-convert produced no output")
	}
	dst := strings.TrimSuffix(source, filepath.Ext(source)) + "." + format
	owners, err := s.st.FileOwners(ctx, []string{dst})
	if err != nil {
		return 0, err
	}
	if owner, ok := owners[dst]; ok && owner != mediaID {
		return 0, fmt.Errorf("destination %s belongs to another book", dst)
	}
	mm, err := s.st.MediaManagement(ctx)
	if err != nil {
		return 0, err
	}
	if mode, ok := parseMode(mm.FileChmod); ok {
		if err := os.Chmod(tmp, mode); err != nil {
			s.logger.Warn("library: setting file mode", "path", dst, "error", err)
		}
	}
	if err := os.Rename(tmp, dst); err != nil {
		return 0, err
	}
	row := store.MediaFile{MediaID: mediaID, Path: dst, Size: info.Size(), Format: format}
	if err := s.st.UpsertFile(ctx, &row); err != nil {
		return 0, err
	}
	s.addHistory(ctx, m.BookID, m.ID, m.MediaType, "converted", filepath.Base(dst),
		map[string]any{"source": filepath.Base(source), "format": format})
	return row.ID, nil
}

// progressWriter reports the "NN%" that starts ebook-convert's progress lines.
// It keeps no line buffer.
type progressWriter struct {
	report         func(percent int)
	value, digits  int
	skipRestOfLine bool
}

func (w *progressWriter) Write(p []byte) (int, error) {
	for _, c := range p {
		switch {
		case c == '\n' || c == '\r':
			w.value, w.digits, w.skipRestOfLine = 0, 0, false
		case w.skipRestOfLine:
		case c >= '0' && c <= '9' && w.digits < 3:
			w.value, w.digits = w.value*10+int(c-'0'), w.digits+1
		default:
			if c == '%' && w.digits > 0 && w.value <= 100 {
				w.report(w.value)
			}
			w.skipRestOfLine = true
		}
	}
	return len(p), nil
}

// tailBuffer keeps the last max bytes written to it.
type tailBuffer struct {
	b   []byte
	max int
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	n := len(p)
	if len(p) >= t.max {
		t.b = append(t.b[:0], p[len(p)-t.max:]...)
		return n, nil
	}
	if over := len(t.b) + len(p) - t.max; over > 0 {
		t.b = t.b[:copy(t.b, t.b[over:])]
	}
	t.b = append(t.b, p...)
	return n, nil
}
