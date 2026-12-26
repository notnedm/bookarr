package store

import (
	"context"
	"slices"
	"strings"
	"unicode"

	"github.com/notnedm/bookarr/internal/metadata"
	"github.com/notnedm/bookarr/internal/model"
)

// Providers name the same book differently: a series listing may carry
// "hc:"/"audible:"/"gb:" ids for a book the library knows as "ol:". The
// functions here recognise it.

// workIDs are the provider identities a work carries, taken from its foreign id
// when the dedicated field is empty.
type workIDs struct{ openLibrary, hardcover, google, isbn13, asin string }

func idsOf(w *model.Work) workIDs {
	prefix, id, _ := strings.Cut(w.ForeignID, ":")
	own := func(field, p string) string {
		if field == "" && prefix == p {
			return id
		}
		return field
	}
	asin := ""
	if w.Audiobook != nil {
		asin = w.Audiobook.ASIN
	}
	return workIDs{
		openLibrary: own(w.OpenLibraryID, "ol"),
		hardcover:   own(w.HardcoverID, "hc"),
		google:      own(w.GoogleID, "gb"),
		isbn13:      w.ISBN13,
		asin:        own(asin, "audible"),
	}
}

// FillProviderIDs sets the empty provider ids of b from w.
func (b *Book) FillProviderIDs(w *model.Work) {
	ids := idsOf(w)
	fill := func(dst *string, v string) {
		if *dst == "" {
			*dst = v
		}
	}
	fill(&b.OpenLibraryID, ids.openLibrary)
	fill(&b.HardcoverID, ids.hardcover)
	fill(&b.GoogleID, ids.google)
	fill(&b.ISBN13, ids.isbn13)
	fill(&b.ISBN10, w.ISBN10)
}

// MatchWork returns the book among books that is w, or nil. Identifiers are
// tried from the most to the least specific, then title and first author.
// Apart from the identical foreign id, nothing matches a book of another format
// or one naming a different record of the same provider.
func MatchWork(w *model.Work, books []*Book) *Book {
	ids := idsOf(w)
	asin := func(b *Book) string {
		if b.Audiobook == nil {
			return ""
		}
		return b.Audiobook.ASIN
	}
	same := func(a, b string) bool { return a != "" && a == b }
	differ := func(a, b string) bool { return a != "" && b != "" && a != b }
	format := metadata.FormatOf(w.Title, w.Subtitle, w.Series)
	compatible := func(b *Book) bool {
		return !differ(ids.openLibrary, b.OpenLibraryID) && !differ(ids.hardcover, b.HardcoverID) &&
			!differ(ids.google, b.GoogleID) && !differ(ids.asin, asin(b)) &&
			metadata.FormatOf(b.Title, b.Subtitle, b.Series) == format
	}
	// The identity a book is stored under always finds it.
	if i := slices.IndexFunc(books, func(b *Book) bool { return same(w.ForeignID, b.ForeignID) }); i >= 0 {
		return books[i]
	}
	for _, match := range []func(*Book) bool{
		func(b *Book) bool { return same(ids.openLibrary, b.OpenLibraryID) },
		func(b *Book) bool { return same(ids.hardcover, b.HardcoverID) },
		func(b *Book) bool { return same(ids.google, b.GoogleID) },
		func(b *Book) bool { return same(ids.isbn13, b.ISBN13) },
		func(b *Book) bool { return same(ids.asin, asin(b)) },
	} {
		if i := slices.IndexFunc(books, func(b *Book) bool { return match(b) && compatible(b) }); i >= 0 {
			return books[i]
		}
	}

	title, sub := titleKey(w.Title)
	author := surname(w.Authors)
	if title == "" || author == "" {
		return nil
	}
	for _, b := range books {
		t, s := titleKey(b.Title)
		// Differing colon suffixes keep "Saga: One" and "Saga: Two" apart.
		if t == title && (s == sub || s == "" || sub == "") && surname(b.Authors) == author && compatible(b) {
			return b
		}
	}
	return nil
}

// FindBookForWork returns the stored book that is w, see MatchWork, or
// ErrNotFound.
func (s *Store) FindBookForWork(ctx context.Context, w *model.Work) (*Book, error) {
	ids := idsOf(w)
	// The longest run of letters of the surname narrows the title candidates,
	// whatever punctuation the stored name uses.
	like := ""
	if len(w.Authors) > 0 {
		for _, run := range strings.FieldsFunc(rawSurname(w.Authors[0].Name), func(r rune) bool { return !unicode.IsLetter(r) }) {
			if len(run) > len(like) {
				like = run
			}
		}
	}
	books, err := s.books(ctx, `SELECT `+bookCols+` FROM books b WHERE b.foreign_id = ?1
		OR (?2 <> '' AND b.open_library_id = ?2)
		OR (?3 <> '' AND b.hardcover_id = ?3)
		OR (?4 <> '' AND b.google_id = ?4)
		OR (?5 <> '' AND b.isbn13 = ?5)
		OR (?6 <> '' AND CASE WHEN json_valid(b.audiobook) THEN json_extract(b.audiobook, '$.asin') END = ?6)
		OR (?7 <> '' AND b.id IN (SELECT ba.book_id FROM book_authors ba JOIN authors a ON a.id = ba.author_id
			WHERE ba.position = 0 AND a.name LIKE '%' || ?7 || '%'))
		ORDER BY b.id`,
		w.ForeignID, ids.openLibrary, ids.hardcover, ids.google, ids.isbn13, ids.asin, like)
	if err != nil {
		return nil, err
	}
	candidates := make([]*Book, len(books))
	for i := range books {
		candidates[i] = &books[i]
	}
	if b := MatchWork(w, candidates); b != nil {
		return b, nil
	}
	return nil, ErrNotFound
}

// titleKey normalises a title and its colon suffix for comparison. Trailing
// bracketed series notes ("Catching Fire (Hunger Games, Book Two)") are dropped.
func titleKey(title string) (main, sub string) {
	main, sub, _ = strings.Cut(stripBracketSuffix(title), ":")
	return sortTitle(normalizeWords(main)), normalizeWords(sub)
}

// stripBracketSuffix removes trailing "(...)" / "[...]" groups, keeping a
// title that consists of nothing else.
func stripBracketSuffix(title string) string {
	for {
		t := strings.TrimSpace(title)
		if t == "" {
			return title
		}
		var open byte
		switch t[len(t)-1] {
		case ')':
			open = '('
		case ']':
			open = '['
		default:
			return t
		}
		i := strings.LastIndexByte(t, open)
		if i <= 0 || strings.TrimSpace(t[:i]) == "" {
			return t
		}
		title = t[:i]
	}
}

// normalizeWords lowercases s and reduces punctuation to single spaces.
func normalizeWords(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			return unicode.ToLower(r)
		case r == '\'' || r == '’':
			return -1
		}
		return ' '
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

// rawSurname handles both "Frank Herbert" and "Herbert, Frank".
func rawSurname(name string) string {
	if last, first, ok := strings.Cut(name, ","); ok && !isSuffix(first) {
		return last
	}
	fields := strings.Fields(strings.ReplaceAll(name, ",", " "))
	for len(fields) > 1 && isSuffix(fields[len(fields)-1]) {
		fields = fields[:len(fields)-1]
	}
	if len(fields) == 0 {
		return ""
	}
	return fields[len(fields)-1]
}

func isSuffix(s string) bool {
	switch normalizeWords(s) {
	case "jr", "sr", "ii", "iii", "iv", "phd", "md":
		return true
	}
	return false
}

// surname is the normalised surname of the first author, or "".
func surname(authors []model.AuthorRef) string {
	if len(authors) == 0 {
		return ""
	}
	return normalizeWords(rawSurname(authors[0].Name))
}
