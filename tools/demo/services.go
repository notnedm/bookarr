package main

import (
	"crypto/sha1"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// apiKey is the key of the fake Prowlarr and SABnzbd.
const apiKey = "demo-api-key"

// release is one indexer result and what its download does.
type release struct {
	title    string
	match    string // found when a search contains this
	audio    bool
	usenet   bool
	size     int64
	seeders  int
	progress float64 // where the download stands; 1 = finished
	failure  string  // usenet only: the download fails with this
	files    func(dir string) error
}

func epubFiles(named map[string]string) func(string) error {
	return func(dir string) error {
		for name, slug := range named {
			if err := writeEPUB(filepath.Join(dir, name), bySlug[slug]); err != nil {
				return err
			}
		}
		return nil
	}
}

var releases = []*release{
	{title: "Bram Stoker - Dracula (1897) [EPUB]", match: "dracula", size: 1_480_000, seeders: 58, progress: 0.63},
	{title: "Charlotte Bronte - Jane Eyre (1847) [M4B 64kbps]", match: "jane eyre", audio: true, usenet: true, size: 551_000_000, progress: 0.34},
	{title: "Robert Louis Stevenson - Treasure Island (1883) [EPUB]", match: "treasure island", size: 1_120_000, seeders: 41, progress: 1,
		files: epubFiles(map[string]string{"Treasure Island - Robert Louis Stevenson.epub": "treasure-island"})},
	{title: "H G Wells - The Time Machine (1895) [EPUB]", match: "time machine", usenet: true, size: 640_000,
		failure: "Repair failed, not enough repair blocks (17 short)"},
	// The third book's file name says nothing: the import asks for help.
	{title: "Arthur Conan Doyle - Sherlock Holmes Books 1-3 [EPUB]", match: "sherlock holmes", size: 4_900_000, seeders: 23, progress: 1,
		files: epubFiles(map[string]string{
			"01 - A Study in Scarlet.epub":     "study-in-scarlet",
			"02 - The Sign of the Four.epub":   "sign-of-the-four",
			"holmes_collected_scan_final.epub": "adventures-of-sherlock-holmes",
		})},
}

// magnet identifies the release to the fake Transmission by its display name.
func (r *release) magnet() string {
	return fmt.Sprintf("magnet:?xt=urn:btih:%x&dn=%s", sha1.Sum([]byte(r.title)), url.QueryEscape(r.title))
}

func releaseByTitle(title string) *release {
	if i := slices.IndexFunc(releases, func(r *release) bool { return r.title == title }); i >= 0 {
		return releases[i]
	}
	return nil
}

func xmlText(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

// prowlarr serves Prowlarr's indexer list and the Torznab and Newznab APIs of
// its two indexers: 1 (torrent) and 2 (usenet).
func prowlarr(mux *http.ServeMux, base string) {
	category := []obj{{"id": 7000, "subCategories": []obj{{"id": 7020}}}, {"id": 3000, "subCategories": []obj{{"id": 3030}}}}
	mux.HandleFunc("GET /prowlarr/api/v1/system/status", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, obj{"version": "1.30.0"})
	})
	mux.HandleFunc("GET /prowlarr/api/v1/tag", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, []obj{}) })
	mux.HandleFunc("GET /prowlarr/api/v1/indexer", func(w http.ResponseWriter, _ *http.Request) {
		indexer := func(id int, name, protocol string) obj {
			return obj{"id": id, "name": name, "enable": true, "protocol": protocol, "privacy": "public", "capabilities": obj{"categories": category}}
		}
		writeJSON(w, []obj{indexer(1, "Open Shelf", "torrent"), indexer(2, "Public Domain NZB", "usenet")})
	})
	mux.HandleFunc("GET /prowlarr/{id}/api", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		w.Header().Set("Content-Type", "application/xml")
		if q.Get("t") == "caps" {
			io.WriteString(w, `<?xml version="1.0"?><caps><searching><search available="yes"/><book-search available="yes" supportedParams="q,title,author"/></searching></caps>`)
			return
		}
		query := words(q.Get("q") + " " + q.Get("title") + " " + q.Get("author"))
		usenet := r.PathValue("id") == "2"
		cats := strings.Split(q.Get("cat"), ",")
		io.WriteString(w, `<?xml version="1.0"?><rss version="2.0" xmlns:torznab="http://torznab.com/schemas/2015/feed"><channel>`)
		for i, rel := range releases {
			cat := "7020"
			if rel.audio {
				cat = "3030"
			}
			if rel.usenet != usenet || !strings.Contains(query, rel.match) || (q.Get("cat") != "" && !slices.Contains(cats, cat)) {
				continue
			}
			link := rel.magnet()
			if rel.usenet {
				link = base + "/nzb/" + strconv.Itoa(i)
			}
			fmt.Fprintf(w, `<item><title>%s</title><guid>demo-release-%d</guid><comments>https://indexer.example.com/details/%d</comments><pubDate>%s</pubDate><size>%d</size>`+
				`<enclosure url="%s" length="%d" type="application/x-bittorrent"/><torznab:attr name="category" value="%s"/>`+
				`<torznab:attr name="seeders" value="%d"/></item>`,
				xmlText(rel.title), i, i, time.Now().Add(-72*time.Hour).Format(time.RFC1123Z), rel.size, xmlText(link), rel.size, cat, rel.seeders)
		}
		io.WriteString(w, `</channel></rss>`)
	})
	mux.HandleFunc("GET /nzb/{n}", func(w http.ResponseWriter, r *http.Request) {
		n, err := strconv.Atoi(r.PathValue("n"))
		if err != nil || n < 0 || n >= len(releases) {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/x-nzb")
		fmt.Fprintf(w, `<?xml version="1.0" encoding="utf-8"?><nzb xmlns="http://www.newzbin.com/DTD/2003/nzb">`+
			`<file poster="demo" date="1700000000" subject="%s"><groups><group>alt.binaries.demo</group></groups>`+
			`<segments><segment bytes="1000" number="1">demo%d@example.invalid</segment></segments></file></nzb>`, xmlText(releases[n].title), n)
	})
}

// downloads holds the fake download clients' queues.
type downloads struct {
	dir string // where finished downloads are

	mu       sync.Mutex
	torrents []obj
	jobs     []*release // usenet
}

// transmission serves the RPC methods Bookarr uses.
func (d *downloads) transmission(mux *http.ServeMux) {
	mux.HandleFunc("POST /transmission/rpc", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method    string `json:"method"`
			Arguments struct {
				Filename string          `json:"filename"`
				Labels   []string        `json:"labels"`
				IDs      json.RawMessage `json:"ids"`
			} `json:"arguments"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var ids []string
		_ = json.Unmarshal(req.Arguments.IDs, &ids)
		args, result := obj{}, "success"
		d.mu.Lock()
		defer d.mu.Unlock()
		switch req.Method {
		case "torrent-add":
			torrent, err := d.add(req.Arguments.Filename, req.Arguments.Labels)
			if err != nil {
				result = err.Error()
				break
			}
			args["torrent-added"] = torrent
		case "torrent-get":
			found := []obj{}
			for _, t := range d.torrents {
				if ids == nil || slices.Contains(ids, t["hashString"].(string)) {
					found = append(found, t)
				}
			}
			args["torrents"] = found
		case "torrent-set":
			for _, t := range d.torrents {
				if slices.Contains(ids, t["hashString"].(string)) {
					t["labels"] = req.Arguments.Labels
				}
			}
		case "torrent-remove":
			d.torrents = slices.DeleteFunc(d.torrents, func(t obj) bool { return slices.Contains(ids, t["hashString"].(string)) })
		}
		writeJSON(w, obj{"result": result, "arguments": args})
	})
}

func (d *downloads) add(magnet string, labels []string) (obj, error) {
	u, err := url.Parse(magnet)
	if err != nil {
		return nil, err
	}
	rel := releaseByTitle(u.Query().Get("dn"))
	if rel == nil {
		return nil, fmt.Errorf("unknown demo torrent")
	}
	status, eta := 4, int64((1-rel.progress)*2100) // downloading
	if rel.progress >= 1 {
		status, eta = 6, -1 // seeding
		if err := rel.files(filepath.Join(d.dir, rel.title)); err != nil {
			return nil, err
		}
	}
	torrent := obj{
		"hashString": strings.TrimPrefix(u.Query().Get("xt"), "urn:btih:"), "name": rel.title, "status": status,
		"percentDone": rel.progress, "totalSize": rel.size, "eta": eta, "downloadDir": d.dir, "error": 0, "errorString": "", "labels": labels,
	}
	d.torrents = append(d.torrents, torrent)
	return torrent, nil
}

// sabnzbd serves the API modes Bookarr uses.
func (d *downloads) sabnzbd(mux *http.ServeMux) {
	mux.HandleFunc("/sabnzbd/api", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("apikey") != apiKey {
			writeJSON(w, obj{"status": false, "error": "API Key Incorrect"})
			return
		}
		d.mu.Lock()
		defer d.mu.Unlock()
		switch q.Get("mode") {
		case "version":
			writeJSON(w, obj{"version": "4.3.0"})
		case "get_cats":
			writeJSON(w, obj{"categories": []string{"*", "bookarr"}})
		case "addfile":
			rel := releaseByTitle(r.FormValue("nzbname"))
			if rel == nil {
				writeJSON(w, obj{"status": false, "error": "unknown demo NZB"})
				return
			}
			d.jobs = append(d.jobs, rel)
			writeJSON(w, obj{"status": true, "nzo_ids": []string{nzoID(rel)}})
		case "queue", "history":
			if q.Get("name") == "delete" {
				d.jobs = slices.DeleteFunc(d.jobs, func(rel *release) bool { return nzoID(rel) == q.Get("value") })
				writeJSON(w, obj{"status": true, "nzo_ids": []string{q.Get("value")}})
				return
			}
			slots := []obj{}
			for _, rel := range d.jobs {
				if ids := q.Get("nzo_ids"); ids != "" && !strings.Contains(ids, nzoID(rel)) {
					continue
				}
				switch failed := rel.failure != ""; {
				case q.Get("mode") == "queue" && !failed:
					slots = append(slots, obj{"nzo_id": nzoID(rel), "status": "Downloading", "filename": rel.title, "cat": "bookarr",
						"percentage": strconv.Itoa(int(rel.progress * 100)), "mb": fmt.Sprintf("%.2f", float64(rel.size)/(1<<20)), "timeleft": "0:11:42"})
				case q.Get("mode") == "history" && failed:
					slots = append(slots, obj{"nzo_id": nzoID(rel), "status": "Failed", "name": rel.title, "category": "bookarr",
						"bytes": rel.size, "fail_message": rel.failure})
				}
			}
			writeJSON(w, obj{q.Get("mode"): obj{"slots": slots}})
		default:
			writeJSON(w, obj{"status": true})
		}
	})
}

func nzoID(r *release) string { return fmt.Sprintf("SABnzbd_nzo_%x", sha1.Sum([]byte(r.title))) }
