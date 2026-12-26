package library

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

// fakeConverter installs an ebook-convert script running body and configures
// the service to use it.
func (e *env) fakeConverter(body string) store.Conversion {
	e.t.Helper()
	if runtime.GOOS == "windows" {
		e.t.Skip("needs a POSIX shell")
	}
	path := filepath.Join(e.t.TempDir(), "ebook-convert")
	script := "#!/bin/sh\nif [ \"$1\" = --version ]; then echo 'ebook-convert (calibre 7.21.0)'; exit 0; fi\n" + body + "\n"
	e.must(os.WriteFile(path, []byte(script), 0o755))
	conv := store.Conversion{Enabled: true, EbookConvertPath: path, KindleFormat: "azw3"}
	e.must(e.st.SetConversion(e.ctx, conv))
	e.s.ConverterDataDir = e.t.TempDir()
	return conv
}

// ebook adds an ebook media holding one file per format.
func (e *env) ebook(title string, formats ...string) (bookID, mediaID int64, dir string) {
	e.t.Helper()
	bookID, mediaID = e.add(title, model.MediaEbook)
	dir = filepath.Join(e.ebooks, title)
	for _, format := range formats {
		path := e.write(filepath.Join(dir, title+"."+format), "content")
		e.must(e.st.UpsertFile(e.ctx, &store.MediaFile{MediaID: mediaID, Path: path, Size: 7, Format: format}))
	}
	return bookID, mediaID, dir
}

func (e *env) kindle(mediaID int64, conv store.Conversion) *model.KindleInfo {
	e.t.Helper()
	files, err := e.st.ListFiles(e.ctx, mediaID)
	e.must(err)
	return e.s.KindleInfo(mediaID, files, conv)
}

// convert runs a conversion to completion.
func (e *env) convert(mediaID int64, conv store.Conversion) *model.KindleInfo {
	e.t.Helper()
	e.must(e.s.ConvertForKindle(e.ctx, mediaID))
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		info := e.kindle(mediaID, conv)
		if !info.Converting {
			return info
		}
		if time.Now().After(deadline) {
			e.t.Fatal("conversion did not finish")
		}
	}
}

func TestConverterDetection(t *testing.T) {
	e := newEnv(t)
	conv := e.fakeConverter("")
	path, version, err := e.s.ConverterStatus(e.ctx, conv)
	if err != nil || path != conv.EbookConvertPath || version != "7.21.0" {
		t.Fatalf("status = %q %q %v", path, version, err)
	}
	if _, _, err := e.s.TestConverter(e.ctx, filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("a missing converter passed the test")
	}
}

func TestKindleInfo(t *testing.T) {
	e := newEnv(t)
	conv := e.fakeConverter("")
	disabled := conv
	disabled.Enabled = false
	for _, tc := range []struct {
		title                   string
		formats                 []string
		conv                    store.Conversion
		compatible, convertible bool
	}{
		{"epub", []string{"epub"}, conv, false, true},
		{"both", []string{"epub", "mobi"}, conv, true, false},
		{"pdf", []string{"pdf"}, conv, true, false},
		{"off", []string{"epub"}, disabled, false, false},
	} {
		_, mediaID, _ := e.ebook(tc.title, tc.formats...)
		info := e.kindle(mediaID, tc.conv)
		if info.Compatible != tc.compatible || info.Convertible != tc.convertible || info.Format != "azw3" {
			t.Errorf("%s: %+v", tc.title, info)
		}
	}
}

func TestConvertForKindle(t *testing.T) {
	e := newEnv(t)
	conv := e.fakeConverter(`printf converted > "$2"`)
	bookID, mediaID, dir := e.ebook("Dune", "epub")

	if info := e.convert(mediaID, conv); !info.Compatible || info.Convertible || info.Error != "" {
		t.Fatalf("after conversion: %+v", info)
	}
	files, err := e.st.ListFiles(e.ctx, mediaID)
	e.must(err)
	want := filepath.Join(dir, "Dune.azw3")
	if len(files) != 2 || files[0].Path != want || files[0].Format != "azw3" || files[0].Size != int64(len("converted")) {
		t.Fatalf("files = %+v", files)
	}
	events, _, err := e.st.ListHistory(e.ctx, store.HistoryFilter{BookID: bookID, Event: "converted"})
	e.must(err)
	if len(events) != 1 || events[0].Data["source"] != "Dune.epub" || events[0].Data["format"] != "azw3" {
		t.Fatalf("history = %+v", events)
	}
	if err := e.s.ConvertForKindle(e.ctx, mediaID); !errors.Is(err, ErrKindleCompatible) {
		t.Fatalf("second conversion: %v", err)
	}
	_, other, _ := e.ebook("Other", "fb2")
	if err := e.s.ConvertForKindle(e.ctx, other); !errors.Is(err, ErrNoEPUB) {
		t.Fatalf("without epub: %v", err)
	}
}

func TestConvertForKindleFailure(t *testing.T) {
	e := newEnv(t)
	conv := e.fakeConverter(`echo partial > "$2"; echo "cannot parse $1" >&2; exit 1`)
	_, mediaID, dir := e.ebook("Dune", "epub")

	info := e.convert(mediaID, conv)
	if !info.Convertible || !strings.Contains(info.Error, "cannot parse Dune.epub") || strings.Contains(info.Error, dir) {
		t.Fatalf("after failure: %+v", info)
	}
	entries, err := os.ReadDir(dir)
	e.must(err)
	if len(entries) != 1 {
		t.Fatalf("left behind: %v", entries)
	}
}
