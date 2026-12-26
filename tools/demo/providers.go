package main

import (
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
)

type obj = map[string]any

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// page slices list by the request's limit and either offset or 1-based page.
func page[T any](r *http.Request, list []T) []T {
	limit, err := strconv.Atoi(r.URL.Query().Get("limit"))
	if err != nil || limit <= 0 {
		limit = 20
	}
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	if p, _ := strconv.Atoi(r.URL.Query().Get("page")); p > 1 {
		offset = (p - 1) * limit
	}
	offset = min(max(offset, 0), len(list))
	return list[offset:min(offset+limit, len(list))]
}

// olDoc is a record of the search and trending APIs.
func olDoc(b *book) obj {
	return obj{
		"key": "/works/" + b.workID(), "title": b.title,
		"author_name": []string{b.by.name}, "author_key": []string{b.by.id},
		"cover_i": b.n, "first_publish_year": b.year, "language": []string{"eng"},
		"publisher": []string{b.publisher}, "number_of_pages_median": b.pages, "subject": b.subjects,
		"ratings_average": 3.8 + float64(b.n%10)/10, "ratings_count": 120 + b.n*37,
	}
}

func olDocs(list []*book) []obj {
	out := make([]obj, len(list))
	for i, b := range list {
		out[i] = olDoc(b)
	}
	return out
}

func olWorkRecord(b *book) obj {
	return obj{
		"key": "/works/" + b.workID(), "type": obj{"key": "/type/work"}, "title": b.title,
		"description": b.description, "covers": []int{b.n}, "subjects": b.subjects,
		"first_publish_date": strconv.Itoa(b.year),
		"authors":            []obj{{"author": obj{"key": "/authors/" + b.by.id}}},
	}
}

func findBook(workID string) *book {
	if i := slices.IndexFunc(books, func(b *book) bool { return b.workID() == workID }); i >= 0 {
		return books[i]
	}
	return nil
}

func olSearch(q, title, authorName string) []*book {
	if key, ok := strings.CutPrefix(q, `subject_key:"`); ok {
		key = strings.TrimSuffix(key, `"`)
		return booksWhere(func(b *book) bool {
			return slices.ContainsFunc(b.subjects, func(s string) bool { return subjectSlug(s) == key })
		})
	}
	if id, ok := strings.CutPrefix(q, "author_key:"); ok {
		return booksWhere(func(b *book) bool { return b.by.id == id })
	}
	if q == "" && title == "" && authorName == "" {
		return nil
	}
	return booksWhere(func(b *book) bool { return b.matches(q) && b.matches(title) && b.matches(authorName) })
}

// openLibrary serves the Open Library endpoints Bookarr calls, and the covers.
func openLibrary(mux *http.ServeMux) {
	mux.HandleFunc("GET /ol/search.json", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		var found []*book
		if q.Get("isbn") == "" {
			found = olSearch(q.Get("q"), q.Get("title"), q.Get("author"))
		}
		writeJSON(w, obj{"numFound": len(found), "docs": olDocs(page(r, found))})
	})
	mux.HandleFunc("GET /ol/trending/daily.json", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, obj{"works": olDocs(page(r, trending))})
	})
	mux.HandleFunc("GET /ol/subjects/{file}", func(w http.ResponseWriter, r *http.Request) {
		slug := strings.TrimSuffix(r.PathValue("file"), ".json")
		var works []obj
		for _, b := range page(r, olSearch(`subject_key:"`+slug+`"`, "", "")) {
			works = append(works, obj{
				"key": "/works/" + b.workID(), "title": b.title, "cover_id": b.n, "first_publish_year": b.year,
				"authors": []obj{{"key": "/authors/" + b.by.id, "name": b.by.name}},
			})
		}
		writeJSON(w, obj{"works": works})
	})
	mux.HandleFunc("GET /ol/works/{file}", func(w http.ResponseWriter, r *http.Request) {
		b := findBook(strings.TrimSuffix(r.PathValue("file"), ".json"))
		if b == nil {
			http.NotFound(w, r)
			return
		}
		writeJSON(w, olWorkRecord(b))
	})
	mux.HandleFunc("GET /ol/works/{id}/editions.json", func(w http.ResponseWriter, r *http.Request) {
		b := findBook(r.PathValue("id"))
		if b == nil {
			http.NotFound(w, r)
			return
		}
		writeJSON(w, obj{"entries": []obj{{
			"publishers": []string{b.publisher}, "number_of_pages": b.pages,
			"languages": []obj{{"key": "/languages/eng"}}, "publish_date": strconv.Itoa(b.year),
		}}})
	})
	findAuthor := func(id string) *author {
		if i := slices.IndexFunc(authors, func(a *author) bool { return a.id == id }); i >= 0 {
			return authors[i]
		}
		return nil
	}
	mux.HandleFunc("GET /ol/authors/{file}", func(w http.ResponseWriter, r *http.Request) {
		a := findAuthor(strings.TrimSuffix(r.PathValue("file"), ".json"))
		if a == nil {
			http.NotFound(w, r)
			return
		}
		writeJSON(w, obj{
			"key": "/authors/" + a.id, "type": obj{"key": "/type/author"}, "name": a.name,
			"bio": a.bio, "birth_date": a.born, "death_date": a.died,
		})
	})
	mux.HandleFunc("GET /ol/authors/{id}/works.json", func(w http.ResponseWriter, r *http.Request) {
		var entries []obj
		for _, b := range page(r, booksWhere(func(b *book) bool { return b.by.id == r.PathValue("id") })) {
			entries = append(entries, olWorkRecord(b))
		}
		writeJSON(w, obj{"entries": entries})
	})
	mux.HandleFunc("GET /covers/b/id/{file}", func(w http.ResponseWriter, r *http.Request) {
		n, err := strconv.Atoi(strings.TrimSuffix(r.PathValue("file"), "-L.jpg"))
		if err != nil || n < 1 || n > len(books) {
			http.NotFound(w, r)
			return
		}
		http.ServeFileFS(w, r, covers, "covers/"+books[n-1].slug+".jpg")
	})
}

// audible serves the Audible catalogue API; coversURL is where its images are.
func audible(mux *http.ServeMux, coversURL string) {
	product := func(b *book) obj {
		p := obj{
			"asin": b.asin(), "title": b.title, "authors": []obj{{"name": b.by.name}},
			"narrators": []obj{{"name": b.narrator()}}, "runtime_length_min": b.minutes,
			"product_images": obj{"500": coversURL + "/b/id/" + strconv.Itoa(b.n) + "-L.jpg"},
			"publisher_name": "Public Domain Audio", "release_date": "2019-03-12", "language": "english",
			"format_type": "unabridged", "publisher_summary": b.description,
		}
		if b.series != nil {
			p["series"] = []obj{{"asin": b.series.asin, "title": b.series.name, "sequence": strconv.Itoa(b.position)}}
		}
		return p
	}
	mux.HandleFunc("GET /audible/1.0/catalog/products", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		var found []*book
		switch asins := q.Get("asins"); {
		case asins != "":
			wanted := strings.Split(asins, ",")
			found = booksWhere(func(b *book) bool { return slices.Contains(wanted, b.asin()) })
		case q.Get("keywords")+q.Get("title")+q.Get("author") != "":
			found = booksWhere(func(b *book) bool {
				return b.matches(q.Get("keywords")) && b.matches(q.Get("title")) && b.matches(q.Get("author"))
			})
		}
		products := make([]obj, len(found))
		for i, b := range found {
			products[i] = product(b)
		}
		writeJSON(w, obj{"products": products})
	})
	mux.HandleFunc("GET /audible/1.0/catalog/products/{asin}", func(w http.ResponseWriter, r *http.Request) {
		asin := r.PathValue("asin")
		for _, s := range allSeries {
			if s.asin != asin {
				continue
			}
			var children []obj
			for _, b := range booksWhere(func(b *book) bool { return b.series == s }) {
				children = append(children, obj{"asin": b.asin(), "relationship_to_product": "child", "relationship_type": "series", "sequence": strconv.Itoa(b.position)})
			}
			writeJSON(w, obj{"product": obj{"asin": s.asin, "title": s.name, "publisher_summary": s.description, "relationships": children}})
			return
		}
		if i := slices.IndexFunc(books, func(b *book) bool { return b.asin() == asin }); i >= 0 {
			writeJSON(w, obj{"product": product(books[i])})
			return
		}
		writeJSON(w, obj{"product": obj{}})
	})
}
