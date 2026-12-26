// Package shelfimport imports the CSV library exports of Goodreads and
// StoryGraph into a user's reading shelf.
package shelfimport

import (
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/notnedm/bookarr/internal/model"
)

// The export formats.
const (
	Goodreads  = "goodreads"
	StoryGraph = "storygraph"
)

// Row is one book of an export.
type Row struct {
	ID         string // the source's book id, safe inside a URL path segment
	Title      string
	Author     string // first author
	ISBN13     string
	ISBN       string // ISBN-10
	Pages      int
	Status     model.ShelfStatus
	MediaType  model.MediaType
	Rating     int       // 1..5, 0 = none
	Added      time.Time // zero = not exported
	StatusDate time.Time // finish date when finished, else the date added
}

// File is a parsed export.
type File struct {
	Source  string
	Rows    []Row
	Skipped int // rows without a title or on a shelf Bookarr has no status for
}

var statuses = map[string]model.ShelfStatus{
	"read":              model.ShelfFinished,
	"currently-reading": model.ShelfReading,
	"to-read":           model.ShelfWant,
}

// Parse reads an export, detecting its source from the header row. Errors are
// safe to show to the user; they unwrap to the read errors of r.
func Parse(r io.Reader) (*File, error) {
	cr := csv.NewReader(r)
	// Goodreads writes ISBNs as ="978…", a bare quote in an unquoted field.
	cr.LazyQuotes = true
	cr.FieldsPerRecord = -1
	cr.ReuseRecord = true

	header, err := cr.Read()
	if errors.Is(err, io.EOF) {
		return nil, errors.New("the file is empty")
	} else if err != nil {
		return nil, fmt.Errorf("reading the CSV file: %w", err)
	}
	cols := make(map[string]int, len(header))
	for i, name := range header {
		cols[strings.ToLower(strings.TrimSpace(strings.TrimPrefix(name, "\ufeff")))] = i
	}
	has := func(names ...string) bool {
		return !slices.ContainsFunc(names, func(n string) bool { _, ok := cols[n]; return !ok })
	}
	f := &File{}
	var parse func(get func(string) string) (Row, bool)
	switch {
	case has("book id", "title", "author", "exclusive shelf"):
		f.Source, parse = Goodreads, goodreadsRow
	case has("title", "authors", "read status"):
		f.Source, parse = StoryGraph, storyGraphRow
	default:
		return nil, errors.New("not a Goodreads or StoryGraph library export")
	}

	var record []string
	get := func(name string) string {
		if i, ok := cols[name]; ok && i < len(record) {
			return strings.TrimSpace(record[i])
		}
		return ""
	}
	for {
		record, err = cr.Read()
		if errors.Is(err, io.EOF) {
			return f, nil
		}
		if err != nil {
			return nil, fmt.Errorf("reading the CSV file: %w", err)
		}
		row, ok := parse(get)
		if !ok || row.Title == "" {
			f.Skipped++
			continue
		}
		f.Rows = append(f.Rows, row)
	}
}

func goodreadsRow(get func(string) string) (Row, bool) {
	status, ok := statuses[get("exclusive shelf")]
	row := Row{
		ID: get("book id"), Title: get("title"), Author: get("author"),
		ISBN13: isbn(get("isbn13"), 13), ISBN: isbn(get("isbn"), 10),
		Status: status, Rating: rating(get("my rating")), Added: date(get("date added")),
	}
	row.Pages, _ = strconv.Atoi(get("number of pages"))
	row.Pages = max(row.Pages, 0)
	if strings.Contains(strings.ToLower(get("binding")), "audi") {
		row.MediaType = model.MediaAudiobook
	}
	if row.ID == "" || strings.ContainsAny(row.ID, "/?#") {
		row.ID = hashID(row.Title, row.Author)
	}
	row.StatusDate = statusDate(status, date(get("date read")), row.Added)
	return row, ok
}

func storyGraphRow(get func(string) string) (Row, bool) {
	status, ok := statuses[get("read status")]
	author, _, _ := strings.Cut(get("authors"), ",")
	uid := get("isbn/uid")
	row := Row{
		Title: get("title"), Author: strings.TrimSpace(author),
		ISBN13: isbn(uid, 13), ISBN: isbn(uid, 10),
		Status: status, Rating: rating(get("star rating")), Added: date(get("date added")),
		MediaType: model.MediaEbook,
	}
	if strings.Contains(strings.ToLower(get("format")), "audio") {
		row.MediaType = model.MediaAudiobook
	}
	// StoryGraph exports no book id; the UID or else the names identify it.
	if row.ID = uid; uid == "" || strings.ContainsAny(uid, "/?#") {
		row.ID = hashID(row.Title, row.Author)
	}
	row.StatusDate = statusDate(status, date(get("last date read")), row.Added)
	return row, ok
}

func statusDate(status model.ShelfStatus, read, added time.Time) time.Time {
	if status == model.ShelfFinished && !read.IsZero() {
		return read
	}
	return added
}

// isbn returns raw, stripped of Goodreads' ="…" wrapper and separators, when it
// is an ISBN of the given length.
func isbn(raw string, length int) string {
	s := strings.Map(func(r rune) rune {
		switch r {
		case '=', '"', '-', ' ':
			return -1
		case 'x':
			return 'X'
		}
		return r
	}, raw)
	if len(s) != length {
		return ""
	}
	for i, r := range s {
		if (r < '0' || r > '9') && !(r == 'X' && length == 10 && i == 9) {
			return ""
		}
	}
	return s
}

func rating(s string) int {
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || !(v > 0) {
		return 0
	}
	return int(math.Round(min(v, 5)))
}

// date reads a calendar date as noon in the server's time zone, never later
// than now.
func date(s string) time.Time {
	for _, layout := range [...]string{"2006/1/2", "2006-1-2"} {
		t, err := time.ParseInLocation(layout, s, time.Local)
		if err != nil || t.Year() < 1 {
			continue
		}
		t = t.Add(12 * time.Hour).UTC()
		if at := time.Now().UTC().Truncate(time.Second); t.After(at) {
			return at
		}
		return t
	}
	return time.Time{}
}

func hashID(title, author string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(title) + "\x00" + strings.ToLower(author)))
	return hex.EncodeToString(sum[:8])
}
