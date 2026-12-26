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

// Reasons ConvertForKindle refuses to start.
var (
	ErrKindleCompatible      = errors.New("a Kindle USB compatible file already exists")
	ErrNoEPUB                = errors.New("there is no EPUB file to convert")
	ErrConversionRunning     = errors.New("a conversion is already running")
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

	// jobMu guards jobs, which holds running and failed conversions.
	jobMu sync.Mutex
	jobs  map[int64]conversionJob
	// slot limits calibre to one process at a time.
	slot chan struct{}
}

type conversionJob struct {
	converting bool
	lastError  string
}

func newConverter() converter {
	return converter{jobs: make(map[int64]conversionJob), slot: make(chan struct{}, 1)}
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
	s.convert.jobMu.Lock()
	job := s.convert.jobs[mediaID]
	s.convert.jobMu.Unlock()

	info := &model.KindleInfo{Compatible: kindleCompatible(files), Converting: job.converting, Format: conv.KindleFormat}
	if info.Compatible {
		return info
	}
	info.Error = job.lastError
	if conv.Enabled && largestEPUB(files) != nil {
		_, _, err := s.ConverterStatus(context.Background(), conv)
		info.Convertible = err == nil
	}
	return info
}

func kindleCompatible(files []store.MediaFile) bool {
	return slices.ContainsFunc(files, func(f store.MediaFile) bool {
		return slices.Contains(model.KindleUSBFormats, f.Format)
	})
}

func largestEPUB(files []store.MediaFile) *store.MediaFile {
	var best *store.MediaFile
	for i := range files {
		if f := &files[i]; f.Format == "epub" && (best == nil || f.Size > best.Size) {
			best = f
		}
	}
	return best
}

// ConvertForKindle starts converting the media's largest EPUB to the
// configured Kindle format in the background. Progress and failures show up in
// KindleInfo.
func (s *Service) ConvertForKindle(ctx context.Context, mediaID int64) error {
	c := &s.convert
	// Claim the media first so that two requests cannot both pass validation.
	c.jobMu.Lock()
	previous, known := c.jobs[mediaID]
	if previous.converting {
		c.jobMu.Unlock()
		return ErrConversionRunning
	}
	c.jobs[mediaID] = conversionJob{converting: true}
	c.jobMu.Unlock()

	bin, format, err := s.checkConversion(ctx, mediaID)
	if err != nil {
		c.jobMu.Lock()
		if known {
			c.jobs[mediaID] = previous
		} else {
			delete(c.jobs, mediaID)
		}
		c.jobMu.Unlock()
		return err
	}

	ctx = context.WithoutCancel(ctx)
	go func() {
		c.slot <- struct{}{}
		defer func() { <-c.slot }()
		source, err := s.runConversion(ctx, mediaID, bin, format)

		c.jobMu.Lock()
		defer c.jobMu.Unlock()
		if err == nil {
			delete(c.jobs, mediaID)
			return
		}
		s.logger.Warn("library: conversion failed", "media", mediaID, "source", source, "error", err)
		msg := err.Error()
		if source != "" { // the error is shown to users who may not see paths
			msg = strings.ReplaceAll(msg, filepath.Dir(source)+string(filepath.Separator), "")
		}
		c.jobs[mediaID] = conversionJob{lastError: msg}
	}()
	return nil
}

// checkConversion validates a request and returns the converter and format.
func (s *Service) checkConversion(ctx context.Context, mediaID int64) (bin, format string, err error) {
	if _, err := s.st.GetMedia(ctx, mediaID); err != nil {
		return "", "", err
	}
	files, err := s.st.ListFiles(ctx, mediaID)
	if err != nil {
		return "", "", err
	}
	if kindleCompatible(files) {
		return "", "", ErrKindleCompatible
	}
	if largestEPUB(files) == nil {
		return "", "", ErrNoEPUB
	}
	conv, err := s.st.Conversion(ctx)
	if err != nil {
		return "", "", err
	}
	if !conv.Enabled {
		return "", "", fmt.Errorf("%w: conversion is disabled", ErrConversionUnavailable)
	}
	bin, _, err = s.ConverterStatus(ctx, conv)
	if err != nil {
		return "", "", fmt.Errorf("%w: %v", ErrConversionUnavailable, err)
	}
	return bin, conv.KindleFormat, nil
}

// runConversion converts into a temporary file and records the result. source
// is the EPUB used, "" when none was picked.
func (s *Service) runConversion(ctx context.Context, mediaID int64, bin, format string) (source string, err error) {
	files, err := s.st.ListFiles(ctx, mediaID)
	if err != nil {
		return "", err
	}
	if kindleCompatible(files) { // imported while waiting for the slot
		return "", nil
	}
	epub := largestEPUB(files)
	if epub == nil {
		return "", ErrNoEPUB
	}
	source = epub.Path

	// The extension tells ebook-convert the output format; the leading dot
	// hides the file from library scans.
	tmp := filepath.Join(filepath.Dir(source), ".bookarr-convert-"+rand.Text()+"."+format)
	defer os.Remove(tmp) // already renamed on success
	if err := s.execConvert(ctx, bin, source, tmp); err != nil {
		return source, err
	}
	return source, s.recordConversion(ctx, mediaID, source, tmp, format)
}

func (s *Service) execConvert(ctx context.Context, bin, source, dst string) error {
	ctx, cancel := context.WithTimeout(ctx, convertTimeout)
	defer cancel()
	dir, env := s.calibreEnv()
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return fmt.Errorf("creating the calibre config directory: %w", err)
	}
	stderr := &tailBuffer{max: stderrTail}
	cmd := exec.CommandContext(ctx, bin, source, dst)
	cmd.Env = env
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
func (s *Service) recordConversion(ctx context.Context, mediaID int64, source, tmp, format string) error {
	s.diskMu.Lock()
	defer s.diskMu.Unlock()
	// The book or its EPUB may have been removed or replaced meanwhile.
	m, err := s.st.GetMedia(ctx, mediaID)
	if err != nil {
		return err
	}
	files, err := s.st.ListFiles(ctx, mediaID)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(files, func(f store.MediaFile) bool { return f.Path == source }) {
		return errors.New("the EPUB was removed during the conversion")
	}
	info, err := os.Stat(tmp)
	if err != nil || info.Size() == 0 {
		return errors.New("ebook-convert produced no output")
	}
	dst := strings.TrimSuffix(source, filepath.Ext(source)) + "." + format
	owners, err := s.st.FileOwners(ctx, []string{dst})
	if err != nil {
		return err
	}
	if owner, ok := owners[dst]; ok && owner != mediaID {
		return fmt.Errorf("destination %s belongs to another book", dst)
	}
	mm, err := s.st.MediaManagement(ctx)
	if err != nil {
		return err
	}
	if mode, ok := parseMode(mm.FileChmod); ok {
		if err := os.Chmod(tmp, mode); err != nil {
			s.logger.Warn("library: setting file mode", "path", dst, "error", err)
		}
	}
	if err := os.Rename(tmp, dst); err != nil {
		return err
	}
	row := store.MediaFile{MediaID: mediaID, Path: dst, Size: info.Size(), Format: format}
	if err := s.st.UpsertFile(ctx, &row); err != nil {
		return err
	}
	s.addHistory(ctx, m.BookID, m.ID, m.MediaType, "converted", filepath.Base(dst),
		map[string]any{"source": filepath.Base(source), "format": format})
	return nil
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
