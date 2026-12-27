package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"time"
)

// password of both demo users.
const password = "demo-password-1"

// seeder fills a fresh Bookarr through its HTTP API.
type seeder struct {
	ctx           context.Context
	base, dir     string
	roots         map[string]string
	calibre       bool
	admin, reader *http.Client
}

// call performs one API request; in is sent as JSON and the response decoded
// into out, both optional.
func (s *seeder) call(client *http.Client, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(s.ctx, method, s.base+path, body)
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 2048))
		return fmt.Errorf("%s %s: %s %s", method, path, res.Status, bytes.TrimSpace(msg))
	}
	if out == nil {
		_, err = io.Copy(io.Discard, res.Body)
		return err
	}
	return json.NewDecoder(res.Body).Decode(out)
}

// wait polls until done reports true.
func (s *seeder) wait(what string, done func() (bool, error)) error {
	deadline := time.Now().Add(90 * time.Second)
	for {
		ok, err := done()
		if ok {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("timed out waiting for %s: %v", what, err)
		}
		select {
		case <-s.ctx.Done():
			return s.ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}

func (s *seeder) seed() error {
	for _, client := range []**http.Client{&s.admin, &s.reader} {
		jar, err := cookiejar.New(nil)
		if err != nil {
			return err
		}
		*client = &http.Client{Jar: jar, Timeout: time.Minute}
	}
	for _, step := range []func() error{
		s.users, s.library, s.shelf, s.requests, s.pack, s.queue, s.convert, s.extras, s.notifications,
	} {
		if err := step(); err != nil {
			return err
		}
	}
	return nil
}

func (s *seeder) users() error {
	if err := s.wait("bookarr to start", func() (bool, error) {
		err := s.call(s.admin, "GET", "/status", nil, nil)
		return err == nil, err
	}); err != nil {
		return err
	}
	if err := s.call(s.admin, "POST", "/auth/setup", obj{"username": "admin", "password": password}, nil); err != nil {
		return err
	}
	// 80 = request + download, the default for new users.
	if err := s.call(s.admin, "POST", "/users", obj{"username": "reader", "password": password, "permissions": 80}, nil); err != nil {
		return err
	}
	if err := s.call(s.reader, "POST", "/auth/local", obj{"username": "reader", "password": password}, nil); err != nil {
		return err
	}
	// Searches happen only where the seed wants them, and a failure stays one.
	if err := s.call(s.admin, "PUT", "/settings/acquisition",
		obj{"searchOnAdd": false, "searchOnApprove": true, "retryFailed": false}, nil); err != nil {
		return err
	}
	return s.call(s.admin, "POST", "/settings/prowlarr/sync", nil, nil)
}

// importBook writes files for one media of a book and imports them.
func (s *seeder) importBook(slug, mediaType string, formats ...string) error {
	b := bySlug[slug]
	incoming := filepath.Join(s.dir, "incoming", slug, mediaType)
	name := b.title + " - " + b.by.name
	for _, format := range formats {
		var err error
		switch path := filepath.Join(incoming, name+"."+format); format {
		case "epub":
			err = writeEPUB(path, b)
		case "pdf":
			err = writePDF(path, b)
		case "m4b":
			if slug == "wonderful-wizard-of-oz" {
				err = writeChapteredAudio(path, b.minutes, ozChapterTitles)
			} else {
				err = writeAudio(path, b.minutes)
			}
		case "mp3": // in three parts
			for part := 1; part <= 3 && err == nil; part++ {
				err = writeAudio(filepath.Join(incoming, fmt.Sprintf("%s - Part %02d.mp3", name, part)), b.minutes/3)
			}
		}
		if err != nil {
			return err
		}
	}
	return s.call(s.admin, "POST", "/library/import", obj{"path": incoming, "foreignId": b.foreignID(), "mediaType": mediaType}, nil)
}

func (s *seeder) library() error {
	// The first book of the Oz series also gets a Kindle file: converted by
	// calibre later, else a PDF.
	wizard := []string{"epub"}
	if !s.calibre {
		wizard = append(wizard, "pdf")
	}
	if err := s.importBook("wonderful-wizard-of-oz", "ebook", wizard...); err != nil {
		return err
	}
	imports := []struct{ slug, ebook, audio string }{
		{"walden", "epub", ""},
		{"call-of-the-wild", "", "m4b"},
		{"tom-sawyer", "epub", ""},
		{"thirty-nine-steps", "epub", ""},
		{"wind-in-the-willows", "epub", "mp3"},
		{"alices-adventures-in-wonderland", "epub", ""},
		{"memoirs-of-sherlock-holmes", "epub", ""},
		{"hound-of-the-baskervilles", "epub", "m4b"},
		{"anne-of-green-gables", "epub", "m4b"},
		{"pride-and-prejudice", "epub", "m4b"},
		{"dorothy-and-the-wizard-in-oz", "epub", "m4b"},
		{"ozma-of-oz", "epub", ""},
		{"marvelous-land-of-oz", "epub", "m4b"},
		{"wonderful-wizard-of-oz", "", "m4b"},
	}
	for _, b := range imports {
		if b.ebook != "" {
			if err := s.importBook(b.slug, "ebook", b.ebook); err != nil {
				return err
			}
		}
		if b.audio != "" {
			if err := s.importBook(b.slug, "audiobook", b.audio); err != nil {
				return err
			}
		}
	}
	// Wanted but not yet on disk: the Holmes pack brings most of these.
	for _, slug := range []string{"road-to-oz", "study-in-scarlet", "sign-of-the-four", "adventures-of-sherlock-holmes"} {
		if err := s.call(s.admin, "POST", "/library", obj{
			"foreignId": bySlug[slug].foreignID(), "mediaTypes": []string{"ebook"}, "monitored": true,
		}, nil); err != nil {
			return err
		}
	}
	return nil
}

// shelf spreads finished books over the year before last, so that they never
// put an Unbound into a screenshot.
func (s *seeder) shelf() error {
	put := func(client *http.Client, slug string, entry obj) error {
		return s.call(client, "PUT", "/me/shelf/"+url.PathEscape(bySlug[slug].foreignID()), entry, nil)
	}
	start := time.Date(time.Now().Year()-2, time.January, 1, 12, 0, 0, 0, time.Local)
	length := start.AddDate(1, 0, 0).Sub(start)
	finish := func(client *http.Client, list []string) error {
		for i, slug := range list {
			done := start.Add(length * time.Duration(2*i+1) / time.Duration(2*len(list)))
			began := done.AddDate(0, 0, -9)
			if began.Before(start) {
				began = start
			}
			mediaType := "ebook"
			if i%3 == 2 {
				mediaType = "audiobook"
			}
			if err := put(client, slug, obj{
				"status": "finished", "mediaType": mediaType, "rating": []int{5, 4, 5, 3, 4}[i%5],
				"startedAt": began.Format(time.RFC3339), "finishedAt": done.Format(time.RFC3339),
			}); err != nil {
				return err
			}
		}
		return nil
	}
	if err := finish(s.admin, []string{
		"little-women", "pride-and-prejudice", "hound-of-the-baskervilles", "marvelous-land-of-oz",
		"anne-of-green-gables", "call-of-the-wild", "ozma-of-oz", "dracula", "memoirs-of-sherlock-holmes",
		"thirty-nine-steps", "jane-eyre", "dorothy-and-the-wizard-in-oz", "wind-in-the-willows", "time-machine",
	}); err != nil {
		return err
	}
	if err := finish(s.reader, []string{"tom-sawyer", "alices-adventures-in-wonderland", "walden"}); err != nil {
		return err
	}
	for _, slug := range []string{"road-to-oz", "moonstone"} {
		if err := put(s.admin, slug, obj{"status": "reading", "mediaType": "ebook"}); err != nil {
			return err
		}
	}
	for _, slug := range []string{"secret-garden", "emerald-city-of-oz", "mysterious-affair-at-styles", "kidnapped", "princess-of-mars"} {
		if err := put(s.admin, slug, obj{"status": "want"}); err != nil {
			return err
		}
	}
	return nil
}

// request files a request and returns the ids of the created rows.
func (s *seeder) request(client *http.Client, slug string, mediaTypes ...string) ([]int64, error) {
	var created []struct {
		ID int64 `json:"id"`
	}
	err := s.call(client, "POST", "/requests", obj{"foreignId": bySlug[slug].foreignID(), "mediaTypes": mediaTypes}, &created)
	ids := make([]int64, len(created))
	for i, q := range created {
		ids[i] = q.ID
	}
	return ids, err
}

func (s *seeder) requests() error {
	// Approved: what happens next depends on what the indexer offers.
	for _, q := range []struct{ slug, mediaType string }{
		{"secret-garden", "ebook"},   // imported by hand: available
		{"treasure-island", "ebook"}, // downloaded and imported
		{"dracula", "ebook"},         // downloading (torrent)
		{"jane-eyre", "audiobook"},   // downloading (usenet)
		{"time-machine", "ebook"},    // the download fails
		{"kidnapped", "audiobook"},   // nothing found yet
	} {
		ids, err := s.request(s.reader, q.slug, q.mediaType)
		if err != nil {
			return err
		}
		for _, id := range ids {
			if err := s.call(s.admin, "POST", "/requests/"+strconv.FormatInt(id, 10)+"/approve", nil, nil); err != nil {
				return err
			}
		}
	}
	if err := s.importBook("secret-garden", "ebook", "epub"); err != nil {
		return err
	}
	// The administrator's own request, fulfilled.
	if _, err := s.request(s.admin, "little-women", "ebook"); err != nil {
		return err
	}
	if err := s.importBook("little-women", "ebook", "epub"); err != nil {
		return err
	}
	declined, err := s.request(s.reader, "tarzan-of-the-apes", "ebook")
	if err != nil {
		return err
	}
	for _, id := range declined {
		if err := s.call(s.admin, "POST", "/requests/"+strconv.FormatInt(id, 10)+"/decline",
			obj{"reason": "We already have a paper copy on the shelf"}, nil); err != nil {
			return err
		}
	}
	// Waiting for approval.
	if _, err := s.request(s.reader, "great-gatsby", "ebook"); err != nil {
		return err
	}
	if _, err := s.request(s.reader, "war-of-the-worlds", "audiobook"); err != nil {
		return err
	}
	_, err = s.request(s.reader, "peter-pan", "ebook", "audiobook")
	return err
}

// pack grabs the three-in-one Sherlock Holmes release for the series.
func (s *seeder) pack() error {
	var list struct {
		Results []struct {
			ID   int64  `json:"id"`
			Name string `json:"name"`
		} `json:"results"`
	}
	if err := s.call(s.admin, "GET", "/library/series?take=50", nil, &list); err != nil {
		return err
	}
	for _, series := range list.Results {
		if series.Name != holmes.name {
			continue
		}
		path := "/library/series/" + strconv.FormatInt(series.ID, 10) + "/media/ebook"
		var found []struct {
			GUID      string `json:"guid"`
			IndexerID int64  `json:"indexerId"`
			IsPack    bool   `json:"isPack"`
			Accepted  bool   `json:"accepted"`
		}
		if err := s.call(s.admin, "GET", path+"/releases", nil, &found); err != nil {
			return err
		}
		for _, r := range found {
			if r.IsPack && r.Accepted {
				return s.call(s.admin, "POST", path+"/grab", obj{"guid": r.GUID, "indexerId": r.IndexerID}, nil)
			}
		}
		return fmt.Errorf("no acceptable pack among %d releases for %s", len(found), series.Name)
	}
	return fmt.Errorf("series %s is not in the library", holmes.name)
}

// queue waits for the grabs and lets the queue job settle their outcomes.
func (s *seeder) queue() error {
	// What the queue shows once settled; the Treasure Island import leaves it.
	want := []string{"downloading", "downloading", "failed", "importBlocked"}
	var got []string
	grabbed := false
	err := s.wait("the download queue", func() (bool, error) {
		var list []struct {
			Status string `json:"status"`
		}
		if err := s.call(s.admin, "GET", "/queue", nil, &list); err != nil {
			return false, err
		}
		got = got[:0]
		for _, d := range list {
			got = append(got, d.Status)
		}
		slices.Sort(got)
		if slices.Equal(got, want) {
			return true, nil
		}
		// Every release grabbed: poll the clients now rather than in 30 s.
		if grabbed = grabbed || len(got) == len(releases); grabbed {
			if err := s.call(s.admin, "POST", "/settings/jobs/queue/run", nil, nil); err != nil {
				return false, err
			}
		}
		return false, fmt.Errorf("queue is %v, want %v", got, want)
	})
	return err
}

// convert makes the Kindle copy of the screenshot book.
func (s *seeder) convert() error {
	if !s.calibre {
		log.Print("calibre not found: skipping the Kindle conversion")
		return nil
	}
	var book struct {
		Results []struct {
			ID        int64  `json:"id"`
			ForeignID string `json:"foreignId"`
		} `json:"results"`
	}
	if err := s.call(s.admin, "GET", "/library?take=100", nil, &book); err != nil {
		return err
	}
	for _, b := range book.Results {
		if b.ForeignID != bySlug["wonderful-wizard-of-oz"].foreignID() {
			continue
		}
		if err := s.call(s.admin, "POST", "/library/"+strconv.FormatInt(b.ID, 10)+"/media/ebook/convert", nil, nil); err != nil {
			return err
		}
		return s.wait("the Kindle conversion", func() (bool, error) {
			var jobs []struct {
				Status, Error string
			}
			if err := s.call(s.admin, "GET", "/conversions", nil, &jobs); err != nil {
				return false, err
			}
			if len(jobs) == 0 {
				return false, nil
			}
			if jobs[0].Status == "failed" {
				log.Printf("Kindle conversion failed: %s", jobs[0].Error)
				return true, nil
			}
			return jobs[0].Status == "completed", nil
		})
	}
	return fmt.Errorf("the Kindle conversion book is not in the library")
}

// extras adds an unmatched folder for Activity and some file downloads for
// Unbound.
func (s *seeder) extras() error {
	unmatched := filepath.Join(s.roots["ebook"], "Unknown Author", "Scanned Pamphlet", "scanned-pamphlet.pdf")
	if err := writePDF(unmatched, &book{title: "Scanned Pamphlet"}); err != nil {
		return err
	}
	if err := s.call(s.admin, "GET", "/library/import/unmapped", nil, nil); err != nil {
		return err
	}
	var library struct {
		Results []struct {
			Media map[string]struct {
				Files []struct {
					ID int64 `json:"id"`
				} `json:"files"`
			} `json:"media"`
		} `json:"results"`
	}
	if err := s.call(s.admin, "GET", "/library?take=6&sort=title", nil, &library); err != nil {
		return err
	}
	for _, b := range library.Results {
		if files := b.Media["ebook"].Files; len(files) > 0 {
			if err := s.call(s.admin, "GET", "/files/"+strconv.FormatInt(files[0].ID, 10)+"/download", nil, nil); err != nil {
				return err
			}
		}
	}
	return nil
}

// notifications fills the agent settings with example values. It runs last, so
// nothing is ever sent to them.
func (s *seeder) notifications() error {
	return s.call(s.admin, "PUT", "/settings/notifications", obj{
		"emailEnabled": true, "smtpHost": "smtp.example.com", "smtpPort": 587, "smtpSecurity": "starttls",
		"smtpUsername": "bookarr", "smtpPassword": "example-password", "emailFrom": "bookarr@example.com",
		"webhookEnabled": true, "webhookUrl": "https://hooks.example.com/bookarr",
		"ntfyEnabled": true, "ntfyUrl": "https://ntfy.example.com", "ntfyTopic": "bookarr",
	}, nil)
}
