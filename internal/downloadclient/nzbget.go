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
	"slices"
	"strconv"
	"strings"
)

var errNZBGetAuth = errors.New("invalid NZBGet username or password")

type nzbget struct {
	cfg      Config
	hc       *http.Client
	endpoint string
}

func newNZBGet(cfg Config, hc *http.Client) *nzbget {
	return &nzbget{cfg: cfg, hc: hc, endpoint: baseURL(cfg, "") + "/jsonrpc"}
}

// Test checks the connection and credentials, and that NZBGet defines the
// category: it accepts downloads for an unknown one, but files them as if they
// had none.
func (n *nzbget) Test(ctx context.Context) error {
	var version string
	if err := n.rpc(ctx, "version", &version); err != nil {
		return err
	}
	if version == "" {
		return errors.New("downloadclient: nzbget: unexpected response: check host, port and URL base")
	}
	var config []struct{ Name, Value string }
	if err := n.rpc(ctx, "config", &config); err != nil {
		return err
	}
	for _, option := range config {
		if strings.HasPrefix(option.Name, "Category") && strings.HasSuffix(option.Name, ".Name") && n.labelled(option.Value) {
			return nil
		}
	}
	return fmt.Errorf("connected to NZBGet %s, but it has no category %q: add it under Settings → Categories", version, n.cfg.Label)
}

func (n *nzbget) labelled(category string) bool { return strings.EqualFold(category, n.cfg.Label) }

func (n *nzbget) Add(ctx context.Context, req AddRequest) (string, error) {
	if len(req.NZB) == 0 {
		return "", errors.New("downloadclient: nzbget: an NZB file is required")
	}
	name := req.Name
	if name == "" {
		name = "download"
	}
	filename, err := json.Marshal(strings.NewReplacer("/", "_", `\`, "_").Replace(name) + ".nzb")
	if err != nil {
		return "", err
	}
	category, err := json.Marshal(n.cfg.Label)
	if err != nil {
		return "", err
	}
	// append(NZBFilename, Content, Category, Priority, AddToTop, AddPaused,
	// DupeKey, DupeScore, DupeMode, PPParameters). The request is built by hand
	// so that the NZB is encoded once, straight into its place.
	head := append(append([]byte(`{"method":"append","params":[`), filename...), `,"`...)
	tail := append(append([]byte(`",`), category...), `,0,false,`...)
	tail = append(strconv.AppendBool(tail, req.Paused), `,"",0,"SCORE",[]]}`...)
	body := make([]byte, 0, len(head)+base64.StdEncoding.EncodedLen(len(req.NZB))+len(tail))
	body = append(base64.StdEncoding.AppendEncode(append(body, head...), req.NZB), tail...)

	var id int64
	if err := n.call(ctx, "append", body, &id); err != nil {
		return "", err
	}
	if id <= 0 {
		return "", errors.New("downloadclient: nzbget: the NZB was not accepted (duplicate or unreadable)")
	}
	return strconv.FormatInt(id, 10), nil
}

// nzbgetEntry is a queue group or a history record; each fills its own subset.
type nzbgetEntry struct {
	NZBID      int64
	Kind       string // history: "NZB", "URL" or "DUP"
	Name       string // history
	NZBName    string // queue
	Category   string
	Status     string
	FileSizeMB int64
	// queue
	RemainingSizeMB int64
	PausedSizeMB    int64
	// history
	DestDir  string
	FinalDir string // set when a post-processing script moved the files
}

// list returns the queue and history. The queue is read first, so that a job
// finishing in between is seen rather than missed.
func (n *nzbget) list(ctx context.Context) ([]Item, error) {
	var queue, history []nzbgetEntry
	if err := n.rpc(ctx, "listgroups", &queue, 0); err != nil {
		return nil, err
	}
	if err := n.rpc(ctx, "history", &history, false); err != nil {
		return nil, err
	}
	items := make([]Item, 0, len(queue)+len(history))
	seen := make(map[int64]bool, len(history))
	for i := range history {
		seen[history[i].NZBID] = true
		items = append(items, history[i].historyItem())
	}
	var rate int64 // bytes per second, asked for only when something downloads
	if slices.ContainsFunc(queue, func(e nzbgetEntry) bool { return e.Status == "DOWNLOADING" }) {
		var status struct{ DownloadRate int64 }
		if err := n.rpc(ctx, "status", &status); err != nil {
			return nil, err
		}
		rate = status.DownloadRate
	}
	for i := range queue {
		if !seen[queue[i].NZBID] {
			items = append(items, queue[i].queueItem(rate))
		}
	}
	return items, nil
}

func (n *nzbget) Items(ctx context.Context) ([]Item, error) {
	items, err := n.list(ctx)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(items, func(it Item) bool { return !n.labelled(it.Labels[0]) }), nil
}

func (n *nzbget) Item(ctx context.Context, id string) (*Item, error) {
	item, err := n.Lookup(ctx, id)
	if err == nil && !n.labelled(item.Labels[0]) {
		return nil, ErrNotFound
	}
	return item, err
}

func (n *nzbget) Lookup(ctx context.Context, id string) (*Item, error) {
	if id == "" {
		return nil, ErrNotFound
	}
	items, err := n.list(ctx)
	if err != nil {
		return nil, err
	}
	for i := range items {
		if items[i].ID == id {
			return &items[i], nil
		}
	}
	return nil, ErrNotFound
}

// Remove deletes a job from the queue, or else from the history. NZBGet itself
// decides which files of a finished job a history deletion takes with it.
func (n *nzbget) Remove(ctx context.Context, id string, deleteData bool) error {
	nzbID, err := strconv.ParseInt(id, 10, 64)
	if err != nil || nzbID <= 0 {
		return fmt.Errorf("downloadclient: nzbget: invalid download id %q", id)
	}
	ids := []int64{nzbID}
	var removed bool
	if err := n.rpc(ctx, "editqueue", &removed, "GroupFinalDelete", "", ids); err != nil || removed {
		return err
	}
	command := "HistoryDelete"
	if deleteData {
		command = "HistoryFinalDelete"
	}
	// false here means the job is already gone.
	return n.rpc(ctx, "editqueue", &removed, command, "", ids)
}

func (e *nzbgetEntry) queueItem(rate int64) Item {
	item := Item{
		ID: strconv.FormatInt(e.NZBID, 10), Name: e.NZBName, Size: e.FileSizeMB << 20, Labels: []string{e.Category},
	}
	if e.FileSizeMB > 0 {
		item.Progress = min(max(float64(e.FileSizeMB-e.RemainingSizeMB)/float64(e.FileSizeMB), 0), 1)
	}
	switch e.Status {
	case "QUEUED", "FETCHING":
		item.Status = statusQueued
	case "PAUSED":
		item.Status = statusPaused
	case "DOWNLOADING":
		item.Status = statusDownloading
		if rate > 0 {
			item.ETASeconds = max(e.RemainingSizeMB-e.PausedSizeMB, 0) << 20 / rate
		}
	default:
		// Post-processing (PP_QUEUED, UNPACKING, MOVING, …): downloaded, but
		// the files are not in place yet.
		item.Status, item.Progress = statusDownloading, 1
	}
	return item
}

// historyItem maps the "TOTAL/DETAIL" status of a finished job.
func (e *nzbgetEntry) historyItem() Item {
	item := Item{
		ID: strconv.FormatInt(e.NZBID, 10), Name: e.Name, Size: e.FileSizeMB << 20, Labels: []string{e.Category},
	}
	total, detail, _ := strings.Cut(e.Status, "/")
	// A failed script or a low health score still leaves the files to import.
	if total == "SUCCESS" || (total == "WARNING" && (detail == "SCRIPT" || detail == "HEALTH")) {
		item.Status, item.Progress = statusCompleted, 1
		item.ContentPath = e.FinalDir
		if item.ContentPath == "" {
			item.ContentPath = e.DestDir
		}
		return item
	}
	// Progress stays 0: a failed or deleted job must never look finished.
	item.Status, item.Error = statusError, "NZBGet: "+e.Status
	return item
}

// rpc calls a JSON-RPC method and decodes its result into out.
func (n *nzbget) rpc(ctx context.Context, method string, out any, params ...any) error {
	body, err := json.Marshal(struct {
		Method string `json:"method"`
		Params []any  `json:"params"`
	}{method, append([]any{}, params...)})
	if err != nil {
		return err
	}
	return n.call(ctx, method, body, out)
}

// call posts an encoded request. Errors never include the URL.
func (n *nzbget) call(ctx context.Context, method string, body []byte, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, n.endpoint, bytes.NewReader(body))
	if err != nil {
		return errors.New("downloadclient: nzbget: invalid URL")
	}
	req.Header.Set("Content-Type", "application/json")
	if n.cfg.Username != "" || n.cfg.Password != "" {
		req.SetBasicAuth(n.cfg.Username, n.cfg.Password)
	}
	resp, err := n.hc.Do(req)
	if err != nil {
		return fmt.Errorf("downloadclient: nzbget unreachable: %w", withoutURL(err))
	}
	defer drain(resp.Body)
	if resp.StatusCode == http.StatusUnauthorized {
		return fmt.Errorf("downloadclient: nzbget: %w", errNZBGetAuth)
	}
	reply := struct {
		Result any `json:"result"`
		Error  *struct {
			Message string `json:"message"`
		} `json:"error"`
	}{Result: out}
	err = json.NewDecoder(io.LimitReader(resp.Body, maxResponseBytes)).Decode(&reply)
	switch {
	case reply.Error != nil:
		return fmt.Errorf("downloadclient: nzbget %s: %s", method, reply.Error.Message)
	case resp.StatusCode != http.StatusOK:
		return fmt.Errorf("downloadclient: nzbget %s: unexpected HTTP %d", method, resp.StatusCode)
	case err != nil:
		return fmt.Errorf("downloadclient: nzbget %s: invalid response: %w", method, err)
	}
	return nil
}
