package metadata

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/notnedm/bookarr/internal/model"
)

const (
	hcSeriesPrefix      = "hc:series:"
	audibleSeriesPrefix = "audible:series:"
	nameSeriesPrefix    = "name:"

	maxSeriesAuthors  = 5
	maxSeriesChildren = 100
	audibleBatch      = 50
	nameSearchLimit   = 40
)

const hcSeriesQuery = `query Series($id: Int!) {
  series(where: {id: {_eq: $id}}, limit: 1) { name description author { name } }
  books(where: {book_series: {series_id: {_eq: $id}}, canonical_id: {_is_null: true}}, order_by: {users_count: desc}, limit: 200) {
    id title subtitle description release_date release_year pages rating ratings_count compilation
    image { url }
    contributions { author { name } }
    book_series(where: {series_id: {_eq: $id}}) { position }
    editions(limit: 10, order_by: {users_count: desc}) { isbn_10 isbn_13 language { code2 } }
  }
}`

var (
	// seriesLabel matches "Name, #2", "Name ; book 2", "Name Vol. 2".
	seriesLabel = regexp.MustCompile(`(?i)^\s*(.*?[^\s,;:(])[\s,;:]*(?:#|\bbook |\bbk\.? ?|\bvol(?:ume|\.)? ?)\s*(\d+(?:\.\d+)?)\s*$`)
	titleLabel  = regexp.MustCompile(`\(([^()]+)\)\s*$`)
	// boxWords matches, in normalised text, the wording IsOmnibus goes by.
	boxWords = regexp.MustCompile(`\b(box(ed)? set|boxset|omnibus|(trilogy|quartet) box(ed)?)\b`)
	// positionRange marks box sets listed inside their own series.
	positionRange = regexp.MustCompile(`^\s*\d+(\.\d+)?\s*[-–,&]\s*\d+`)
	// seriesNoise is the wording around a series name, in normalised text.
	seriesNoise = regexp.MustCompile(`\b(trilogy|box set|boxed set|boxset|omnibus|collection|complete|series|saga|edition|paperback|hardcover|ebook|books? \d+( to)?( \d+)?|books)\b`)
)

// parseSeriesLabel splits a series statement carrying an explicit number.
func parseSeriesLabel(label string) (name, position string) {
	m := seriesLabel.FindStringSubmatch(label)
	if m == nil {
		return "", ""
	}
	return m[1], normPosition(m[2])
}

// titleSeries reads a trailing "(Series, #1)" marker.
func titleSeries(title string) (name, position string) {
	m := titleLabel.FindStringSubmatch(title)
	if m == nil {
		return "", ""
	}
	return parseSeriesLabel(m[1])
}

// normPosition writes numeric positions canonically ("1.0" → "1").
func normPosition(s string) string {
	if f, ok := positionNumber(s); ok {
		return strconv.FormatFloat(f, 'f', -1, 64)
	}
	return strings.TrimSpace(s)
}

func positionNumber(s string) (float64, bool) {
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	return f, err == nil
}

// seriesKey is the loose form of a series name used to compare spellings.
func seriesKey(name string) string {
	base := strings.TrimPrefix(normalize(name), "the ")
	if k := strings.Join(strings.Fields(seriesNoise.ReplaceAllString(base, " ")), " "); k != "" {
		return k
	}
	return base // a series called "Saga" or "The Collection"
}

// setSeriesID gives a work with a series but no provider ID the "name:" form.
func setSeriesID(w *model.Work) {
	if w.Series == "" {
		w.SeriesPosition, w.SeriesForeignID = "", ""
		return
	}
	if w.SeriesForeignID != "" || len(w.Authors) == 0 {
		return
	}
	name, author := normalize(w.Series), surname(w.Authors[0].Name)
	if name != "" && author != "" {
		w.SeriesForeignID = nameSeriesPrefix + name + "|" + author
	}
}

// Series returns the works of a series ordered by position, deduplicated and
// language-filtered. foreignID is a Work.SeriesForeignID.
func (s *Service) Series(ctx context.Context, foreignID string, languages []string) (*model.SeriesDetail, error) {
	cfg := s.config()
	want := languageFilter(languages)
	var (
		d   *model.SeriesDetail
		err = ErrNotFound
	)
	if id, ok := strings.CutPrefix(foreignID, hcSeriesPrefix); ok {
		d, err = s.hcSeries(ctx, cfg, id, want)
	} else if asin, ok := strings.CutPrefix(foreignID, audibleSeriesPrefix); ok {
		d, err = s.audibleSeries(ctx, cfg, asin, want)
	} else if rest, ok := strings.CutPrefix(foreignID, nameSeriesPrefix); ok {
		d, err = s.nameSeries(ctx, cfg, rest, want)
	}
	if err != nil {
		return nil, fmt.Errorf("metadata: series %s: %w", foreignID, err)
	}
	d.ForeignID = foreignID
	d.Works = orderSeries(d.Works)
	if len(d.Works) == 0 {
		return nil, fmt.Errorf("metadata: series %s: %w", foreignID, ErrNotFound)
	}
	for i := range d.Works {
		d.Works[i].SeriesForeignID = foreignID
		if d.Works[i].Series == "" {
			d.Works[i].Series = d.Name
		}
	}
	if d.Authors == nil {
		d.Authors = seriesAuthors(d.Works)
	}
	return d, nil
}

// IsOmnibus tells whether the wording of a record says it holds several books of
// a series; such a record is never a member of one. It is narrower than
// FormatOf: a "collection" of stories or poems is a book of its own.
func IsOmnibus(title, subtitle string) bool {
	for _, s := range []string{title, subtitle} {
		if strings.Contains(s, " / ") || bookRange.MatchString(s) {
			return true
		}
	}
	return boxWords.MatchString(normalize(title + " " + subtitle))
}

// orderSeries keeps the first work of every position and title (works arrive in
// preference order), drops box sets and other omnibus records, and sorts numbered works first.
func orderSeries(works []model.Work) []model.Work {
	positions := make(map[float64]bool, len(works))
	titles := make(map[string]bool, len(works))
	out := make([]model.Work, 0, len(works))
	for _, w := range works {
		if positionRange.MatchString(w.SeriesPosition) || IsOmnibus(w.Title, w.Subtitle) {
			continue
		}
		main, _ := splitTitle(w.Title, w.Subtitle)
		title := normalize(main)
		pos, numbered := positionNumber(w.SeriesPosition)
		if titles[title] || numbered && positions[pos] {
			continue
		}
		titles[title] = true
		if numbered {
			positions[pos] = true
		}
		out = append(out, w)
	}
	slices.SortStableFunc(out, func(a, b model.Work) int {
		x, xok := positionNumber(a.SeriesPosition)
		y, yok := positionNumber(b.SeriesPosition)
		switch {
		case xok != yok:
			if xok {
				return -1
			}
			return 1
		case x != y:
			return cmp.Compare(x, y)
		}
		return strings.Compare(a.Title, b.Title)
	})
	return out
}

// seriesAuthors lists the distinct first authors of works.
func seriesAuthors(works []model.Work) []model.AuthorRef {
	out := []model.AuthorRef{}
	for _, w := range works {
		if len(w.Authors) == 0 || len(out) == maxSeriesAuthors {
			continue
		}
		a := w.Authors[0]
		if !slices.ContainsFunc(out, func(o model.AuthorRef) bool { return normalize(o.Name) == normalize(a.Name) }) {
			out = append(out, a)
		}
	}
	return out
}

func (s *Service) hcSeries(ctx context.Context, cfg Config, id string, want []string) (*model.SeriesDetail, error) {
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
			Series []struct {
				Name        string `json:"name"`
				Description string `json:"description"`
				Author      *struct {
					Name string `json:"name"`
				} `json:"author"`
			} `json:"series"`
			Books []struct {
				hcBookRow
				ID          json.Number `json:"id"`
				Compilation bool        `json:"compilation"`
			} `json:"books"`
		} `json:"data"`
	}
	if err := s.hcPost(ctx, cfg, hcSeriesQuery, map[string]any{"id": n}, searchQuery{class: classSeries}, &res); err != nil {
		return nil, err
	}
	if len(res.Data.Series) == 0 {
		return nil, ErrNotFound
	}
	info := res.Data.Series[0]
	d := &model.SeriesDetail{Name: info.Name, Description: plainText(info.Description)}
	if info.Author != nil && info.Author.Name != "" {
		d.Authors = []model.AuthorRef{{Name: info.Author.Name}}
	}
	for i := range res.Data.Books {
		b := &res.Data.Books[i]
		if b.Compilation || b.ID == "" || b.Title == "" {
			continue
		}
		c := b.candidate(b.ID.String(), want)
		if !languageAllowed(c.langs, want) {
			continue
		}
		// book_series is restricted to this series by the query.
		c.w.Series, c.w.SeriesPosition = info.Name, ""
		if len(b.BookSeries) > 0 {
			c.w.SeriesPosition = normPosition(b.BookSeries[0].Position.String())
		}
		d.Works = append(d.Works, c.w)
	}
	return d, nil
}

// audibleSeries reads the series product's children, then their details.
func (s *Service) audibleSeries(ctx context.Context, cfg Config, asin string, want []string) (*model.SeriesDetail, error) {
	if !asinPattern.MatchString(asin) {
		return nil, ErrNotFound
	}
	var res struct {
		Product audibleProduct `json:"product"`
	}
	u := s.audibleURL(cfg, "/"+asin, url.Values{"response_groups": {"relationships,product_attrs,product_desc"}})
	if err := s.fetch(ctx, request{url: u, class: classSeries}, &res); err != nil {
		return nil, err
	}
	p := &res.Product
	if p.Title == "" {
		return nil, ErrNotFound
	}
	sequence := map[string]string{}
	var children []string
	for _, r := range p.Relationships {
		if r.To != "child" || r.Type != "series" || !asinPattern.MatchString(r.ASIN) || len(children) == maxSeriesChildren {
			continue
		}
		if _, ok := sequence[r.ASIN]; ok || positionRange.MatchString(r.Sequence) {
			continue
		}
		sequence[r.ASIN] = r.Sequence
		children = append(children, r.ASIN)
	}

	var found []*candidate
	for batch := range slices.Chunk(children, audibleBatch) {
		var page struct {
			Products []audibleProduct `json:"products"`
		}
		v := url.Values{"asins": {strings.Join(batch, ",")}, "num_results": {strconv.Itoa(audibleBatch)}}
		if err := s.fetch(ctx, request{url: s.audibleURL(cfg, "", v), class: classSeries}, &page); err != nil {
			return nil, err
		}
		for i := range page.Products {
			c := page.Products[i].candidate()
			if c == nil || !languageAllowed(c.langs, want) {
				continue
			}
			c.w.Series, c.w.SeriesPosition = p.Title, normPosition(sequence[page.Products[i].ASIN])
			found = append(found, c)
		}
	}
	// Unabridged editions win their position.
	slices.SortStableFunc(found, func(a, b *candidate) int {
		if a.w.Audiobook.Abridged == b.w.Audiobook.Abridged {
			return 0
		}
		if a.w.Audiobook.Abridged {
			return 1
		}
		return -1
	})
	d := &model.SeriesDetail{Name: p.Title, Description: plainText(p.Summary)}
	for _, c := range found {
		d.Works = append(d.Works, c.w)
	}
	return d, nil
}

// nameSeries finds a series no provider identifies: rest is "<name>|<surname>".
func (s *Service) nameSeries(ctx context.Context, cfg Config, rest string, want []string) (*model.SeriesDetail, error) {
	name, author, ok := strings.Cut(rest, "|")
	key := seriesKey(name)
	author = normalize(author)
	if !ok || key == "" || author == "" {
		return nil, ErrNotFound
	}
	clusters, err := s.searchClusters(ctx, cfg, searchQuery{
		text: name, author: author, langs: want, limit: nameSearchLimit, class: classSeries,
	})
	if err != nil {
		return nil, err
	}
	d := &model.SeriesDetail{}
	for _, cl := range clusters {
		// Precedence may have picked another of the book's series for the
		// merged work; the member naming this one supplies the position.
		var member *candidate
		for _, m := range cl.members {
			if seriesKey(m.w.Series) == key && (member == nil || member.w.SeriesPosition == "") {
				member = m
			}
		}
		if member == nil {
			continue
		}
		w := cl.work()
		if !slices.ContainsFunc(w.Authors, func(a model.AuthorRef) bool { return surname(a.Name) == author }) {
			continue
		}
		w.Series, w.SeriesPosition = member.w.Series, normPosition(member.w.SeriesPosition)
		if d.Name == "" {
			d.Name = w.Series
		}
		d.Works = append(d.Works, w)
	}
	return d, nil
}
