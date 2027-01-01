package irc

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/notnedm/bookarr/internal/downloadclient"
)

const (
	stateFile   = "state.json"
	contentDir  = "content"
	itemIDBytes = 8

	stateRequested   = "requested"
	stateDownloading = "downloading"
	stateCompleted   = "completed"
	stateFailed      = "failed"
)

// state is the on-disk record of one download.
type state struct {
	IndexerID int64     `json:"indexerId"`
	Bot       string    `json:"bot"`
	Line      []byte    `json:"line"` // not necessarily UTF-8
	File      string    `json:"file"`
	Size      int64     `json:"size"`
	Status    string    `json:"status"`
	Error     string    `json:"error,omitempty"`
	Message   string    `json:"message,omitempty"`
	AddedAt   time.Time `json:"addedAt"`
}

func (s state) active() bool { return s.Status == stateRequested || s.Status == stateDownloading }

type client struct {
	m   *Manager
	cfg ClientConfig
}

// Client returns the built-in "irc" download client for cfg.
func (m *Manager) Client(cfg ClientConfig) downloadclient.Client {
	return &client{m: m, cfg: cfg}
}

// Test checks that the download directory is absolute, exists or can be
// created, and is writable.
func (c *client) Test(context.Context) error {
	if !filepath.IsAbs(c.cfg.DownloadDir) {
		return fmt.Errorf("irc: the download folder %q is not an absolute path", c.cfg.DownloadDir)
	}
	if err := os.MkdirAll(c.cfg.DownloadDir, 0o755); err != nil {
		return fmt.Errorf("irc: creating the download folder: %w", err)
	}
	f, err := os.CreateTemp(c.cfg.DownloadDir, ".bookarr-test-*")
	if err != nil {
		return fmt.Errorf("irc: the download folder is not writable: %w", err)
	}
	return errors.Join(f.Close(), os.Remove(f.Name()))
}

// Add asks the bot for the file. The bot must be in the channel.
func (c *client) Add(ctx context.Context, req downloadclient.AddRequest) (string, error) {
	r := req.IRC
	if r == nil {
		return "", errors.New("irc: only IRC releases can be downloaded")
	}
	if r.Bot == "" || r.File == "" || r.Line == "" || strings.ContainsAny(r.Line, "\x00\r\n\x01") {
		return "", errors.New("irc: incomplete or malformed request")
	}
	if !filepath.IsAbs(c.cfg.DownloadDir) {
		return "", fmt.Errorf("irc: the download folder %q is not an absolute path", c.cfg.DownloadDir)
	}
	st := state{
		IndexerID: r.IndexerID, Bot: r.Bot, Line: []byte(r.Line), File: r.File, Size: r.Size,
		Status: stateRequested, AddedAt: time.Now().UTC(),
	}
	src, s, err := c.m.reach(ctx, c.cfg, st)
	if err != nil {
		return "", err
	}
	// link takes over the hold on s.
	link := &link{session: s}

	var raw [itemIDBytes]byte
	_, _ = rand.Read(raw[:]) // never fails
	id := hex.EncodeToString(raw[:])
	dir := filepath.Join(c.cfg.DownloadDir, id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		link.close()
		return "", fmt.Errorf("irc: creating the download folder: %w", err)
	}

	d := &download{dir: dir, cfg: c.cfg, st: st, done: make(chan struct{})}
	runCtx, err := c.m.register(d)
	if err == nil {
		err = d.save()
		if err == nil {
			err = link.ask(ctx, src, st)
		}
		if err != nil {
			c.m.finish(d)
		}
	}
	if err != nil {
		link.close()
		_ = os.RemoveAll(dir)
		return "", err
	}
	go c.m.run(runCtx, d, link)
	return id, nil
}

// register tracks a download and counts its goroutine. The caller must either
// start run or call finish.
func (m *Manager) register(d *download) (context.Context, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.registerLocked(d)
}

func (m *Manager) registerLocked(d *download) (context.Context, error) {
	if m.ctx.Err() != nil {
		return nil, errManagerClosed
	}
	ctx, cancel := context.WithCancel(m.ctx)
	d.cancel = cancel
	m.downloads[d.dir] = d
	m.wg.Add(1)
	return ctx, nil
}

func (c *client) validID(id string) bool {
	if len(id) != 2*itemIDBytes || id != strings.ToLower(id) {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil
}

// Items lists the downloads in the folder, requesting again those a restart
// interrupted.
func (c *client) Items(context.Context) ([]downloadclient.Item, error) {
	entries, err := os.ReadDir(c.cfg.DownloadDir)
	if errors.Is(err, fs.ErrNotExist) {
		return []downloadclient.Item{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("irc: reading the download folder: %w", err)
	}
	items := make([]downloadclient.Item, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() || !c.validID(e.Name()) {
			continue
		}
		item, err := c.item(e.Name())
		switch {
		case errors.Is(err, downloadclient.ErrNotFound):
		case err != nil:
			c.m.logger.Warn("irc: unreadable download", "id", e.Name(), "error", err)
		default:
			items = append(items, *item)
		}
	}
	return items, nil
}

func (c *client) Item(_ context.Context, id string) (*downloadclient.Item, error) {
	if !c.validID(id) {
		return nil, downloadclient.ErrNotFound
	}
	return c.item(id)
}

// Lookup is Item: the IRC client has no labels.
func (c *client) Lookup(ctx context.Context, id string) (*downloadclient.Item, error) {
	return c.Item(ctx, id)
}

func (c *client) item(id string) (*downloadclient.Item, error) {
	dir := filepath.Join(c.cfg.DownloadDir, id)
	m := c.m
	m.mu.Lock()
	defer m.mu.Unlock()

	d := m.downloads[dir]
	if d == nil {
		st, err := readState(dir)
		if err != nil {
			return nil, err
		}
		d = &download{dir: dir, cfg: c.cfg, st: st, done: make(chan struct{})}
		if st.active() {
			// Interrupted by a restart: ask again.
			d.st.Status = stateRequested
			ctx, err := m.registerLocked(d)
			if err != nil {
				return nil, err
			}
			go m.run(ctx, d, nil)
		}
	} else if d.removed {
		return nil, downloadclient.ErrNotFound
	}
	item := d.item(id)
	return &item, nil
}

// Remove stops a download. deleteData deletes its folder; otherwise only the
// record goes.
func (c *client) Remove(_ context.Context, id string, deleteData bool) error {
	if !c.validID(id) {
		return downloadclient.ErrNotFound
	}
	dir := filepath.Join(c.cfg.DownloadDir, id)
	m := c.m
	m.mu.Lock()
	d := m.downloads[dir]
	if d == nil {
		// Keep a concurrent listing from resuming what is being removed.
		d = &download{dir: dir, done: make(chan struct{}), cancel: func() {}}
		close(d.done)
		m.downloads[dir] = d
	}
	d.removed = true
	m.mu.Unlock()
	d.cancel()
	<-d.done

	var err error
	if deleteData {
		err = os.RemoveAll(dir)
	} else if err = os.Remove(filepath.Join(dir, stateFile)); errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	m.mu.Lock()
	delete(m.downloads, dir)
	m.mu.Unlock()
	if err != nil {
		return fmt.Errorf("irc: removing the download: %w", err)
	}
	return nil
}

func readState(dir string) (state, error) {
	b, err := os.ReadFile(filepath.Join(dir, stateFile))
	if errors.Is(err, fs.ErrNotExist) {
		return state{}, downloadclient.ErrNotFound
	}
	if err != nil {
		return state{}, fmt.Errorf("irc: reading the download state: %w", err)
	}
	var st state
	if err := json.Unmarshal(b, &st); err != nil {
		return state{}, fmt.Errorf("irc: reading the download state: %w", err)
	}
	return st, nil
}

// download is one tracked item.
type download struct {
	dir    string
	cfg    ClientConfig
	cancel context.CancelFunc
	done   chan struct{} // closed when its goroutine has returned
	// removed is guarded by Manager.mu.
	removed bool

	received atomic.Int64

	mu      sync.Mutex
	st      state
	started time.Time // of the transfer
}

// save writes the state file atomically.
func (d *download) save() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.saveLocked()
}

func (d *download) saveLocked() error {
	b, err := json.Marshal(d.st)
	if err != nil {
		return err
	}
	tmp := filepath.Join(d.dir, stateFile+".tmp")
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return fmt.Errorf("irc: saving the download state: %w", err)
	}
	if err := os.Rename(tmp, filepath.Join(d.dir, stateFile)); err != nil {
		return fmt.Errorf("irc: saving the download state: %w", err)
	}
	return nil
}

func (d *download) item(id string) downloadclient.Item {
	d.mu.Lock()
	defer d.mu.Unlock()
	item := downloadclient.Item{ID: id, Name: d.st.File, Size: d.st.Size, SavePath: d.dir}
	switch d.st.Status {
	case stateRequested:
		item.Status, item.Message = "queued", d.st.Message
	case stateDownloading:
		item.Status = "downloading"
		got := d.received.Load()
		if d.st.Size > 0 {
			item.Progress = min(float64(got)/float64(d.st.Size), 0.999)
		}
		if elapsed := time.Since(d.started).Seconds(); got > 0 && elapsed > 0 {
			item.ETASeconds = int64(float64(d.st.Size-got) / (float64(got) / elapsed))
		}
	case stateCompleted:
		item.Status, item.Progress = "completed", 1
		item.ContentPath = filepath.Join(d.dir, contentDir)
	default:
		item.Status, item.Error = "error", d.st.Error
	}
	return item
}
