package metadata

import (
	"context"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/notnedm/bookarr/internal/model"
)

const (
	audibleResults = 10
	audibleGroups  = "contributors,product_attrs,product_desc,media,series"
)

var (
	asinPattern = regexp.MustCompile(`^[A-Z0-9]{10}$`)

	audibleTLDs = map[string]string{
		"us": "com", "uk": "co.uk", "ca": "ca", "au": "com.au", "de": "de",
		"fr": "fr", "it": "it", "es": "es", "in": "in", "jp": "co.jp",
	}
)

type audibleName struct {
	Name string `json:"name"`
}

type audibleProduct struct {
	ASIN      string            `json:"asin"`
	Title     string            `json:"title"`
	Subtitle  string            `json:"subtitle"`
	Authors   []audibleName     `json:"authors"`
	Narrators []audibleName     `json:"narrators"`
	Minutes   int               `json:"runtime_length_min"`
	Images    map[string]string `json:"product_images"`
	Publisher string            `json:"publisher_name"`
	Released  string            `json:"release_date"`
	Language  string            `json:"language"`
	Format    string            `json:"format_type"`
	Summary   string            `json:"publisher_summary"`
	Blurb     string            `json:"merchandising_summary"`
	Series    []struct {
		ASIN     string `json:"asin"`
		Title    string `json:"title"`
		Sequence string `json:"sequence"`
	} `json:"series"`
	Relationships []struct { // series products
		ASIN     string `json:"asin"`
		To       string `json:"relationship_to_product"`
		Type     string `json:"relationship_type"`
		Sequence string `json:"sequence"`
	} `json:"relationships"`
}

func (p *audibleProduct) candidate() *candidate {
	if p.ASIN == "" || p.Title == "" {
		return nil
	}
	langs := normLangs([]string{p.Language})
	info := &model.AudiobookInfo{
		ASIN:            p.ASIN,
		Narrators:       make([]string, 0, len(p.Narrators)),
		DurationSeconds: p.Minutes * 60,
		CoverURL:        p.Images["500"],
		Publisher:       p.Publisher,
		ReleaseDate:     normDate(p.Released),
		Language:        first(langs),
		Abridged:        strings.EqualFold(p.Format, "abridged"),
	}
	for _, n := range p.Narrators {
		info.Narrators = append(info.Narrators, n.Name)
	}
	description := p.Summary
	if description == "" {
		description = p.Blurb
	}
	w := model.Work{
		ForeignID:     "audible:" + p.ASIN,
		Title:         p.Title,
		Subtitle:      p.Subtitle,
		Description:   plainText(description),
		CoverURL:      info.CoverURL,
		Language:      info.Language,
		PublishedDate: info.ReleaseDate,
		Publisher:     info.Publisher,
		Audiobook:     info,
	}
	for _, a := range p.Authors {
		w.Authors = append(w.Authors, model.AuthorRef{Name: a.Name})
	}
	if len(p.Series) > 0 {
		w.Series, w.SeriesPosition = p.Series[0].Title, normPosition(p.Series[0].Sequence)
		if asinPattern.MatchString(p.Series[0].ASIN) {
			w.SeriesForeignID = audibleSeriesPrefix + p.Series[0].ASIN
		}
	}
	return newCandidate(srcAudible, w, nil, langs)
}

// audibleURL returns the catalog URL for the configured store.
func (s *Service) audibleURL(cfg Config, suffix string, v url.Values) string {
	base := s.audibleBase
	if base == "" {
		tld, ok := audibleTLDs[strings.ToLower(cfg.AudibleRegion)]
		if !ok {
			tld = "com"
		}
		base = "https://api.audible." + tld
	}
	if !v.Has("response_groups") {
		v.Set("response_groups", audibleGroups)
	}
	v.Set("image_sizes", "500")
	return base + "/1.0/catalog/products" + suffix + "?" + v.Encode()
}

func (s *Service) audibleSearch(ctx context.Context, cfg Config, q searchQuery) ([]*candidate, error) {
	v := url.Values{
		"num_results":      {strconv.Itoa(audibleResults)},
		"products_sort_by": {"Relevance"},
	}
	for key, val := range map[string]string{"keywords": q.text, "title": q.title, "author": q.author} {
		if val != "" {
			v.Set(key, val)
		}
	}
	var res struct {
		Products []audibleProduct `json:"products"`
	}
	if err := s.fetch(ctx, q.request(s.audibleURL(cfg, "", v)), &res); err != nil {
		return nil, err
	}
	out := make([]*candidate, 0, len(res.Products))
	for i := range res.Products {
		if c := res.Products[i].candidate(); c != nil {
			out = append(out, c)
		}
	}
	return out, nil
}

func (s *Service) audibleProduct(ctx context.Context, cfg Config, asin string) (*candidate, error) {
	if !asinPattern.MatchString(asin) {
		return nil, ErrNotFound
	}
	var res struct {
		Product audibleProduct `json:"product"`
	}
	if err := s.fetch(ctx, request{url: s.audibleURL(cfg, "/"+asin, url.Values{}), class: classWork}, &res); err != nil {
		return nil, err
	}
	// Unknown ASINs come back as an empty product with status 200.
	c := res.Product.candidate()
	if c == nil {
		return nil, ErrNotFound
	}
	return c, nil
}
