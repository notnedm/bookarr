package downloadclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// sabHistoryLimit bounds the history listed by Items.
const sabHistoryLimit = "200"

var errSABKey = errors.New("invalid SABnzbd API key")

type sabnzbd struct {
	cfg      Config
	hc       *http.Client
	endpoint string
}

// sabSlot is a queue or history entry; each fills its own subset.
type sabSlot struct {
	ID     string `json:"nzo_id"`
	Status string `json:"status"`

	// queue
	Filename   string `json:"filename"`
	Cat        string `json:"cat"`
	Percentage string `json:"percentage"`
	MB         string `json:"mb"`
	TimeLeft   string `json:"timeleft"` // [d:]h:mm:ss

	// history
	Name        string `json:"name"`
	Category    string `json:"category"`
	Bytes       int64  `json:"bytes"`
	Storage     string `json:"storage"`
	FailMessage string `json:"fail_message"`
}

type sabSlots struct {
	Slots []sabSlot `json:"slots"`
}

func newSABnzbd(cfg Config, hc *http.Client) *sabnzbd {
	return &sabnzbd{cfg: cfg, hc: hc, endpoint: baseURL(cfg, "") + "/api"}
}

func (s *sabnzbd) Test(ctx context.Context) error {
	// The queue needs the API key; the version, which anyone may read, shows
	// that this really is SABnzbd.
	var queue struct {
		Queue *sabSlots `json:"queue"`
	}
	if err := s.get(ctx, url.Values{"mode": {"queue"}, "limit": {"1"}}, &queue); err != nil {
		return err
	}
	var version struct {
		Version string `json:"version"`
	}
	if err := s.get(ctx, url.Values{"mode": {"version"}}, &version); err != nil {
		return err
	}
	if queue.Queue == nil || version.Version == "" {
		return errors.New("downloadclient: sabnzbd: unexpected response: check host, port and URL base")
	}
	return nil
}

// ensureCategory creates the configured category when SABnzbd lacks it, as it
// would otherwise file the job under the default one.
func (s *sabnzbd) ensureCategory(ctx context.Context) error {
	var cats struct {
		Categories []string `json:"categories"`
	}
	if err := s.get(ctx, url.Values{"mode": {"get_cats"}}, &cats); err != nil {
		return err
	}
	if slices.ContainsFunc(cats.Categories, s.labelled) {
		return nil
	}
	return s.get(ctx, url.Values{"mode": {"set_config"}, "section": {"categories"}, "keyword": {s.cfg.Label}}, nil)
}

func (s *sabnzbd) labelled(category string) bool { return strings.EqualFold(category, s.cfg.Label) }

func (s *sabnzbd) Add(ctx context.Context, req AddRequest) (string, error) {
	if len(req.NZB) == 0 {
		return "", errors.New("downloadclient: sabnzbd: an NZB file is required")
	}
	if err := s.ensureCategory(ctx); err != nil {
		slog.Warn("cannot ensure the SABnzbd category", "client", s.cfg.Name, "category", s.cfg.Label, "error", err)
	}
	name := req.Name
	if name == "" {
		name = "download"
	}
	priority := "-100" // the category's default
	if req.Paused {
		priority = "-2"
	}

	var buf bytes.Buffer
	form := multipart.NewWriter(&buf)
	for _, f := range [][2]string{{"cat", s.cfg.Label}, {"nzbname", name}, {"priority", priority}, {"pp", "3"}} {
		if err := form.WriteField(f[0], f[1]); err != nil {
			return "", err
		}
	}
	if _, err := form.CreateFormFile("name", strings.NewReplacer("/", "_", `\`, "_").Replace(name)+".nzb"); err != nil {
		return "", err
	}
	head := buf.Len()
	if err := form.Close(); err != nil {
		return "", err
	}
	// The NZB is sent from where it is, between the two halves of the form.
	framing := buf.Bytes()
	body := io.MultiReader(bytes.NewReader(framing[:head]), bytes.NewReader(req.NZB), bytes.NewReader(framing[head:]))

	var out struct {
		IDs []string `json:"nzo_ids"`
	}
	err := s.call(ctx, http.MethodPost, url.Values{"mode": {"addfile"}}, body,
		int64(len(framing)+len(req.NZB)), form.FormDataContentType(), &out)
	if err != nil {
		return "", err
	}
	if len(out.IDs) == 0 || out.IDs[0] == "" {
		return "", errors.New("downloadclient: sabnzbd: the NZB was not accepted (duplicate or unreadable)")
	}
	return out.IDs[0], nil
}

// list returns the queue and history entries matching the filters. The queue is
// read first, so that a job finishing in between is seen rather than missed.
func (s *sabnzbd) list(ctx context.Context, queueParams, historyParams url.Values) ([]Item, error) {
	var out struct {
		Queue   sabSlots `json:"queue"`
		History sabSlots `json:"history"`
	}
	queueParams.Set("mode", "queue")
	if err := s.get(ctx, queueParams, &out); err != nil {
		return nil, err
	}
	historyParams.Set("mode", "history")
	if err := s.get(ctx, historyParams, &out); err != nil {
		return nil, err
	}
	items := make([]Item, 0, len(out.Queue.Slots)+len(out.History.Slots))
	for i := range out.History.Slots {
		items = append(items, out.History.Slots[i].historyItem())
	}
	finished := len(items)
	for i := range out.Queue.Slots {
		id := out.Queue.Slots[i].ID
		if !slices.ContainsFunc(items[:finished], func(it Item) bool { return it.ID == id }) {
			items = append(items, out.Queue.Slots[i].queueItem())
		}
	}
	return items, nil
}

func (s *sabnzbd) Items(ctx context.Context) ([]Item, error) {
	items, err := s.list(ctx,
		url.Values{"category": {s.cfg.Label}},
		url.Values{"category": {s.cfg.Label}, "limit": {sabHistoryLimit}})
	if err != nil {
		return nil, err
	}
	// Versions that ignore the filter list everything.
	return slices.DeleteFunc(items, func(it Item) bool { return !slices.ContainsFunc(it.Labels, s.labelled) }), nil
}

func (s *sabnzbd) Item(ctx context.Context, id string) (*Item, error) {
	item, err := s.Lookup(ctx, id)
	if err == nil && !slices.ContainsFunc(item.Labels, s.labelled) {
		return nil, ErrNotFound
	}
	return item, err
}

func (s *sabnzbd) Lookup(ctx context.Context, id string) (*Item, error) {
	if id == "" {
		return nil, ErrNotFound
	}
	items, err := s.list(ctx, url.Values{"nzo_ids": {id}}, url.Values{"nzo_ids": {id}})
	if err != nil {
		return nil, err
	}
	for i := range items {
		if strings.EqualFold(items[i].ID, id) {
			return &items[i], nil
		}
	}
	return nil, ErrNotFound
}

func (s *sabnzbd) Remove(ctx context.Context, id string, deleteData bool) error {
	// SABnzbd reads "all" and comma lists as several jobs.
	if id == "" || id == "all" || strings.Contains(id, ",") {
		return fmt.Errorf("downloadclient: sabnzbd: invalid download id %q", id)
	}
	params := url.Values{"mode": {"queue"}, "name": {"delete"}, "value": {id}}
	if deleteData {
		params.Set("del_files", "1")
	}
	var out struct {
		IDs []string `json:"nzo_ids"`
	}
	if err := s.get(ctx, params, &out); err != nil {
		return err
	}
	if slices.Contains(out.IDs, id) {
		return nil
	}
	params.Set("mode", "history")
	return s.get(ctx, params, nil)
}

func (sl *sabSlot) queueItem() Item {
	item := Item{ID: sl.ID, Name: sl.Filename, Labels: []string{sl.Cat}, ETASeconds: clockSeconds(sl.TimeLeft)}
	if mb, err := strconv.ParseFloat(sl.MB, 64); err == nil {
		item.Size = int64(mb * (1 << 20))
	}
	if pct, err := strconv.ParseFloat(sl.Percentage, 64); err == nil {
		item.Progress = min(max(pct/100, 0), 1)
	}
	switch sl.Status {
	case "Paused":
		item.Status = statusPaused
	case "Downloading":
		item.Status = statusDownloading
	case "Extracting", "Verifying", "Repairing", "Moving", "Running", "QuickCheck":
		item.Status, item.Progress = statusDownloading, 1
	default: // Queued, Grabbing, Fetching, Propagating
		item.Status = statusQueued
	}
	return item
}

func (sl *sabSlot) historyItem() Item {
	item := Item{ID: sl.ID, Name: sl.Name, Size: sl.Bytes, Labels: []string{sl.Category}}
	switch sl.Status {
	case "Completed":
		item.Status, item.Progress, item.ContentPath = statusCompleted, 1, sl.Storage
	case "Failed":
		// Progress stays 0: a failed job must never look finished.
		item.Status, item.Error = statusError, sl.FailMessage
	default:
		// Post-processing, including waiting for it: downloaded, but the files
		// are not in place yet.
		item.Status, item.Progress = statusDownloading, 1
	}
	return item
}

// clockSeconds parses SABnzbd's [d:]h:mm:ss durations, returning 0 when it
// cannot.
func clockSeconds(clock string) int64 {
	var total int64
	units := [...]int64{1, 60, 3600, 86400}
	parts := strings.Split(clock, ":")
	if len(parts) > len(units) {
		return 0
	}
	for i, part := range parts {
		n, err := strconv.ParseInt(part, 10, 64)
		if err != nil {
			return 0
		}
		total += n * units[len(parts)-1-i]
	}
	return total
}

func (s *sabnzbd) get(ctx context.Context, params url.Values, out any) error {
	return s.call(ctx, http.MethodGet, params, nil, 0, "", out)
}

// call performs one API request and decodes the response into out. Errors never
// include the request URL, which carries the API key.
func (s *sabnzbd) call(ctx context.Context, method string, params url.Values, body io.Reader, size int64, contentType string, out any) error {
	mode := params.Get("mode")
	params.Set("output", "json")
	params.Set("apikey", s.cfg.APIKey)
	req, err := http.NewRequestWithContext(ctx, method, s.endpoint+"?"+params.Encode(), body)
	if err != nil {
		return errors.New("downloadclient: sabnzbd: invalid URL")
	}
	if body != nil {
		req.ContentLength = size
		req.Header.Set("Content-Type", contentType)
	}
	if s.cfg.Username != "" { // a reverse proxy may ask for it
		req.SetBasicAuth(s.cfg.Username, s.cfg.Password)
	}
	resp, err := s.hc.Do(req)
	if err != nil {
		return fmt.Errorf("downloadclient: sabnzbd unreachable: %w", withoutURL(err))
	}
	defer drain(resp.Body)
	if err := decodeSAB(resp, out); err != nil {
		return fmt.Errorf("downloadclient: sabnzbd %s: %w", mode, err)
	}
	return nil
}

// decodeSAB reports API errors, which arrive as {"status":false,"error":…} or,
// from some versions and checks, as plain text.
func decodeSAB(resp *http.Response, out any) error {
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return err
	}
	var failure struct {
		Error string `json:"error"`
	}
	jsonErr := json.Unmarshal(data, &failure)
	message := failure.Error
	if jsonErr != nil {
		message = strings.TrimSpace(string(data[:min(len(data), 200)]))
	}
	switch {
	case strings.Contains(message, "API Key"):
		return errSABKey
	case failure.Error != "":
		return fmt.Errorf("request failed: %s", failure.Error)
	case resp.StatusCode != http.StatusOK:
		return fmt.Errorf("unexpected HTTP %d: %q", resp.StatusCode, message)
	case jsonErr != nil:
		return fmt.Errorf("invalid response: %w", jsonErr)
	case out == nil:
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("invalid response: %w", err)
	}
	return nil
}
