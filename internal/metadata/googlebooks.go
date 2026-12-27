package metadata

import (
	"context"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/notnedm/bookarr/internal/model"
)

const gbMaxResults = 40

var gbVolumeID = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

type gbVolume struct {
	ID   string `json:"id"`
	Info struct {
		Title         string   `json:"title"`
		Subtitle      string   `json:"subtitle"`
		Authors       []string `json:"authors"`
		Publisher     string   `json:"publisher"`
		PublishedDate string   `json:"publishedDate"`
		Description   string   `json:"description"`
		Identifiers   []struct {
			Type       string `json:"type"`
			Identifier string `json:"identifier"`
		} `json:"industryIdentifiers"`
		PageCount     int      `json:"pageCount"`
		Categories    []string `json:"categories"`
		AverageRating float64  `json:"averageRating"`
		RatingsCount  int      `json:"ratingsCount"`
		ImageLinks    struct {
			Thumbnail      string `json:"thumbnail"`
			SmallThumbnail string `json:"smallThumbnail"`
		} `json:"imageLinks"`
		Language string `json:"language"`
	} `json:"volumeInfo"`
}

// gbCover upgrades a thumbnail link to a larger https image without the page
// curl effect.
func gbCover(link string) string {
	if link == "" {
		return ""
	}
	if rest, ok := strings.CutPrefix(link, "http://"); ok {
		link = "https://" + rest
	}
	link = strings.ReplaceAll(link, "&edge=curl", "")
	return strings.Replace(link, "zoom=1", "zoom=0", 1)
}

func (v *gbVolume) candidate() *candidate {
	i := &v.Info
	if v.ID == "" || i.Title == "" {
		return nil
	}
	link := i.ImageLinks.Thumbnail
	if link == "" {
		link = i.ImageLinks.SmallThumbnail
	}
	langs := normLangs([]string{i.Language})
	w := model.Work{
		ForeignID:     "gb:" + v.ID,
		GoogleID:      v.ID,
		Title:         i.Title,
		Subtitle:      i.Subtitle,
		Description:   plainText(i.Description),
		CoverURL:      gbCover(link),
		Language:      first(langs),
		PublishedDate: normDate(i.PublishedDate),
		Publisher:     i.Publisher,
		PageCount:     i.PageCount,
		Genres:        firstN(i.Categories, maxGenres),
		Rating:        i.AverageRating,
		RatingCount:   i.RatingsCount,
		Sensitive:     IsSensitive(i.Title, i.Categories),
	}
	for _, name := range i.Authors {
		w.Authors = append(w.Authors, model.AuthorRef{Name: name})
	}
	w.Series, w.SeriesPosition = titleSeries(i.Title)
	var isbns []string
	for _, id := range i.Identifiers {
		if strings.HasPrefix(id.Type, "ISBN") {
			isbns = append(isbns, id.Identifier)
		}
	}
	return newCandidate(srcGoogle, w, isbns, langs)
}

func gbKey(v url.Values, cfg Config) string {
	if cfg.GoogleBooksAPIKey != "" {
		v.Set("key", cfg.GoogleBooksAPIKey)
	}
	return v.Encode()
}

func (s *Service) gbSearch(ctx context.Context, cfg Config, q searchQuery) ([]*candidate, error) {
	var terms []string
	switch {
	case q.isbn != "":
		terms = []string{"isbn:" + q.isbn}
	default:
		// Free text stays unqualified so it can name an author too.
		if q.text != "" {
			terms = append(terms, q.text)
		}
		if q.title != "" {
			terms = append(terms, `intitle:"`+strings.ReplaceAll(q.title, `"`, "")+`"`)
		}
		if q.author != "" {
			terms = append(terms, `inauthor:"`+strings.ReplaceAll(q.author, `"`, "")+`"`)
		}
	}
	v := url.Values{
		"q":          {strings.Join(terms, " ")},
		"maxResults": {strconv.Itoa(min(q.limit, gbMaxResults))},
	}
	if len(q.langs) == 1 {
		v.Set("langRestrict", q.langs[0])
	}
	var res struct {
		Items []gbVolume `json:"items"`
	}
	if err := s.fetch(ctx, q.request(cfg.gbBase()+"/volumes?"+gbKey(v, cfg)), &res); err != nil {
		return nil, err
	}
	out := make([]*candidate, 0, len(res.Items))
	for i := range res.Items {
		if c := res.Items[i].candidate(); c != nil {
			out = append(out, c)
		}
	}
	return out, nil
}

func (s *Service) gbVolume(ctx context.Context, cfg Config, id string) (*candidate, error) {
	if !gbVolumeID.MatchString(id) {
		return nil, ErrNotFound
	}
	u := cfg.gbBase() + "/volumes/" + id
	if q := gbKey(url.Values{}, cfg); q != "" {
		u += "?" + q
	}
	var v gbVolume
	if err := s.fetch(ctx, request{url: u, class: classWork}, &v); err != nil {
		return nil, err
	}
	c := v.candidate()
	if c == nil {
		return nil, ErrNotFound
	}
	return c, nil
}
