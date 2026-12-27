package metadata

import (
	"slices"
	"strings"
	"unicode"

	"github.com/notnedm/bookarr/internal/model"
)

// source orders providers by merge precedence for identity.
type source int

const (
	srcOpenLibrary source = iota
	srcGoogle
	srcHardcover
	srcAudible
	srcGoodreads
)

// fallback reports providers that only enrich other providers' records: they are
// not searched for users and never give a book its identity.
func (s source) fallback() bool { return s == srcGoodreads }

// candidate is one provider's record of a work.
type candidate struct {
	src   source
	w     model.Work
	isbns []string // ISBN-13 of every known edition
	langs []string // every known language, ISO 639-1; empty = unknown

	// match keys, filled by keys()
	keyed                       bool
	title, sub, surname, format string
}

// newCandidate completes a provider record: non-nil authors, ISBN list.
func newCandidate(src source, w model.Work, isbns, langs []string) *candidate {
	if w.Authors == nil {
		w.Authors = []model.AuthorRef{}
	}
	c := &candidate{src: src, w: w, langs: langs}
	for _, raw := range isbns {
		isbn10, isbn13 := parseISBN(raw)
		if isbn13 == "" {
			continue
		}
		if !slices.Contains(c.isbns, isbn13) {
			c.isbns = append(c.isbns, isbn13)
		}
		if c.w.ISBN10 == "" && isbn10 != "" {
			c.w.ISBN10 = isbn10
		}
	}
	if c.w.ISBN13 == "" && len(c.isbns) > 0 {
		c.w.ISBN13 = c.isbns[0]
		// Prefer an English-language registration group for English works.
		if c.w.Language == "en" {
			if i := slices.IndexFunc(c.isbns, func(s string) bool {
				return strings.HasPrefix(s, "9780") || strings.HasPrefix(s, "9781")
			}); i >= 0 {
				c.w.ISBN13 = c.isbns[i]
			}
		}
	}
	return c
}

// parseISBN validates the shape of raw and returns its ISBN-10 (if raw is one)
// and ISBN-13 forms.
func parseISBN(raw string) (isbn10, isbn13 string) {
	s := strings.ToUpper(strings.Map(func(r rune) rune {
		if r == '-' || r == ' ' {
			return -1
		}
		return r
	}, raw))
	digits := func(s string) bool {
		return strings.IndexFunc(s, func(r rune) bool { return r < '0' || r > '9' }) < 0
	}
	switch {
	case len(s) == 13 && digits(s):
		return "", s
	case len(s) == 10 && digits(s[:9]) && (s[9] == 'X' || digits(s[9:])):
		body := "978" + s[:9]
		sum := 0
		for i, r := range body {
			sum += int(r-'0') * (1 + 2*(i%2))
		}
		return s, body + string(rune('0'+(10-sum%10)%10))
	}
	return "", ""
}

func (c *candidate) keys() {
	if c.keyed {
		return
	}
	c.keyed = true
	c.format = FormatOf(c.w.Title, c.w.Subtitle, c.w.Series)
	main, sub := splitTitle(c.w.Title, c.w.Subtitle)
	c.title, c.sub = normalize(main), normalize(sub)
	if len(c.w.Authors) > 0 {
		c.surname = surname(c.w.Authors[0].Name)
	}
}

// splitTitle separates the main title from the subtitle and drops a trailing
// parenthetical such as a series marker.
func splitTitle(title, subtitle string) (main, sub string) {
	main = strings.TrimSpace(title)
	if i := strings.IndexByte(main, '('); i > 0 {
		main = strings.TrimSpace(main[:i])
	}
	for _, sep := range []string{":", " - ", " – ", " — "} {
		if head, tail, ok := strings.Cut(main, sep); ok && strings.TrimSpace(head) != "" {
			main = strings.TrimSpace(head)
			if subtitle == "" {
				subtitle = strings.TrimSpace(tail)
			}
		}
	}
	return main, subtitle
}

var fold = strings.NewReplacer(
	"à", "a", "á", "a", "â", "a", "ã", "a", "ä", "a", "å", "a", "ā", "a", "ą", "a",
	"ç", "c", "ć", "c", "č", "c", "ď", "d", "đ", "d",
	"è", "e", "é", "e", "ê", "e", "ë", "e", "ē", "e", "ę", "e", "ě", "e",
	"ì", "i", "í", "i", "î", "i", "ï", "i", "ī", "i", "ı", "i",
	"ł", "l", "ñ", "n", "ń", "n", "ň", "n",
	"ò", "o", "ó", "o", "ô", "o", "õ", "o", "ö", "o", "ø", "o", "ō", "o", "ő", "o",
	"ř", "r", "ś", "s", "š", "s", "ş", "s", "ß", "ss", "ť", "t", "ţ", "t",
	"ù", "u", "ú", "u", "û", "u", "ü", "u", "ū", "u", "ů", "u", "ű", "u",
	"ý", "y", "ÿ", "y", "ź", "z", "ż", "z", "ž", "z", "æ", "ae", "œ", "oe",
	"&", " and ", "'", "", "’", "",
)

// normalize lowercases, folds common diacritics and reduces punctuation to
// single spaces.
func normalize(s string) string {
	s = fold.Replace(strings.ToLower(s))
	return strings.Join(strings.FieldsFunc(s, func(r rune) bool {
		// Marks keep decomposed accents and Indic vowels inside their word.
		return !unicode.IsLetter(r) && !unicode.IsNumber(r) && !unicode.IsMark(r)
	}), " ")
}

func surname(name string) string {
	isSuffix := func(s string) bool {
		switch s {
		case "jr", "sr", "ii", "iii", "iv", "phd", "md":
			return true
		}
		return false
	}
	// "Last, First" (but not "First Last, Jr.").
	if head, tail, ok := strings.Cut(name, ","); ok && !isSuffix(normalize(tail)) {
		name = head
	}
	f := strings.Fields(normalize(name))
	for len(f) > 1 && isSuffix(f[len(f)-1]) {
		f = f[:len(f)-1]
	}
	if len(f) == 0 {
		return ""
	}
	return f[len(f)-1]
}

// sameFormat keeps a graphic adaptation or an omnibus apart from the book it is
// made of, whatever else they share.
func sameFormat(a, b *candidate) bool {
	a.keys()
	b.keys()
	return a.format == b.format
}

func sharesISBN(a, b *candidate) bool {
	return sameFormat(a, b) && slices.ContainsFunc(a.isbns, func(i string) bool { return slices.Contains(b.isbns, i) })
}

// sameTitle reports whether the stripped titles and first-author surnames
// match. Two different subtitles mark different books of a series.
func sameTitle(a, b *candidate) bool {
	if !sameFormat(a, b) || a.title == "" || a.surname == "" || a.title != b.title || a.surname != b.surname {
		return false
	}
	return a.sub == "" || b.sub == "" || strings.Contains(a.sub, b.sub) || strings.Contains(b.sub, a.sub)
}

func sameBook(a, b *candidate) bool { return sharesISBN(a, b) || sameTitle(a, b) }

type cluster struct{ members []*candidate }

// accepts reports whether c may join: Open Library works are distinct
// identities and are never folded into each other.
func (cl *cluster) accepts(c *candidate) bool {
	return c.src != srcOpenLibrary ||
		!slices.ContainsFunc(cl.members, func(m *candidate) bool { return m.src == srcOpenLibrary })
}

// merger groups candidates into clusters, keeping first-seen order. Result sets
// are a few hundred records at most, so linear matching is enough.
type merger struct{ clusters []*cluster }

func (m *merger) add(c *candidate) {
	exact := func(a, b *candidate) bool { return sameTitle(a, b) && a.sub == b.sub }
	// Strongest evidence first, so a volume lands on its closest match.
	for _, match := range []func(a, b *candidate) bool{sharesISBN, exact, sameTitle} {
		for _, cl := range m.clusters {
			if cl.accepts(c) && slices.ContainsFunc(cl.members, func(o *candidate) bool { return match(o, c) }) {
				cl.members = append(cl.members, c)
				return
			}
		}
	}
	m.clusters = append(m.clusters, &cluster{members: []*candidate{c}})
}

// work combines the members: the highest-precedence provider gives the
// identity, others fill gaps, the best description and cover win, and Audible
// supplies the audiobook.
func (cl *cluster) work() model.Work {
	members := slices.Clone(cl.members)
	slices.SortStableFunc(members, func(a, b *candidate) int { return int(a.src - b.src) })

	w := members[0].w
	for _, m := range members[1:] {
		o := &m.w
		if w.Audiobook == nil {
			w.Audiobook = o.Audiobook
		}
		fill(&w.OpenLibraryID, o.OpenLibraryID)
		fill(&w.GoogleID, o.GoogleID)
		fill(&w.HardcoverID, o.HardcoverID)
		w.Sensitive = w.Sensitive || o.Sensitive
		// Audiobook editions have their own publisher, date and ISBN.
		if m.src == srcAudible {
			continue
		}
		fill(&w.Subtitle, o.Subtitle)
		fill(&w.Language, o.Language)
		fill(&w.PublishedDate, o.PublishedDate)
		fill(&w.Publisher, o.Publisher)
		fill(&w.ISBN10, o.ISBN10)
		fill(&w.ISBN13, o.ISBN13)
		if w.PageCount == 0 {
			w.PageCount = o.PageCount
		}
		if w.RatingCount == 0 && o.RatingCount > 0 || w.Rating == 0 {
			w.Rating, w.RatingCount = o.Rating, o.RatingCount
		}
		if len(w.Authors) == 0 {
			w.Authors = o.Authors
		}
	}

	// Open Library subjects are the noisiest, so they come last.
	w.Genres = nil
genres:
	for _, src := range []source{srcHardcover, srcGoodreads, srcGoogle, srcOpenLibrary} {
		for _, m := range members {
			if m.src == src && len(m.w.Genres) > 0 {
				w.Genres = m.w.Genres
				break genres
			}
		}
	}

	var description, cover string
	for _, src := range []source{srcHardcover, srcGoogle, srcOpenLibrary, srcAudible, srcGoodreads} {
		for _, m := range members {
			if m.src == src {
				fill(&description, m.w.Description)
				fill(&cover, m.w.CoverURL)
			}
		}
	}
	w.Description, w.CoverURL = description, cover
	// Providers with stable series IDs come first.
series:
	for _, src := range []source{srcHardcover, srcAudible, srcGoodreads, srcOpenLibrary, srcGoogle} {
		for _, m := range members {
			if m.src == src && m.w.Series != "" {
				w.Series, w.SeriesPosition, w.SeriesForeignID = m.w.Series, m.w.SeriesPosition, m.w.SeriesForeignID
				break series
			}
		}
	}
	cleanTitle(&w)
	setSeriesID(&w)
	return w
}

func fill(dst *string, v string) {
	if *dst == "" {
		*dst = v
	}
}
