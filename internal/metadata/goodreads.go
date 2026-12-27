package metadata

// Goodreads through its retired XML API. It is a fallback for series and genres
// only: never searched on behalf of a user and never a book's identity. The
// responses echo the API key, so their bodies must not be logged.

import (
	"context"
	"encoding/xml"
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/notnedm/bookarr/internal/model"
)

const (
	goodreadsInterval = time.Second    // between requests, per the API terms
	goodreadsMissTTL  = 24 * time.Hour // of "no such book" answers
	// grMaxGenres keeps the most-shelved genres only: further down the list
	// readers' shelves drift (Percy Jackson gains "Romance").
	grMaxGenres = 5
)

// throttle spaces the starts of requests at least interval apart.
type throttle struct {
	interval time.Duration
	slot     chan struct{} // capacity 1; its holder owns last
	last     time.Time
}

func newThrottle(interval time.Duration) throttle {
	return throttle{interval: interval, slot: make(chan struct{}, 1)}
}

// wait blocks until the next request may start, or until ctx is done.
func (t *throttle) wait(ctx context.Context) error {
	select {
	case t.slot <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-t.slot }()
	if d := time.Until(t.last.Add(t.interval)); d > 0 {
		timer := time.NewTimer(d)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	t.last = time.Now()
	return nil
}

// grResponse lists exact paths only: the response embeds similar_books, whose
// titles and authors belong to other books.
type grResponse struct {
	XMLName xml.Name `xml:"GoodreadsResponse"`
	Book    grBook   `xml:"book"`
}

type grBook struct {
	ID        string `xml:"id"`
	Title     string `xml:"title"`
	ISBN      string `xml:"isbn"`
	ISBN13    string `xml:"isbn13"`
	Image     string `xml:"image_url"`
	Year      int    `xml:"publication_year"`
	Month     int    `xml:"publication_month"`
	Day       int    `xml:"publication_day"`
	Publisher string `xml:"publisher"`
	Language  string `xml:"language_code"`
	About     string `xml:"description"`
	Pages     int    `xml:"num_pages"`
	Work      struct {
		OriginalTitle string  `xml:"original_title"`
		RatingsSum    float64 `xml:"ratings_sum"`
		RatingsCount  int     `xml:"ratings_count"`
		Year          int     `xml:"original_publication_year"`
		Month         int     `xml:"original_publication_month"`
		Day           int     `xml:"original_publication_day"`
	} `xml:"work"`
	Authors []struct {
		Name string `xml:"name"`
		Role string `xml:"role"`
	} `xml:"authors>author"`
	Series []struct {
		Position string `xml:"user_position"`
		Title    string `xml:"series>title"`
	} `xml:"series_works>series_work"`
	Shelves []struct {
		Name string `xml:"name,attr"`
	} `xml:"popular_shelves>shelf"`
}

var (
	// grSeriesSuffix is the "(Series, #4)" Goodreads appends to titles.
	grSeriesSuffix = regexp.MustCompile(`\s*\([^()]*#[^()]*\)\s*$`)
	// grImageSize is the "._SX98_" before an image's extension.
	grImageSize   = regexp.MustCompile(`\._[A-Za-z0-9_,]+_(\.[A-Za-z]+)$`)
	grLeadingNote = regexp.MustCompile(`(?is)^\s*<i>(.*?)</i>`)
	grEditionNote = regexp.MustCompile(`(?i)alternat(e|ive) cover`)
)

// title prefers the work's original title, which lacks series and marketing
// suffixes. For a translation it is in another language than the record, so it
// only counts when the edition's title contains it.
func (b *grBook) title() (title, subtitle string) {
	title = strings.TrimSpace(grSeriesSuffix.ReplaceAllString(b.Title, ""))
	if original := strings.TrimSpace(b.Work.OriginalTitle); original != "" &&
		strings.Contains(" "+normalize(title)+" ", " "+normalize(original)+" ") {
		title = original
	}
	if main, sub, ok := strings.Cut(title, ": "); ok {
		return strings.TrimSpace(main), strings.TrimSpace(sub)
	}
	return title, ""
}

// authors are those without a role (translators and illustrators have one), or
// everybody when all have one.
func (b *grBook) authors() []model.AuthorRef {
	var plain, all []model.AuthorRef
	for _, a := range b.Authors {
		// Goodreads pads some names with double spaces.
		name := strings.Join(strings.Fields(a.Name), " ")
		if name == "" {
			continue
		}
		all = append(all, model.AuthorRef{Name: name})
		if strings.TrimSpace(a.Role) == "" {
			plain = append(plain, model.AuthorRef{Name: name})
		}
	}
	if len(plain) > 0 {
		return plain
	}
	return all
}

func grDate(year, month, day int) string {
	if year <= 0 {
		return ""
	}
	if month > 0 && day > 0 {
		return time.Date(year, time.Month(month), day, 0, 0, 0, 0, time.UTC).Format(time.DateOnly)
	}
	return strconv.Itoa(year)
}

func grDescription(s string) string {
	if m := grLeadingNote.FindStringSubmatch(s); m != nil && grEditionNote.MatchString(m[1]) {
		s = s[len(m[0]):]
	}
	return plainText(s)
}

// grCover is the full-size image, "" for the "no photo" placeholder.
func grCover(link string) string {
	link = strings.TrimSpace(link)
	if strings.Contains(link, "nophoto") {
		return ""
	}
	return grImageSize.ReplaceAllString(link, "$1")
}

// grGenreNames maps the shelves that name a genre to its display form. All
// other shelves are personal ("to-read", "owned") or too specific.
var grGenreNames = func() map[string]string {
	m := map[string]string{}
	for genre, shelves := range map[string]string{
		"Adventure":          "adventure",
		"Art":                "art",
		"Biography":          "biography biographies",
		"Business":           "business",
		"Chick Lit":          "chick-lit chicklit",
		"Childrens":          "childrens children children-s childrens-books",
		"Classics":           "classics classic",
		"Comics":             "comics comic",
		"Contemporary":       "contemporary",
		"Cookbooks":          "cookbooks cookbook cooking",
		"Crime":              "crime",
		"Dystopia":           "dystopia dystopian dystopias",
		"Fantasy":            "fantasy",
		"Fiction":            "fiction",
		"Graphic Novels":     "graphic-novels graphic-novel",
		"Historical Fiction": "historical-fiction",
		"History":            "history",
		"Horror":             "horror",
		"Humor":              "humor humour",
		"Literary Fiction":   "literary-fiction",
		"Magical Realism":    "magical-realism",
		"Manga":              "manga",
		"Memoir":             "memoir memoirs",
		"Middle Grade":       "middle-grade",
		"Mystery":            "mystery mysteries",
		"Mythology":          "mythology",
		"Non-Fiction":        "non-fiction nonfiction",
		"Paranormal":         "paranormal",
		"Philosophy":         "philosophy",
		"Poetry":             "poetry",
		"Psychology":         "psychology",
		"Religion":           "religion",
		"Romance":            "romance",
		"Science":            "science",
		"Science Fiction":    "science-fiction sci-fi scifi",
		"Self Help":          "self-help",
		"Short Stories":      "short-stories",
		"Spirituality":       "spirituality",
		"Suspense":           "suspense",
		"Thriller":           "thriller thrillers",
		"Travel":             "travel",
		"True Crime":         "true-crime",
		"Urban Fantasy":      "urban-fantasy",
		"Western":            "western westerns",
		"Young Adult":        "young-adult ya",
	} {
		for _, shelf := range strings.Fields(shelves) {
			m[shelf] = genre
		}
	}
	return m
}()

// candidate maps b, or returns nil when the answer holds no usable book.
func (b *grBook) candidate() *candidate {
	title, subtitle := b.title()
	if b.ID == "" || title == "" {
		return nil
	}
	langs := normLangs([]string{b.Language})
	w := model.Work{
		ForeignID:     "gr:" + b.ID,
		Title:         title,
		Subtitle:      subtitle,
		Authors:       b.authors(),
		Description:   grDescription(b.About),
		CoverURL:      grCover(b.Image),
		Language:      first(langs),
		PublishedDate: grDate(b.Work.Year, b.Work.Month, b.Work.Day),
		Publisher:     strings.TrimSpace(b.Publisher),
		PageCount:     b.Pages,
	}
	if w.PublishedDate == "" {
		w.PublishedDate = grDate(b.Year, b.Month, b.Day)
	}
	if b.Work.RatingsCount > 0 {
		w.Rating, w.RatingCount = b.Work.RatingsSum/float64(b.Work.RatingsCount), b.Work.RatingsCount
	}
	if len(b.Series) > 0 {
		if w.Series = strings.TrimSpace(b.Series[0].Title); w.Series != "" {
			w.SeriesPosition = normPosition(b.Series[0].Position)
		}
	}
	shelves := make([]string, len(b.Shelves))
	for i, shelf := range b.Shelves {
		shelves[i] = shelf.Name
		genre := grGenreNames[shelf.Name]
		if genre != "" && len(w.Genres) < grMaxGenres && !slices.Contains(w.Genres, genre) {
			w.Genres = append(w.Genres, genre)
		}
	}
	w.Sensitive = IsSensitive(b.Title, shelves)
	return newCandidate(srcGoodreads, w, []string{b.ISBN13, b.ISBN}, langs)
}

// goodreadsSearch looks up the single record Goodreads has for an ISBN, else
// for a title and author.
func (s *Service) goodreadsSearch(ctx context.Context, cfg Config, q searchQuery) ([]*candidate, error) {
	v := url.Values{"key": {strings.TrimSpace(cfg.GoodreadsAPIKey)}}
	path := "/book/title.xml"
	switch title := strings.TrimSpace(q.title); {
	case q.isbn != "":
		path = "/book/isbn/" + url.PathEscape(q.isbn)
	case title != "":
		v.Set("title", title)
		if q.author != "" {
			v.Set("author", q.author)
		}
	case q.text != "":
		v.Set("title", q.text)
	default:
		return nil, nil
	}
	r := q.request(cfg.grBase() + path + "?" + v.Encode())
	r.xml, r.missTTL, r.throttle = true, goodreadsMissTTL, &s.grThrottle
	var res grResponse
	if err := s.fetch(ctx, r, &res); err != nil {
		// Free text is only Test's probe, where a 404 means the API is gone.
		if errors.Is(err, ErrNotFound) && q.text == "" {
			return nil, nil
		}
		return nil, err
	}
	if c := res.Book.candidate(); c != nil {
		return []*candidate{c}, nil
	}
	return nil, nil
}

// goodreadsBook is never reached: the provider is a fallback without book pages
// or pins.
func goodreadsBook(*Service, context.Context, Config, string) (*candidate, error) {
	return nil, ErrNotFound
}
