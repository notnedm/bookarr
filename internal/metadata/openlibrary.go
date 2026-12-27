package metadata

import (
	"context"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/notnedm/bookarr/internal/model"
)

const (
	olFields      = "key,title,subtitle,author_name,author_key,cover_i,first_publish_year,language,isbn,publisher,number_of_pages_median,subject,ratings_average,ratings_count"
	olMaxLimit    = 100
	olAuthorWorks = 100
	olEditions    = 50
	olMaxAuthors  = 5
	maxGenres     = 10
)

var (
	olWorkID   = regexp.MustCompile(`^OL\d+W$`)
	olAuthorID = regexp.MustCompile(`^OL\d+A$`)
)

// olDoc covers the work records of search, trending, subject and author-works
// responses, which name the same data differently.
type olDoc struct {
	Key        string   `json:"key"`
	Title      string   `json:"title"`
	Subtitle   string   `json:"subtitle"`
	AuthorName []string `json:"author_name"`
	AuthorKey  []string `json:"author_key"`
	Authors    []struct {
		Key  string `json:"key"`
		Name string `json:"name"`
	} `json:"authors"` // subjects
	CoverI           int      `json:"cover_i"`
	CoverID          int      `json:"cover_id"` // subjects
	Covers           []int    `json:"covers"`   // author works
	FirstPublishYear int      `json:"first_publish_year"`
	FirstPublishDate string   `json:"first_publish_date"`
	Language         []string `json:"language"`
	ISBN             []string `json:"isbn"`
	Publisher        []string `json:"publisher"`
	Pages            int      `json:"number_of_pages_median"`
	Subject          []string `json:"subject"`
	Subjects         []string `json:"subjects"` // author works
	RatingsAverage   float64  `json:"ratings_average"`
	RatingsCount     int      `json:"ratings_count"`
}

// olCover is the URL of a cover (kind "b") or author photo ("a") on the covers
// host.
func olCover(covers, kind string, id int) string {
	if id <= 0 {
		return ""
	}
	return covers + "/" + kind + "/id/" + strconv.Itoa(id) + "-L.jpg"
}

// candidate maps d; want picks the displayed language of multi-language works.
func (d *olDoc) candidate(covers string, want []string) *candidate {
	id := path.Base(d.Key)
	if !olWorkID.MatchString(id) || d.Title == "" {
		return nil
	}
	langs := normLangs(d.Language)
	w := model.Work{
		ForeignID:     "ol:" + id,
		OpenLibraryID: id,
		Title:         d.Title,
		Subtitle:      d.Subtitle,
		Language:      pickLanguage(langs, want),
		Publisher:     first(d.Publisher),
		PageCount:     d.Pages,
		Genres:        firstN(d.Subject, maxGenres),
		Rating:        d.RatingsAverage,
		RatingCount:   d.RatingsCount,
		PublishedDate: normDate(d.FirstPublishDate),
		CoverURL:      olCover(covers, "b", max(d.CoverI, d.CoverID, first(d.Covers))),
		Sensitive:     IsSensitive(d.Title, d.Subject) || IsSensitive(d.Title, d.Subjects),
	}
	if d.FirstPublishYear > 0 {
		w.PublishedDate = strconv.Itoa(d.FirstPublishYear)
	}
	if w.Genres == nil {
		w.Genres = firstN(d.Subjects, maxGenres)
	}
	for i, name := range d.AuthorName {
		ref := model.AuthorRef{Name: name}
		if i < len(d.AuthorKey) {
			ref.ForeignID = "ol:" + d.AuthorKey[i]
		}
		w.Authors = append(w.Authors, ref)
	}
	if len(w.Authors) == 0 {
		for _, a := range d.Authors {
			ref := model.AuthorRef{Name: a.Name}
			if a.Key != "" {
				ref.ForeignID = "ol:" + path.Base(a.Key)
			}
			w.Authors = append(w.Authors, ref)
		}
	}
	return newCandidate(srcOpenLibrary, w, d.ISBN, langs)
}

// olWorks maps docs, dropping those outside the language filter.
func olWorks(covers string, docs []olDoc, want []string) []model.Work {
	works := make([]model.Work, 0, len(docs))
	for i := range docs {
		if c := docs[i].candidate(covers, want); c != nil && languageAllowed(c.langs, want) {
			works = append(works, c.w)
		}
	}
	return works
}

// olQuery runs /search.json with the given match parameters.
func (s *Service) olQuery(ctx context.Context, v url.Values, langs []string, limit, offset int, q searchQuery) ([]olDoc, error) {
	v.Set("fields", olFields)
	v.Set("limit", strconv.Itoa(min(limit, olMaxLimit)))
	if offset > 0 {
		v.Set("offset", strconv.Itoa(offset))
	}
	// The parameter takes one language; several are filtered locally.
	if len(langs) == 1 {
		if code := marcCode(langs[0]); code != "" {
			v.Set("language", code)
		}
	}
	var res struct {
		Docs []olDoc `json:"docs"`
	}
	err := s.fetch(ctx, q.request(s.config().olBase()+"/search.json?"+v.Encode()), &res)
	return res.Docs, err
}

func (s *Service) olSearch(ctx context.Context, cfg Config, q searchQuery) ([]*candidate, error) {
	v := url.Values{}
	set := func(k, val string) {
		if val != "" {
			v.Set(k, val)
		}
	}
	if q.isbn != "" {
		v.Set("isbn", q.isbn)
	} else {
		set("q", q.text)
		set("title", q.title)
		set("author", q.author)
	}
	docs, err := s.olQuery(ctx, v, q.langs, q.limit, 0, q)
	if err != nil {
		return nil, err
	}
	out := make([]*candidate, 0, len(docs))
	for i := range docs {
		if c := docs[i].candidate(cfg.olCovers(), q.langs); c != nil {
			out = append(out, c)
		}
	}
	return out, nil
}

func (s *Service) olTrending(ctx context.Context, langs []string, page, limit int) ([]model.Work, error) {
	v := url.Values{"page": {strconv.Itoa(page)}, "limit": {strconv.Itoa(limit)}, "fields": {olFields}}
	var res struct {
		Works []olDoc `json:"works"`
	}
	cfg := s.config()
	if err := s.fetch(ctx, request{url: cfg.olBase() + "/trending/daily.json?" + v.Encode(), class: classTrending}, &res); err != nil {
		return nil, err
	}
	return olWorks(cfg.olCovers(), res.Works, langs), nil
}

// olSubject lists a subject. The subjects API carries no languages, so a
// filtered listing goes through search instead.
func (s *Service) olSubject(ctx context.Context, slug string, langs []string, page, limit int) ([]model.Work, error) {
	offset := (page - 1) * limit
	if len(langs) > 0 {
		v := url.Values{"q": {`subject_key:"` + slug + `"`}, "sort": {"editions"}}
		docs, err := s.olQuery(ctx, v, langs, limit, offset, searchQuery{class: classSubject})
		if err != nil {
			return nil, err
		}
		return olWorks(s.config().olCovers(), docs, langs), nil
	}
	v := url.Values{"limit": {strconv.Itoa(limit)}, "offset": {strconv.Itoa(offset)}}
	var res struct {
		Works []olDoc `json:"works"`
	}
	cfg := s.config()
	u := cfg.olBase() + "/subjects/" + url.PathEscape(slug) + ".json?" + v.Encode()
	if err := s.fetch(ctx, request{url: u, class: classSubject}, &res); err != nil {
		return nil, err
	}
	return olWorks(cfg.olCovers(), res.Works, nil), nil
}

type olKey struct {
	Key string `json:"key"`
}

type olRecord struct {
	Type     olKey  `json:"type"`
	Location string `json:"location"` // redirect target
}

// follow reports the ID a redirected record points to, or ErrNotFound for
// deleted records.
func (r olRecord) follow() (string, error) {
	switch r.Type.Key {
	case "/type/redirect":
		return path.Base(r.Location), nil
	case "/type/delete":
		return "", ErrNotFound
	}
	return "", nil
}

type olWorkRecord struct {
	olRecord
	Title            string    `json:"title"`
	Subtitle         string    `json:"subtitle"`
	Description      textValue `json:"description"`
	Covers           []int     `json:"covers"`
	Subjects         []string  `json:"subjects"`
	FirstPublishDate string    `json:"first_publish_date"`
	Authors          []struct {
		Author olKey `json:"author"`
	} `json:"authors"`
}

type olEdition struct {
	Title       string   `json:"title"`
	Subtitle    string   `json:"subtitle"`
	Physical    string   `json:"physical_format"`
	ISBN13      []string `json:"isbn_13"`
	ISBN10      []string `json:"isbn_10"`
	Publishers  []string `json:"publishers"`
	Pages       int      `json:"number_of_pages"`
	Languages   []olKey  `json:"languages"`
	PublishDate string   `json:"publish_date"`
	Series      []string `json:"series"`
}

type olAuthorRecord struct {
	olRecord
	Name      string    `json:"name"`
	Bio       textValue `json:"bio"`
	Photos    []int     `json:"photos"`
	BirthDate string    `json:"birth_date"`
	DeathDate string    `json:"death_date"`
}

func (s *Service) olAuthorRecord(ctx context.Context, id string) (string, olAuthorRecord, error) {
	for redirected := false; ; redirected = true {
		var a olAuthorRecord
		if !olAuthorID.MatchString(id) {
			return "", a, ErrNotFound
		}
		if err := s.fetch(ctx, request{url: s.config().olBase() + "/authors/" + id + ".json", class: classAuthor}, &a); err != nil {
			return "", a, err
		}
		next, err := a.follow()
		if err != nil || (next != "" && redirected) {
			return "", a, ErrNotFound
		}
		if next == "" {
			return id, a, nil
		}
		id = next
	}
}

// olWork builds the full Open Library record from the work, its editions and
// its authors.
func (s *Service) olWork(ctx context.Context, id string) (*candidate, error) {
	var rec olWorkRecord
	for redirected := false; ; redirected = true {
		if !olWorkID.MatchString(id) {
			return nil, ErrNotFound
		}
		rec = olWorkRecord{}
		if err := s.fetch(ctx, request{url: s.config().olBase() + "/works/" + id + ".json", class: classWork}, &rec); err != nil {
			return nil, err
		}
		next, err := rec.follow()
		if err != nil || (next != "" && redirected) {
			return nil, ErrNotFound
		}
		if next == "" {
			break
		}
		id = next
	}
	if rec.Title == "" {
		return nil, ErrNotFound
	}

	refs := firstN(rec.Authors, olMaxAuthors)
	authors := make([]model.AuthorRef, len(refs))
	var (
		editions struct {
			Entries []olEdition `json:"entries"`
		}
		wg sync.WaitGroup
	)
	wg.Add(1 + len(refs))
	go func() {
		defer wg.Done()
		u := s.config().olBase() + "/works/" + id + "/editions.json?limit=" + strconv.Itoa(olEditions)
		if err := s.fetch(ctx, request{url: u, class: classWork}, &editions); err != nil {
			s.logger.Warn("open library editions lookup failed", "work", id, "error", err)
		}
	}()
	for i, ref := range refs {
		go func() {
			defer wg.Done()
			authorID, a, err := s.olAuthorRecord(ctx, path.Base(ref.Author.Key))
			if err != nil {
				s.logger.Warn("open library author lookup failed", "author", ref.Author.Key, "error", err)
				return
			}
			authors[i] = model.AuthorRef{ForeignID: "ol:" + authorID, Name: a.Name}
		}()
	}
	wg.Wait()

	w := model.Work{
		ForeignID:     "ol:" + id,
		OpenLibraryID: id,
		Title:         rec.Title,
		Subtitle:      rec.Subtitle,
		Description:   strings.TrimSpace(string(rec.Description)),
		CoverURL:      olCover(s.config().olCovers(), "b", first(rec.Covers)),
		PublishedDate: normDate(rec.FirstPublishDate),
		Sensitive:     IsSensitive(rec.Title, rec.Subjects),
	}
	// "series:<name>" subjects are Open Library's series tags, not genres.
	for _, subject := range rec.Subjects {
		if tag, ok := strings.CutPrefix(subject, "series:"); ok {
			fill(&w.Series, strings.TrimSpace(strings.ReplaceAll(tag, "_", " ")))
		} else if len(w.Genres) < maxGenres {
			w.Genres = append(w.Genres, subject)
		}
	}
	for _, a := range authors {
		if a.Name != "" {
			w.Authors = append(w.Authors, a)
		}
	}

	var (
		isbns, langs []string
		best         *olEdition
		bestScore    = -1
		earliest     string
		// Which editions carry the work's title, to tell a translated one.
		inEnglish, inOther bool
	)
	format := FormatOf(w.Title, w.Subtitle, w.Series)
	for i := range editions.Entries {
		e := &editions.Entries[i]
		// Open Library files adaptations and omnibuses under the plain work;
		// nothing of theirs belongs to it. A series statement only counts
		// for adaptations: publishers name plain series "collections".
		marker := FormatOf(e.Title, e.Subtitle+" "+e.Physical, "")
		if marker == "" && FormatOf("", "", strings.Join(e.Series, " ")) == formatGraphic {
			marker = formatGraphic
		}
		if marker != "" && marker != format {
			continue
		}
		isbns = append(append(isbns, e.ISBN13...), e.ISBN10...)
		var own []string
		for _, l := range e.Languages {
			own = append(own, normLang(l.Key))
		}
		langs = append(langs, own...)
		if title := " " + normalize(e.Title) + " "; first(own) == "en" {
			inEnglish = inEnglish || strings.Contains(title, " "+normalize(rec.Title)+" ")
		} else if first(own) != "" {
			inOther = inOther || title == " "+normalize(rec.Title)+" "
		}
		// Only numbered statements: unnumbered ones are often publisher series.
		for _, label := range e.Series {
			name, position := parseSeriesLabel(label)
			if name == "" {
				continue
			}
			if w.Series == "" {
				w.Series, w.SeriesPosition = name, position
			} else if w.SeriesPosition == "" && seriesKey(name) == seriesKey(w.Series) {
				w.SeriesPosition = position
			}
		}
		if y := year.FindString(e.PublishDate); y != "" && (earliest == "" || y < earliest) {
			earliest = y
		}
		// The representative edition: English, then most complete.
		score := 0
		if first(own) == "en" {
			score += 8
		}
		if len(e.ISBN13) > 0 {
			score += 4
		}
		if len(e.Publishers) > 0 {
			score += 2
		}
		if e.Pages > 0 {
			score++
		}
		if score > bestScore {
			best, bestScore = e, score
		}
	}
	langs = normLangs(langs)
	w.Language = pickLanguage(langs, nil)
	fill(&w.PublishedDate, earliest)
	if best != nil {
		// Translated works are filed under the original title; the English
		// edition names the book.
		if best.Title != "" && len(best.Languages) > 0 && normLang(best.Languages[0].Key) == "en" &&
			(mostlyNonLatin(rec.Title) || inOther && !inEnglish) {
			w.Title, w.Subtitle = best.Title, best.Subtitle
		}
		w.Publisher = first(best.Publishers)
		w.PageCount = best.Pages
		for _, raw := range append(append([]string{}, best.ISBN13...), best.ISBN10...) {
			isbn10, isbn13 := parseISBN(raw)
			fill(&w.ISBN13, isbn13)
			fill(&w.ISBN10, isbn10)
		}
	}
	// Before matching, so other providers are asked for the book's own title.
	cleanTitle(&w)
	return newCandidate(srcOpenLibrary, w, isbns, langs), nil
}

func (s *Service) olAuthorDetail(ctx context.Context, id string, langs []string) (*model.AuthorDetail, error) {
	id, rec, err := s.olAuthorRecord(ctx, id)
	if err != nil {
		return nil, err
	}
	out := &model.AuthorDetail{
		ForeignID: "ol:" + id,
		Name:      rec.Name,
		Bio:       strings.TrimSpace(string(rec.Bio)),
		ImageURL:  olCover(s.config().olCovers(), "a", first(rec.Photos)),
		BirthDate: rec.BirthDate,
		DeathDate: rec.DeathDate,
	}
	// Author works carry no languages, so a filtered listing goes through
	// search instead.
	if len(langs) > 0 {
		v := url.Values{"q": {"author_key:" + id}, "sort": {"editions"}}
		docs, err := s.olQuery(ctx, v, langs, olAuthorWorks, 0, searchQuery{class: classAuthor})
		if err != nil {
			return nil, err
		}
		out.Works = olWorks(s.config().olCovers(), docs, langs)
		return out, nil
	}
	var res struct {
		Entries []olDoc `json:"entries"`
	}
	cfg := s.config()
	u := cfg.olBase() + "/authors/" + id + "/works.json?limit=" + strconv.Itoa(olAuthorWorks)
	if err := s.fetch(ctx, request{url: u, class: classAuthor}, &res); err != nil {
		return nil, err
	}
	// Entries name authors by key only; this page's author is the known one.
	for i := range res.Entries {
		res.Entries[i].Authors = nil
		res.Entries[i].AuthorName = []string{rec.Name}
		res.Entries[i].AuthorKey = []string{id}
	}
	out.Works = olWorks(cfg.olCovers(), res.Entries, nil)
	return out, nil
}
