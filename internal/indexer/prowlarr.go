package indexer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/notnedm/bookarr/internal/model"
)

type prowlarrRelease struct {
	GUID        string    `json:"guid"`
	Title       string    `json:"title"`
	Size        int64     `json:"size"`
	Indexer     string    `json:"indexer"`
	DownloadURL string    `json:"downloadUrl"`
	MagnetURL   string    `json:"magnetUrl"`
	InfoURL     string    `json:"infoUrl"`
	Seeders     int       `json:"seeders"`
	Leechers    int       `json:"leechers"`
	Protocol    string    `json:"protocol"`
	PublishDate time.Time `json:"publishDate"`
	Categories  []struct {
		ID int `json:"id"`
	} `json:"categories"`
}

func searchProwlarr(ctx context.Context, hc *http.Client, cfg Config, q SearchQuery) ([]model.Release, error) {
	params := url.Values{
		"query": {strings.TrimSpace(q.Title + " " + q.Author)},
		"type":  {"search"},
		"limit": {strconv.Itoa(q.Limit)},
	}
	for _, c := range q.Categories {
		params.Add("categories", strconv.Itoa(c))
	}
	u := strings.TrimRight(cfg.BaseURL, "/") + "/api/v1/search?" + params.Encode()

	var out []model.Release
	err := get(ctx, hc, u, cfg.APIKey, func(body io.Reader) error {
		dec := json.NewDecoder(body)
		tok, err := dec.Token()
		if err != nil {
			return fmt.Errorf("invalid response: %w", err)
		}
		if tok != json.Delim('[') {
			return errors.New("invalid response: expected a JSON array")
		}
		for dec.More() {
			var p prowlarrRelease
			if err := dec.Decode(&p); err != nil {
				return fmt.Errorf("invalid response: %w", err)
			}
			r := model.Release{
				GUID: p.GUID, Title: p.Title, Indexer: p.Indexer, Size: p.Size,
				DownloadURL: p.DownloadURL, MagnetURL: p.MagnetURL, InfoURL: p.InfoURL,
				Seeders: p.Seeders, Leechers: p.Leechers, Protocol: p.Protocol,
				PublishDate: p.PublishDate,
			}
			for _, c := range p.Categories {
				r.Categories = append(r.Categories, c.ID)
			}
			out = addRelease(out, cfg, r)
		}
		if _, err := dec.Token(); err != nil {
			return fmt.Errorf("invalid response: %w", err)
		}
		return nil
	})
	return out, err
}

func testProwlarr(ctx context.Context, hc *http.Client, cfg Config) error {
	u := strings.TrimRight(cfg.BaseURL, "/") + "/api/v1/system/status"
	return get(ctx, hc, u, cfg.APIKey, func(body io.Reader) error {
		var status map[string]json.RawMessage
		if err := json.NewDecoder(body).Decode(&status); err != nil {
			return errors.New("not a Prowlarr API (response is not JSON); check the URL")
		}
		return nil
	})
}
