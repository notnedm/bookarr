package library

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/parser"
	"github.com/notnedm/bookarr/internal/store"
)

var (
	// ErrPackIncomplete means a pack had no file for one of its books.
	ErrPackIncomplete = errors.New("Some books could not be matched — use Manual import")
	// ErrAssignment means a manual import named a file or media that cannot
	// be imported.
	ErrAssignment = errors.New("invalid assignment")
)

// ImportPack splits the files at localPath between the books of the given media
// and imports each like a single download. It returns how many files were
// imported, and ErrPackIncomplete when a book got none.
func (s *Service) ImportPack(ctx context.Context, downloadID int64, localPath string, mediaIDs []int64) (int, error) {
	imported, done, err := s.importPack(WithDownload(ctx, downloadID), filepath.Clean(localPath), mediaIDs)
	for _, id := range done {
		s.AfterImport(context.WithoutCancel(ctx), id)
	}
	if err != nil {
		s.logger.Warn("library: pack import incomplete", "download", downloadID, "imported", len(done), "books", len(mediaIDs), "error", err)
	}
	return imported, err
}

func (s *Service) importPack(ctx context.Context, source string, mediaIDs []int64) (imported int, done []int64, err error) {
	targets, err := s.targets(ctx, mediaIDs)
	if err != nil {
		return 0, nil, err
	}
	// Files are matched against the whole series, so those of books that are
	// not covered are not taken for covered ones ("Dune Messiah" for "Dune").
	// Listed before locking: it may ask the metadata providers.
	books := map[model.MediaType][]Candidate{}
	for _, mt := range model.MediaTypes {
		if of := ofType(targets, mt); len(of) > 0 {
			if _, books[mt], err = s.candidates(ctx, of, mt); err != nil {
				return 0, nil, err
			}
		}
	}
	s.diskMu.Lock()
	defer s.diskMu.Unlock()
	assigned := map[int64][]diskFile{}
	for _, mt := range model.MediaTypes {
		if books[mt] == nil {
			continue
		}
		found, err := collect(source, mt)
		// Move mode removes an emptied download: a retry of a finished import.
		unavailable := func(t importTarget) bool { return t.media.Status != store.MediaAvailable }
		if errors.Is(err, fs.ErrNotExist) && !slices.ContainsFunc(targets, unavailable) {
			continue
		}
		if err != nil {
			return 0, nil, fmt.Errorf("reading %s: %w", source, err)
		}
		wanted := make([]matchBook, len(books[mt]))
		for i, c := range books[mt] {
			wanted[i] = matchBook{c.Title, c.Position}
		}
		for i, match := range matchFiles(found, wanted) {
			if match.book >= 0 {
				// Other books have no covered media; their files stay.
				id := books[mt][match.book].MediaID
				assigned[id] = append(assigned[id], found[i])
			}
		}
	}

	var errs []error
	incomplete := false
	for _, t := range targets {
		files := assigned[t.media.ID]
		if len(files) == 0 {
			// Available already: an interrupted import got this far.
			incomplete = incomplete || t.media.Status != store.MediaAvailable
			continue
		}
		n, err := s.organiseFiles(ctx, t, source, files)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", t.book.Title, err))
			continue
		}
		imported += n
		done = append(done, t.media.ID)
	}
	if len(errs) == 0 && incomplete {
		errs = append(errs, ErrPackIncomplete)
	}
	return imported, done, errors.Join(errs...)
}

// targets loads the media that still exist, in order.
func (s *Service) targets(ctx context.Context, mediaIDs []int64) ([]importTarget, error) {
	out := make([]importTarget, 0, len(mediaIDs))
	for _, id := range mediaIDs {
		t, err := s.target(ctx, id)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, nil
}

func ofType(targets []importTarget, mt model.MediaType) []importTarget {
	var out []importTarget
	for _, t := range targets {
		if t.media.MediaType == mt {
			out = append(out, t)
		}
	}
	return out
}

var (
	// "Book 2", "Vol. 3", "#4".
	markedNumberRe = regexp.MustCompile(`(?i)(?:\b(?:book|bk|vol|volume)[\s._]*#?|#)\s*(\d{1,2}(?:\.\d)?)\b`)
	// "02 - Title", "2. Title", "2".
	leadingNumberRe = regexp.MustCompile(`^[\[(]?(\d{1,2}(?:\.\d)?)(?:$|[\])]|\s*[-–_.]\s*\D|\s+\D)`)
)

// matchBook is a book files can be matched against.
type matchBook struct{ title, position string }

// fileMatch is the book a file belongs to.
type fileMatch struct {
	book       int // index into the books, -1 when none
	confidence float64
	reason     string
}

// matchFiles assigns files to books. Titles in file or folder names win over
// position numbers.
func matchFiles(files []diskFile, books []matchBook) []fileMatch {
	titles := make([][]string, len(books))
	positions := make([]float64, len(books))
	for i, b := range books {
		titles[i] = parser.TitleWords(b.title)
		positions[i] = -1
		if p, err := strconv.ParseFloat(b.position, 64); err == nil {
			positions[i] = p
		}
	}
	at := func(number string) int {
		n, err := strconv.ParseFloat(number, 64)
		if err != nil {
			return -1
		}
		return slices.Index(positions, n)
	}

	// Many numbered files in one folder are tracks, not books.
	numbered := map[string]int{}
	for _, f := range files {
		if leadingNumberRe.MatchString(stem(f.rel)) {
			numbered[path.Dir(f.rel)]++
		}
	}

	out := make([]fileMatch, len(files))
	for i, f := range files {
		parts := strings.Split(strings.TrimSuffix(f.rel, path.Ext(f.rel)), "/")
		last := len(parts) - 1
		// A folder naming the whole set says nothing about one book.
		container := func(j int) bool { return j < last && parser.ParsePack(parts[j]).IsPack }
		m := fileMatch{book: -1}
		for j := last; j >= 0 && m.book < 0; j-- {
			if container(j) {
				continue
			}
			words := parser.Words(parts[j])
			best, bestAt := -1, -1
			for book, start := range parser.FindTitles(words, titles) {
				if start < 0 {
					continue
				}
				if best < 0 || len(titles[book]) > len(titles[best]) || (len(titles[book]) == len(titles[best]) && start > bestAt) {
					best, bestAt = book, start
				}
			}
			if best < 0 {
				continue
			}
			if j == last {
				m = fileMatch{best, 0.95, "Title in the file name"}
			} else {
				m = fileMatch{best, 0.9, "Title in the folder name"}
			}
			// "Dune 02": the series is named after its first book.
			end := bestAt + len(titles[best])
			inFolder := slices.ContainsFunc(parts[:j], func(p string) bool { return slices.Equal(parser.TitleWords(p), titles[best]) })
			if positions[best] == 1 && end < len(words) && !inFolder {
				if other := at(words[end]); other >= 0 && other != best {
					m = fileMatch{other, 0.85, "Series position after the series name"}
				}
			}
		}
		for j := 0; j <= last && m.book < 0; j++ {
			if container(j) {
				continue
			}
			if n := markedNumberRe.FindStringSubmatch(parts[j]); n != nil {
				if book := at(n[1]); book >= 0 {
					m = fileMatch{book, 0.8, "Book number " + n[1]}
				}
			} else if n := leadingNumberRe.FindStringSubmatch(parts[j]); n != nil && (j < last || numbered[path.Dir(f.rel)] <= len(books)) {
				if book := at(n[1]); book >= 0 {
					m = fileMatch{book, 0.6, "Leading number " + n[1]}
				}
			}
		}
		out[i] = m
	}
	return out
}

// stem is the base name of a slash-separated path without its extension.
func stem(p string) string { return strings.TrimSuffix(path.Base(p), path.Ext(p)) }
