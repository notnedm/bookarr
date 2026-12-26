package metadata

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/notnedm/bookarr/internal/model"
)

const (
	proseISBN   = "9781423101468"
	graphicISBN = "9780241336786"
)

// identityRoutes is Open Library lumping a graphic novel into a prose work,
// with Hardcover holding both as separate books.
func identityRoutes(title, subtitle string) map[string]http.HandlerFunc {
	const prose = `{"id":58025,"title":"The Battle of the Labyrinth","pages":367,
		"contributions":[{"author":{"name":"Rick Riordan"}}],"editions":[{"isbn_13":"` + proseISBN + `","language":{"code2":"en"}}]}`
	const graphic = `{"id":692228,"title":"The Battle of the Labyrinth","subtitle":"The Graphic Novel","pages":128,
		"contributions":[{"author":{"name":"Rick Riordan"}}],"editions":[{"isbn_13":"` + graphicISBN + `","language":{"code2":"en"}}]}`
	hit := func(id, title, subtitle, isbn, pages string) string {
		return `{"document":{"id":"` + id + `","title":"` + title + `","subtitle":"` + subtitle + `",
			"author_names":["Rick Riordan"],"isbns":["` + isbn + `"],"pages":` + pages + `}}`
	}
	return map[string]http.HandlerFunc{
		"GET /ol/works/OL1W.json": serveJSON(`{"title":"` + title + `","subtitle":"` + subtitle + `",
			"subjects":["series:Percy_Jackson_and_the_Olympians"],"authors":[{"author":{"key":"/authors/OL1A"}}]}`),
		// The graphic edition is the more complete one and comes first.
		"GET /ol/works/OL1W/editions.json": serveJSON(`{"entries":[
			{"title":"Battle of the Labyrinth","subtitle":"The Graphic Novel","isbn_13":["` + graphicISBN + `"],
				"number_of_pages":128,"publishers":["Puffin"],"languages":[{"key":"/languages/eng"}]},
			{"title":"The Battle of the Labyrinth","isbn_13":["` + proseISBN + `"],"languages":[{"key":"/languages/eng"}]}]}`),
		"GET /ol/authors/OL1A.json": serveJSON(`{"name":"Rick Riordan"}`),
		"POST /hc": func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			switch q := string(body); {
			case strings.Contains(q, `"id":58025`):
				io.WriteString(w, `{"data":{"books":[`+prose+`]}}`)
			case strings.Contains(q, `"id":692228`):
				io.WriteString(w, `{"data":{"books":[`+graphic+`]}}`)
			default:
				// Search ranks the graphic novel first.
				io.WriteString(w, `{"data":{"search":{"results":{"hits":[`+
					hit("692228", "The Battle of the Labyrinth", "The Graphic Novel", graphicISBN, "128")+`,`+
					hit("58025", "The Battle of the Labyrinth", "", proseISBN, "367")+`]}}}}`)
			}
		},
	}
}

var olAndHardcover = Config{EnableOpenLibrary: true, EnableHardcover: true, HardcoverAPIKey: "k"}

func TestGetSkipsGraphicNovelEditions(t *testing.T) {
	s := newTestService(t, olAndHardcover, identityRoutes("The Battle of the Labyrinth", "Battle of the Labyrinth"))
	w, err := s.Get(context.Background(), "ol:OL1W")
	if err != nil {
		t.Fatal(err)
	}
	if w.HardcoverID != "58025" || w.ISBN13 != proseISBN || w.PageCount != 367 || w.Subtitle != "" {
		t.Errorf("work = %+v", w)
	}
}

func TestGetPinned(t *testing.T) {
	routes := identityRoutes("The Battle of the Labyrinth", "")
	ctx := context.Background()
	s := newTestService(t, olAndHardcover, routes)

	// A pin beats whatever a search would answer.
	routes2 := identityRoutes("The Battle of the Labyrinth", "")
	search := routes2["POST /hc"]
	routes2["POST /hc"] = func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(body), `"id":58025`) {
			t.Errorf("pinned provider was searched: %s", body)
		}
		r.Body = io.NopCloser(strings.NewReader(string(body)))
		search(w, r)
	}
	pinned := newTestService(t, olAndHardcover, routes2)
	w, err := pinned.GetPinned(ctx, "ol:OL1W", model.ProviderIDs{OpenLibraryID: "OL1W", HardcoverID: "58025"})
	if err != nil || w.HardcoverID != "58025" || w.PageCount != 367 {
		t.Fatalf("pinned = %+v, %v", w, err)
	}

	// A stored graphic novel id does not survive a refresh of the prose work.
	w, err = s.GetPinned(ctx, "ol:OL1W", model.ProviderIDs{HardcoverID: "692228"})
	if err != nil || w.HardcoverID != "58025" {
		t.Fatalf("stale pin = %+v, %v", w, err)
	}
}

func TestGetTitleFromSubtitle(t *testing.T) {
	s := newTestService(t, Config{EnableOpenLibrary: true}, identityRoutes("Percy Jackson", "Sea of Monsters"))
	w, err := s.Get(context.Background(), "ol:OL1W")
	if err != nil {
		t.Fatal(err)
	}
	if w.Title != "Sea of Monsters" || w.Subtitle != "" {
		t.Errorf("title = %q / %q", w.Title, w.Subtitle)
	}
}

func TestGetTranslatedTitle(t *testing.T) {
	for _, tc := range []struct{ original, language, want string }{
		{"鬼滅の刃 1", "jpn", "Demon Slayer"},
		{"Kimetsu no Yaiba 1", "jpn", "Demon Slayer"},
		// An English original keeps the work's title over an edition's.
		{"Kimetsu no Yaiba 1", "eng", "Kimetsu no Yaiba 1"},
	} {
		s := newTestService(t, Config{EnableOpenLibrary: true}, map[string]http.HandlerFunc{
			"GET /ol/works/OL1W.json": serveJSON(`{"title":"` + tc.original + `"}`),
			"GET /ol/works/OL1W/editions.json": serveJSON(`{"entries":[
				{"title":"` + tc.original + `","languages":[{"key":"/languages/` + tc.language + `"}]},
				{"title":"Demon Slayer","isbn_13":["9781974700523"],"languages":[{"key":"/languages/eng"}]}]}`),
		})
		w, err := s.Get(context.Background(), "ol:OL1W")
		if err != nil {
			t.Fatal(err)
		}
		if w.Title != tc.want {
			t.Errorf("%s (%s): title = %q, want %q", tc.original, tc.language, w.Title, tc.want)
		}
	}
}

func TestCleanTitle(t *testing.T) {
	for _, tc := range []struct{ title, subtitle, series, wantTitle, wantSubtitle string }{
		{"The Last Olympian", "The Last Olympian", "", "The Last Olympian", ""},
		{"The Titan's Curse", "Book Three", "", "The Titan's Curse", ""},
		{"Harry Potter", "and the Chamber of Secrets", "Harry Potter", "Harry Potter", "and the Chamber of Secrets"},
		{"Gilead", "A Novel", "Gilead", "Gilead", "A Novel"},
		{"Mistborn", "The Final Empire", "The Mistborn Saga", "The Final Empire", ""},
		{"Dune", "Messiah", "Duneland", "Dune", "Messiah"},
	} {
		w := model.Work{Title: tc.title, Subtitle: tc.subtitle, Series: tc.series}
		cleanTitle(&w)
		if w.Title != tc.wantTitle || w.Subtitle != tc.wantSubtitle {
			t.Errorf("%q/%q = %q/%q", tc.title, tc.subtitle, w.Title, w.Subtitle)
		}
	}
}

func TestOmnibusNotMerged(t *testing.T) {
	book := func(src source, subtitle string) *candidate {
		return newCandidate(src, model.Work{Title: "The Lightning Thief", Subtitle: subtitle,
			Authors: []model.AuthorRef{{Name: "Rick Riordan"}}}, []string{proseISBN}, nil)
	}
	var m merger
	m.add(book(srcOpenLibrary, ""))
	m.add(book(srcGoogle, "Lighting Thief / Sea of Monsters / Titan's Curse"))
	if len(m.clusters) != 2 {
		t.Fatalf("clusters = %d", len(m.clusters))
	}
	if w := m.clusters[0].work(); w.Subtitle != "" {
		t.Errorf("subtitle = %q", w.Subtitle)
	}
}
