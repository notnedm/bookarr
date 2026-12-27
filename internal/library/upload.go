package library

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/parser"
)

var (
	// ErrUploadType means an uploaded file's extension is not allowed for the
	// media type.
	ErrUploadType = errors.New("file type is not allowed")
	// ErrUploadTooLarge means the files of an upload exceed the size limit.
	ErrUploadTooLarge = errors.New("upload is too large")
	// ErrUploadRead means the body of an uploaded file could not be read.
	ErrUploadRead = errors.New("reading the upload failed")
)

const (
	// stagingPrefix marks the folders cleanup may remove; it is hidden so that
	// a staging folder below a root folder is never listed or scanned.
	stagingPrefix   = ".bookarr-upload-"
	staleStagingAge = 24 * time.Hour
	// maxUploadName leaves room below the usual 255-byte limit for the suffix
	// that makes a name unique.
	maxUploadName = 200
)

// audioSidecars may accompany audio files; only the audio is imported.
var audioSidecars = []string{"jpg", "jpeg", "png", "cue", "nfo"}

var uploadExtensions = map[model.MediaType][]string{
	model.MediaEbook:     {"epub", "azw3", "azw", "mobi", "pdf", "cbz", "cbr", "fb2", "kepub", "txt"},
	model.MediaAudiobook: append([]string{"m4b", "m4a", "mp3", "flac", "ogg", "opus", "aac", "wav"}, audioSidecars...),
}

// uploadName reduces a client's file name to a safe base name with an extension
// allowed for mt.
func uploadName(mt model.MediaType, name string) (string, bool) {
	name = path.Base(strings.ReplaceAll(name, `\`, "/"))
	name = strings.TrimLeft(strings.Join(strings.Fields(stripUnsafe(name)), " "), ". ")
	ext := path.Ext(name)
	lower := strings.ToLower(strings.TrimPrefix(ext, "."))
	if !slices.Contains(uploadExtensions[mt], lower) {
		return "", false
	}
	stem := strings.TrimRight(truncate(strings.TrimSuffix(name, ext), maxUploadName), ". ")
	if stem == "" {
		return "", false
	}
	// A Kobo EPUB is an EPUB; the library only knows it by that extension.
	if lower == "kepub" {
		ext = ".kepub.epub"
	}
	return stem + ext, true
}

// Staging is the folder the files of one upload are collected in.
type Staging struct {
	Dir   string
	Names []string
	Size  int64
}

// NewStaging creates a staging folder below tempDir.
func NewStaging(tempDir string) (*Staging, error) {
	if err := os.MkdirAll(tempDir, 0o750); err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp(tempDir, stagingPrefix+"*")
	if err != nil {
		return nil, err
	}
	return &Staging{Dir: dir}, nil
}

// readTagger tells read failures of a copy apart from write failures.
type readTagger struct{ r io.Reader }

func (t readTagger) Read(p []byte) (int, error) {
	n, err := t.r.Read(p)
	if err != nil && err != io.EOF {
		err = fmt.Errorf("%w: %w", ErrUploadRead, err)
	}
	return n, err
}

// Add streams one file of media type mt into the folder. maxSize bounds all
// files of the upload together. A name the type does not allow is refused
// before anything is written.
func (s *Staging) Add(mt model.MediaType, name string, r io.Reader, maxSize int64) (err error) {
	safe, ok := uploadName(mt, name)
	if !ok {
		return fmt.Errorf("%w: %q", ErrUploadType, name)
	}
	ext := filepath.Ext(safe)
	stem := strings.TrimSuffix(safe, ext)
	for n := 2; slices.ContainsFunc(s.Names, func(o string) bool { return strings.EqualFold(o, safe) }); n++ {
		safe = fmt.Sprintf("%s (%d)%s", stem, n, ext)
	}
	f, err := os.OpenFile(filepath.Join(s.Dir, safe), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	// One byte past what is left shows that the limit was exceeded.
	n, err := io.Copy(f, io.LimitReader(readTagger{r}, maxSize-s.Size+1))
	if err != nil {
		return err
	}
	if s.Size+n > maxSize {
		return ErrUploadTooLarge
	}
	s.Size += n
	s.Names = append(s.Names, safe)
	return nil
}

// Remove deletes the folder with whatever is left in it.
func (s *Staging) Remove() error { return os.RemoveAll(s.Dir) }

// CleanStaging removes the staging folders in tempDir that an interrupted run
// left behind more than a day ago. Anything else in tempDir is not touched.
func CleanStaging(tempDir string) error {
	entries, err := os.ReadDir(tempDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var errs []error
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), stagingPrefix) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if time.Since(info.ModTime()) > staleStagingAge {
			errs = append(errs, os.RemoveAll(filepath.Join(tempDir, e.Name())))
		}
	}
	return errors.Join(errs...)
}

// MediaBusy reports whether a download or conversion of the media is under way.
func (s *Service) MediaBusy(ctx context.Context, mediaID int64) (bool, error) {
	downloads, err := s.st.ActiveDownloadsByMediaIDs(ctx, []int64{mediaID})
	if err != nil {
		return false, err
	}
	if _, ok := downloads[mediaID]; ok {
		return true, nil
	}
	states, err := s.st.ConversionStates(ctx)
	if err != nil {
		return false, err
	}
	for _, c := range states {
		if c.MediaID == mediaID && (c.Status == model.ConversionQueued || c.Status == model.ConversionRunning) {
			return true, nil
		}
	}
	return false, nil
}

// uploadInfo marks an import as the upload of a user.
type uploadInfo struct {
	names []string
	size  int64
	user  string
}

// ImportUpload organises the staged files into the media like a download,
// always moving them. The staging folder itself is the caller's to remove.
func (s *Service) ImportUpload(ctx context.Context, mediaID int64, staged *Staging, user string) error {
	err := s.importUpload(ctx, mediaID, staged, user)
	if err == nil {
		s.AfterImport(context.WithoutCancel(ctx), mediaID)
	}
	return err
}

func (s *Service) importUpload(ctx context.Context, mediaID int64, staged *Staging, user string) error {
	s.diskMu.Lock()
	defer s.diskMu.Unlock()
	t, err := s.target(ctx, mediaID)
	if err != nil {
		return err
	}
	mt := t.media.MediaType
	if !slices.ContainsFunc(staged.Names, func(name string) bool {
		_, got, ok := parser.FormatFromPath(name)
		return ok && got == mt
	}) {
		return fmt.Errorf("the upload holds no %s files", mt)
	}
	t.upload = &uploadInfo{names: staged.Names, size: staged.Size, user: user}
	if _, err := s.organise(ctx, t, staged.Dir); err != nil {
		// The staging path means nothing to whoever uploaded.
		return &uploadError{msg: strings.ReplaceAll(err.Error(), staged.Dir, "the upload"), err: err}
	}
	return nil
}

type uploadError struct {
	msg string
	err error
}

func (e *uploadError) Error() string { return e.msg }
func (e *uploadError) Unwrap() error { return e.err }
