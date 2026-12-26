package downloadclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// qbitInfiniteETA is what qBittorrent reports when it cannot estimate.
const qbitInfiniteETA = 8640000

const formContentType = "application/x-www-form-urlencoded"

type qbittorrent struct {
	cfg  Config
	base string
	// api carries this client's session cookie; fetch is the caller's client,
	// used for .torrent downloads so the cookie jar is never involved.
	api   *http.Client
	fetch *http.Client
}

type qbitTorrent struct {
	Hash        string  `json:"hash"`
	InfohashV1  string  `json:"infohash_v1"`
	Name        string  `json:"name"`
	State       string  `json:"state"`
	Progress    float64 `json:"progress"`
	Size        int64   `json:"size"`
	ETA         int64   `json:"eta"`
	SavePath    string  `json:"save_path"`
	ContentPath string  `json:"content_path"`
	Category    string  `json:"category"`
	Tags        string  `json:"tags"`
}

// id is the v1 info-hash. For hybrid torrents qBittorrent's "hash" is the
// truncated v2 hash, which does not match the one computed when adding.
func (q *qbitTorrent) id() string {
	if q.InfohashV1 != "" {
		return strings.ToLower(q.InfohashV1)
	}
	return strings.ToLower(q.Hash)
}

func newQBittorrent(cfg Config, hc *http.Client) (*qbittorrent, error) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, fmt.Errorf("downloadclient: qbittorrent: %w", err)
	}
	api := *hc
	api.Jar = jar
	return &qbittorrent{cfg: cfg, base: baseURL(cfg, ""), api: &api, fetch: hc}, nil
}

func (q *qbittorrent) Test(ctx context.Context) error {
	resp, err := q.do(ctx, http.MethodGet, "app/version", "", nil)
	if err != nil {
		return err
	}
	defer drain(resp.Body)
	return checkStatus(resp, "app/version")
}

func (q *qbittorrent) Add(ctx context.Context, req AddRequest) (string, error) {
	torrent, magnet, err := resolve(ctx, q.fetch, req)
	if err != nil {
		return "", err
	}
	var hash string
	if torrent != nil {
		hash, err = InfoHash(torrent)
	} else {
		hash, err = MagnetInfoHash(magnet)
	}
	if err != nil {
		return "", err
	}

	if err := q.post(ctx, "torrents/createCategory", url.Values{"category": {q.cfg.Label}}, http.StatusConflict); err != nil {
		return "", err
	}

	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	dir := req.DownloadDir
	if dir == "" {
		dir = q.cfg.DownloadDir
	}
	paused := strconv.FormatBool(req.Paused)
	// qBittorrent 5 renamed "paused" to "stopped"; unknown fields are ignored.
	fields := [][2]string{{"category", q.cfg.Label}, {"tags", q.cfg.Label}, {"paused", paused}, {"stopped", paused}}
	if dir != "" {
		fields = append(fields, [2]string{"savepath", dir})
	}
	if torrent == nil {
		fields = append(fields, [2]string{"urls", magnet})
	}
	for _, f := range fields {
		if err := form.WriteField(f[0], f[1]); err != nil {
			return "", err
		}
	}
	if torrent != nil {
		part, err := form.CreateFormFile("torrents", hash+".torrent")
		if err != nil {
			return "", err
		}
		if _, err := part.Write(torrent); err != nil {
			return "", err
		}
	}
	if err := form.Close(); err != nil {
		return "", err
	}

	resp, err := q.do(ctx, http.MethodPost, "torrents/add", form.FormDataContentType(), body.Bytes())
	if err != nil {
		return "", err
	}
	reply, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
	drain(resp.Body)
	ok := resp.StatusCode >= 200 && resp.StatusCode < 300 && strings.TrimSpace(string(reply)) != "Fails."
	if ok {
		return hash, nil
	}

	// A rejected add is a success when the torrent is already there.
	existing, err := q.find(ctx, hash, nil)
	if errors.Is(err, ErrNotFound) {
		return "", fmt.Errorf("downloadclient: qbittorrent rejected the torrent (HTTP %d)", resp.StatusCode)
	}
	if err != nil {
		return "", err
	}
	if existing.Category != q.cfg.Label {
		if err := q.post(ctx, "torrents/setCategory", url.Values{"hashes": {existing.Hash}, "category": {q.cfg.Label}}); err != nil {
			return "", err
		}
	}
	if err := q.post(ctx, "torrents/addTags", url.Values{"hashes": {existing.Hash}, "tags": {q.cfg.Label}}); err != nil {
		return "", err
	}
	return hash, nil
}

// list returns torrents/info filtered by query.
func (q *qbittorrent) list(ctx context.Context, query url.Values) ([]qbitTorrent, error) {
	endpoint := "torrents/info"
	if len(query) > 0 {
		endpoint += "?" + query.Encode()
	}
	resp, err := q.do(ctx, http.MethodGet, endpoint, "", nil)
	if err != nil {
		return nil, err
	}
	defer drain(resp.Body)
	if err := checkStatus(resp, "torrents/info"); err != nil {
		return nil, err
	}
	var torrents []qbitTorrent
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxResponseBytes)).Decode(&torrents); err != nil {
		return nil, fmt.Errorf("downloadclient: qbittorrent torrents/info: invalid response: %w", err)
	}
	return torrents, nil
}

func (q *qbittorrent) find(ctx context.Context, id string, query url.Values) (*qbitTorrent, error) {
	torrents, err := q.list(ctx, query)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(torrents, func(t qbitTorrent) bool {
		return strings.EqualFold(t.id(), id) || strings.EqualFold(t.Hash, id)
	})
	if i < 0 {
		return nil, ErrNotFound
	}
	return &torrents[i], nil
}

func (q *qbittorrent) Items(ctx context.Context) ([]Item, error) {
	torrents, err := q.list(ctx, url.Values{"category": {q.cfg.Label}})
	if err != nil {
		return nil, err
	}
	var items []Item
	for i := range torrents {
		if torrents[i].Category == q.cfg.Label {
			items = append(items, torrents[i].item())
		}
	}
	return items, nil
}

func (q *qbittorrent) Item(ctx context.Context, id string) (*Item, error) {
	t, err := q.find(ctx, id, url.Values{"category": {q.cfg.Label}})
	if err != nil {
		return nil, err
	}
	if t.Category != q.cfg.Label {
		return nil, ErrNotFound
	}
	item := t.item()
	return &item, nil
}

func (q *qbittorrent) Lookup(ctx context.Context, id string) (*Item, error) {
	t, err := q.find(ctx, id, nil)
	if err != nil {
		return nil, err
	}
	item := t.item()
	return &item, nil
}

// Remove deletes a download; removing one that is already gone succeeds.
func (q *qbittorrent) Remove(ctx context.Context, id string, deleteData bool) error {
	t, err := q.find(ctx, id, nil)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	return q.post(ctx, "torrents/delete", url.Values{
		"hashes":      {t.Hash},
		"deleteFiles": {strconv.FormatBool(deleteData)},
	})
}

func (q *qbitTorrent) item() Item {
	item := Item{
		ID:          q.id(),
		Name:        q.Name,
		Progress:    q.Progress,
		Size:        q.Size,
		SavePath:    q.SavePath,
		ContentPath: q.ContentPath,
	}
	if q.ETA > 0 && q.ETA < qbitInfiniteETA {
		item.ETASeconds = q.ETA
	}
	if q.Category != "" {
		item.Labels = []string{q.Category}
	}
	for tag := range strings.SplitSeq(q.Tags, ",") {
		if tag = strings.TrimSpace(tag); tag != "" && !slices.Contains(item.Labels, tag) {
			item.Labels = append(item.Labels, tag)
		}
	}
	switch q.State {
	case "downloading", "stalledDL", "metaDL", "forcedMetaDL", "forcedDL":
		item.Status = statusDownloading
	case "pausedDL", "stoppedDL":
		item.Status = statusPaused
	case "uploading", "stalledUP", "queuedUP", "forcedUP":
		item.Status = statusSeeding
	case "pausedUP", "stoppedUP":
		item.Status = statusCompleted
	case "error":
		item.Status, item.Error = statusError, "qBittorrent reported an error"
	case "missingFiles":
		item.Status, item.Error = statusError, "downloaded files are missing"
	default: // queuedDL, checking*, allocating, moving, unknown
		item.Status = statusQueued
	}
	return item
}

// post submits a form and requires a 2xx or one of the allowed statuses.
func (q *qbittorrent) post(ctx context.Context, endpoint string, form url.Values, allowed ...int) error {
	resp, err := q.do(ctx, http.MethodPost, endpoint, formContentType, []byte(form.Encode()))
	if err != nil {
		return err
	}
	defer drain(resp.Body)
	if slices.Contains(allowed, resp.StatusCode) {
		return nil
	}
	return checkStatus(resp, endpoint)
}

func checkStatus(resp *http.Response, endpoint string) error {
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		return nil
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return fmt.Errorf("downloadclient: qbittorrent authentication failed (HTTP %d): check username and password", resp.StatusCode)
	default:
		return fmt.Errorf("downloadclient: qbittorrent %s: unexpected HTTP %d", endpoint, resp.StatusCode)
	}
}

// do performs an API request, logging in and retrying once when the session is
// missing or expired.
func (q *qbittorrent) do(ctx context.Context, method, endpoint, contentType string, body []byte) (*http.Response, error) {
	for attempt := 0; ; attempt++ {
		resp, err := q.send(ctx, method, endpoint, contentType, body)
		if err != nil {
			return nil, err
		}
		unauthorized := resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusUnauthorized
		if !unauthorized || attempt > 0 || q.cfg.Username == "" {
			return resp, nil
		}
		drain(resp.Body)
		if err := q.login(ctx); err != nil {
			return nil, err
		}
	}
}

func (q *qbittorrent) send(ctx context.Context, method, endpoint, contentType string, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, q.base+"/api/v2/"+endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("downloadclient: qbittorrent: %w", err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	req.Header.Set("Referer", q.base) // satisfies qBittorrent's CSRF check
	resp, err := q.api.Do(req)
	if err != nil {
		return nil, fmt.Errorf("downloadclient: qbittorrent unreachable: %w", err)
	}
	return resp, nil
}

func (q *qbittorrent) login(ctx context.Context) error {
	form := url.Values{"username": {q.cfg.Username}, "password": {q.cfg.Password}}
	resp, err := q.send(ctx, http.MethodPost, "auth/login", formContentType, []byte(form.Encode()))
	if err != nil {
		return err
	}
	defer drain(resp.Body)
	reply, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || strings.TrimSpace(string(reply)) == "Fails." {
		return fmt.Errorf("downloadclient: qbittorrent authentication failed (HTTP %d): check username and password", resp.StatusCode)
	}
	return nil
}
