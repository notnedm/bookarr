package metadata

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"github.com/notnedm/bookarr/internal/model"
)

const hcMaxResults = 50

const hcSearchQuery = `query Search($query: String!, $perPage: Int!) {
  search(query: $query, query_type: "Book", per_page: $perPage, page: 1) { results }
}`

const hcBookQuery = `query Book($id: Int!) {
  books(where: {id: {_eq: $id}}, limit: 1) {
    id title subtitle description release_date release_year pages rating ratings_count cached_tags
    image { url }
    contributions { author { name } }
    book_series { position series { id name } }
    editions(limit: 20, order_by: {users_count: desc}) { isbn_10 isbn_13 language { code2 } }
  }
}`

type hcErrors struct {
	Errors []struct {
		Message string `json:"message"`
	} `json:"errors"`
}

func (e *hcErrors) apiErr() error {
	if len(e.Errors) > 0 {
		return errors.New(e.Errors[0].Message)
	}
	return nil
}

// hcDocument is the fields shared by search documents and book rows.
type hcDocument struct {
	Title       string  `json:"title"`
	Subtitle    string  `json:"subtitle"`
	Description string  `json:"description"`
	ReleaseDate string  `json:"release_date"`
	ReleaseYear int     `json:"release_year"`
	Pages       int     `json:"pages"`
	Rating      float64 `json:"rating"`
	Ratings     int     `json:"ratings_count"`
	Image       *struct {
		URL string `json:"url"`
	} `json:"image"`
}

func (d *hcDocument) work(id string) model.Work {
	w := model.Work{
		ForeignID:     "hc:" + id,
		HardcoverID:   id,
		Title:         d.Title,
		Subtitle:      d.Subtitle,
		Description:   plainText(d.Description),
		PublishedDate: normDate(d.ReleaseDate),
		PageCount:     d.Pages,
		Rating:        d.Rating,
		RatingCount:   d.Ratings,
		Sensitive:     IsSensitive(d.Title, nil),
	}
	if w.PublishedDate == "" && d.ReleaseYear > 0 {
		w.PublishedDate = strconv.Itoa(d.ReleaseYear)
	}
	if d.Image != nil {
		w.CoverURL = d.Image.URL
	}
	return w
}

// hcSeriesRef is a book's membership of a series.
type hcSeriesRef struct {
	Position json.Number `json:"position"`
	Series   struct {
		ID   json.Number `json:"id"`
		Name string      `json:"name"`
	} `json:"series"`
}

func (r *hcSeriesRef) apply(w *model.Work) {
	w.Series, w.SeriesPosition = r.Series.Name, normPosition(r.Position.String())
	if r.Series.ID != "" && r.Series.Name != "" {
		w.SeriesForeignID = hcSeriesPrefix + r.Series.ID.String()
	}
}

// hcBookRow is a row of the books table.
type hcBookRow struct {
	hcDocument
	Contributions []struct {
		Author *struct {
			Name string `json:"name"`
		} `json:"author"`
	} `json:"contributions"`
	BookSeries []hcSeriesRef `json:"book_series"`
	// Tags are grouped by category ("Genre", "Mood", "Tag", …).
	Tags map[string][]struct {
		Tag string `json:"tag"`
	} `json:"cached_tags"`
	Editions []struct {
		ISBN10   string `json:"isbn_10"`
		ISBN13   string `json:"isbn_13"`
		Language *struct {
			Code string `json:"code2"`
		} `json:"language"`
	} `json:"editions"`
}

// candidate maps b; want picks the displayed language.
func (b *hcBookRow) candidate(id string, want []string) *candidate {
	w := b.work(id)
	for _, c := range b.Contributions {
		if c.Author != nil {
			w.Authors = append(w.Authors, model.AuthorRef{Name: c.Author.Name})
		}
	}
	var genres, tags []string
	for category, list := range b.Tags {
		for _, t := range list {
			tags = append(tags, t.Tag)
			if category == "Genre" {
				genres = append(genres, t.Tag)
			}
		}
	}
	w.Genres = cleanGenres(genres)
	w.Sensitive = IsSensitive(b.Title, tags)
	var isbns, langs []string
	for _, e := range b.Editions {
		isbns = append(isbns, e.ISBN13, e.ISBN10)
		if e.Language != nil {
			langs = append(langs, e.Language.Code)
		}
	}
	langs = normLangs(langs)
	w.Language = pickLanguage(langs, want)
	return newCandidate(srcHardcover, w, isbns, langs)
}

// hcPost runs a GraphQL query under q's cache policy.
func (s *Service) hcPost(ctx context.Context, cfg Config, query string, vars map[string]any, q searchQuery, dst any) error {
	body, err := json.Marshal(map[string]any{"query": query, "variables": vars})
	if err != nil {
		return err
	}
	key := strings.TrimSpace(cfg.HardcoverAPIKey)
	if scheme, rest, ok := strings.Cut(key, " "); ok && strings.EqualFold(scheme, "Bearer") {
		key = strings.TrimSpace(rest)
	}
	r := q.request(cfg.hcURL())
	r.body, r.auth = body, "Bearer "+key
	return s.fetch(ctx, r, dst)
}

func (s *Service) hcSearch(ctx context.Context, cfg Config, q searchQuery) ([]*candidate, error) {
	text := q.isbn
	if text == "" {
		text = strings.TrimSpace(strings.Join([]string{q.text, q.title, q.author}, " "))
	}
	var res struct {
		hcErrors
		Data struct {
			Search struct {
				Results struct {
					Hits []struct {
						Document struct {
							hcDocument
							ID             json.Number  `json:"id"`
							AuthorNames    []string     `json:"author_names"`
							ISBNs          []string     `json:"isbns"`
							SeriesNames    []string     `json:"series_names"`
							Genres         []string     `json:"genres"`
							FeaturedSeries *hcSeriesRef `json:"featured_series"`
						} `json:"document"`
					} `json:"hits"`
				} `json:"results"`
			} `json:"search"`
		} `json:"data"`
	}
	vars := map[string]any{"query": text, "perPage": min(q.limit, hcMaxResults)}
	if err := s.hcPost(ctx, cfg, hcSearchQuery, vars, q, &res); err != nil {
		return nil, err
	}
	hits := res.Data.Search.Results.Hits
	out := make([]*candidate, 0, len(hits))
	for i := range hits {
		d := &hits[i].Document
		if d.ID == "" || d.Title == "" {
			continue
		}
		w := d.work(d.ID.String())
		for _, name := range d.AuthorNames {
			w.Authors = append(w.Authors, model.AuthorRef{Name: name})
		}
		w.Genres = cleanGenres(d.Genres)
		w.Sensitive = IsSensitive(d.Title, d.Genres)
		if f := d.FeaturedSeries; f != nil && f.Series.Name != "" {
			f.apply(&w)
		} else {
			w.Series = first(d.SeriesNames)
		}
		out = append(out, newCandidate(srcHardcover, w, d.ISBNs, nil))
	}
	return out, nil
}

func (s *Service) hcBook(ctx context.Context, cfg Config, id string) (*candidate, error) {
	n, err := strconv.Atoi(id)
	if err != nil || n <= 0 {
		return nil, ErrNotFound
	}
	if cfg.HardcoverAPIKey == "" {
		return nil, errors.New("hardcover API key is not configured")
	}
	var res struct {
		hcErrors
		Data struct {
			Books []hcBookRow `json:"books"`
		} `json:"data"`
	}
	if err := s.hcPost(ctx, cfg, hcBookQuery, map[string]any{"id": n}, searchQuery{class: classWork}, &res); err != nil {
		return nil, err
	}
	if len(res.Data.Books) == 0 {
		return nil, ErrNotFound
	}
	b := &res.Data.Books[0]
	c := b.candidate(id, nil)
	// The primary series is the first one that places the book.
	for i := range b.BookSeries {
		if i == 0 || b.BookSeries[i].Position != "" {
			b.BookSeries[i].apply(&c.w)
			if b.BookSeries[i].Position != "" {
				break
			}
		}
	}
	return c, nil
}
