package downloadclient

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"slices"
	"strings"
	"sync"
)

const sessionIDHeader = "X-Transmission-Session-Id"

var torrentFields = []string{
	"hashString", "name", "status", "percentDone", "totalSize", "eta", "downloadDir",
	"error", "errorString", "labels", "isFinished", "leftUntilDone",
}

type transmission struct {
	cfg      Config
	hc       *http.Client
	endpoint string

	mu        sync.Mutex
	sessionID string
}

type transmissionTorrent struct {
	HashString  string   `json:"hashString"`
	Name        string   `json:"name"`
	Status      int      `json:"status"`
	PercentDone float64  `json:"percentDone"`
	TotalSize   int64    `json:"totalSize"`
	ETA         int64    `json:"eta"`
	DownloadDir string   `json:"downloadDir"`
	Error       int      `json:"error"`
	ErrorString string   `json:"errorString"`
	Labels      []string `json:"labels"`
}

func newTransmission(cfg Config, hc *http.Client) *transmission {
	return &transmission{cfg: cfg, hc: hc, endpoint: baseURL(cfg, "transmission") + "/rpc"}
}

func (t *transmission) Test(ctx context.Context) error {
	return t.rpc(ctx, "session-get", map[string]any{}, nil)
}

func (t *transmission) Add(ctx context.Context, req AddRequest) (string, error) {
	torrent, magnet, err := resolve(ctx, t.hc, req)
	if err != nil {
		return "", err
	}
	args := map[string]any{"labels": []string{t.cfg.Label}, "paused": req.Paused}
	if torrent != nil {
		args["metainfo"] = base64.StdEncoding.EncodeToString(torrent)
	} else {
		args["filename"] = magnet
	}
	if dir := req.DownloadDir; dir != "" {
		args["download-dir"] = dir
	} else if t.cfg.DownloadDir != "" {
		args["download-dir"] = t.cfg.DownloadDir
	}

	var out struct {
		Added     *transmissionTorrent `json:"torrent-added"`
		Duplicate *transmissionTorrent `json:"torrent-duplicate"`
	}
	if err := t.rpc(ctx, "torrent-add", args, &out); err != nil {
		return "", err
	}
	added := out.Added
	if added == nil {
		added = out.Duplicate
	}
	if added == nil || added.HashString == "" {
		return "", errors.New("downloadclient: transmission: torrent-add returned no torrent hash")
	}
	hash := strings.ToLower(added.HashString)
	if err := t.addLabel(ctx, hash); err != nil {
		return "", fmt.Errorf("downloadclient: transmission: label torrent %s: %w", hash, err)
	}
	return hash, nil
}

// addLabel merges the configured label into the torrent's labels. Transmission
// 3.x ignores labels on torrent-add, and duplicates keep their old labels.
func (t *transmission) addLabel(ctx context.Context, hash string) error {
	torrents, err := t.get(ctx, []string{"hashString", "labels"}, hash)
	if err != nil {
		return err
	}
	var labels []string
	if len(torrents) > 0 {
		labels = torrents[0].Labels
	}
	if !slices.Contains(labels, t.cfg.Label) {
		labels = append(labels, t.cfg.Label)
	}
	return t.rpc(ctx, "torrent-set", map[string]any{"ids": []string{hash}, "labels": labels}, nil)
}

// get fetches the given fields of the torrents with ids, or of all torrents.
func (t *transmission) get(ctx context.Context, fields []string, ids ...string) ([]transmissionTorrent, error) {
	args := map[string]any{"fields": fields}
	if len(ids) > 0 {
		args["ids"] = ids
	}
	var out struct {
		Torrents []transmissionTorrent `json:"torrents"`
	}
	if err := t.rpc(ctx, "torrent-get", args, &out); err != nil {
		return nil, err
	}
	return out.Torrents, nil
}

func (t *transmission) Items(ctx context.Context) ([]Item, error) {
	torrents, err := t.get(ctx, torrentFields)
	if err != nil {
		return nil, err
	}
	var items []Item
	for i := range torrents {
		if slices.Contains(torrents[i].Labels, t.cfg.Label) {
			items = append(items, torrents[i].item())
		}
	}
	return items, nil
}

func (t *transmission) Item(ctx context.Context, id string) (*Item, error) {
	item, err := t.Lookup(ctx, id)
	if err == nil && !slices.Contains(item.Labels, t.cfg.Label) {
		return nil, ErrNotFound
	}
	return item, err
}

func (t *transmission) Lookup(ctx context.Context, id string) (*Item, error) {
	if id == "" {
		return nil, ErrNotFound
	}
	torrents, err := t.get(ctx, torrentFields, strings.ToLower(id))
	if err != nil {
		return nil, err
	}
	for i := range torrents {
		if strings.EqualFold(torrents[i].HashString, id) {
			item := torrents[i].item()
			return &item, nil
		}
	}
	return nil, ErrNotFound
}

func (t *transmission) Remove(ctx context.Context, id string, deleteData bool) error {
	if id == "" {
		return errors.New("downloadclient: transmission: empty download id")
	}
	return t.rpc(ctx, "torrent-remove", map[string]any{
		"ids":               []string{strings.ToLower(id)},
		"delete-local-data": deleteData,
	}, nil)
}

func (tt *transmissionTorrent) item() Item {
	item := Item{
		ID:       strings.ToLower(tt.HashString),
		Name:     tt.Name,
		Progress: tt.PercentDone,
		Size:     tt.TotalSize,
		SavePath: tt.DownloadDir,
		Labels:   tt.Labels,
	}
	if tt.ETA > 0 {
		item.ETASeconds = tt.ETA
	}
	if tt.DownloadDir != "" && tt.Name != "" {
		item.ContentPath = path.Join(tt.DownloadDir, tt.Name)
	}
	switch tt.Status {
	case 0: // stopped
		item.Status = statusPaused
		if tt.PercentDone >= 1 {
			item.Status = statusCompleted
		}
	case 4:
		item.Status = statusDownloading
	case 5, 6: // seed wait, seeding
		item.Status = statusSeeding
	default: // check wait, checking, download wait
		item.Status = statusQueued
	}
	// 1 and 2 are tracker warnings and errors, after which the torrent may
	// still transfer; only 3, a local error, stops it.
	if tt.Error != 0 {
		item.Error = tt.ErrorString
		if tt.Error == 3 {
			item.Status = statusError
		}
	}
	return item
}

// rpc calls one Transmission RPC method, performing the session id handshake
// when the server asks for it. out receives the response arguments.
func (t *transmission) rpc(ctx context.Context, method string, args, out any) error {
	payload, err := json.Marshal(map[string]any{"method": method, "arguments": args})
	if err != nil {
		return err
	}
	for attempt := 0; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.endpoint, bytes.NewReader(payload))
		if err != nil {
			return fmt.Errorf("downloadclient: transmission: %w", err)
		}
		req.Header.Set("Content-Type", "application/json")
		if t.cfg.Username != "" {
			req.SetBasicAuth(t.cfg.Username, t.cfg.Password)
		}
		t.mu.Lock()
		sessionID := t.sessionID
		t.mu.Unlock()
		if sessionID != "" {
			req.Header.Set(sessionIDHeader, sessionID)
		}

		resp, err := t.hc.Do(req)
		if err != nil {
			return fmt.Errorf("downloadclient: transmission unreachable: %w", err)
		}
		if resp.StatusCode == http.StatusConflict && attempt == 0 {
			t.mu.Lock()
			t.sessionID = resp.Header.Get(sessionIDHeader)
			t.mu.Unlock()
			drain(resp.Body)
			continue
		}
		err = decodeRPC(resp, out)
		drain(resp.Body)
		if err != nil {
			return fmt.Errorf("downloadclient: transmission %s: %w", method, err)
		}
		return nil
	}
}

func decodeRPC(resp *http.Response, out any) error {
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden:
		return fmt.Errorf("authentication failed (HTTP %d): check username, password and RPC whitelist", resp.StatusCode)
	default:
		return fmt.Errorf("unexpected HTTP %d: check host, port and URL base", resp.StatusCode)
	}
	var body struct {
		Result    string          `json:"result"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxResponseBytes)).Decode(&body); err != nil {
		return fmt.Errorf("invalid response: %w", err)
	}
	if body.Result != "success" {
		return fmt.Errorf("request failed: %s", body.Result)
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(body.Arguments, out); err != nil {
		return fmt.Errorf("invalid response arguments: %w", err)
	}
	return nil
}
