package irc

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	maxZipEntries    = 10_000
	maxZipBytes      = maxFileBytes
	maxMessageLength = 200
	// maxZipDirectoryBytes bounds an archive's file list, which is read into
	// memory whole before its entries can be counted.
	maxZipDirectoryBytes = 8 << 20
)

// fileRequest is a file asked of a bot and not yet offered.
type fileRequest struct {
	bot, key string // folded nick and file name
	line     string // the message that asks for it
	offer    chan offer
	notice   chan botNotice
	turn     chan struct{} // signalled when a held request may be sent
	held     bool          // guarded by session.mu
}

func (r *fileRequest) same(o *fileRequest) bool { return r.bot == o.bot && r.key == o.key }

// botNotice is a notice about a pending request; certain reports that it can be
// meant for no other.
type botNotice struct {
	text    string
	certain bool
}

// link is a download's hold on a session and, once asked, its pending request.
type link struct {
	session *session
	request *fileRequest
}

// ask registers the request, expecting the offer first, and sends its line to
// the channel unless it is held.
func (l *link) ask(ctx context.Context, src Source, st state) error {
	l.request = &fileRequest{
		bot: fold(st.Bot), key: fileKey(st.File), line: "PRIVMSG " + src.Channel + " :" + string(st.Line),
		offer: make(chan offer, 1), notice: make(chan botNotice, 8), turn: make(chan struct{}, 1),
	}
	if !l.session.addRequest(l.request) {
		return nil
	}
	return l.session.send(ctx, l.request.line)
}

func (l *link) close() {
	if l.request != nil {
		l.session.removeRequest(l.request)
	}
	l.session.release()
}

// errNoSource marks an indexer that can no longer be resolved, which no retry
// fixes.
var errNoSource = errors.New("irc: the IRC indexer is not available")

// reach returns the held session of the download's indexer, checking that the
// bot is there.
func (m *Manager) reach(ctx context.Context, cfg ClientConfig, st state) (Source, *session, error) {
	if cfg.Source == nil {
		return Source{}, nil, errNoSource
	}
	src, err := cfg.Source(ctx, st.IndexerID)
	if err != nil {
		return Source{}, nil, fmt.Errorf("%w: %w", errNoSource, err)
	}
	s, err := m.acquire(ctx, src)
	if err != nil {
		return Source{}, nil, err
	}
	if !s.hasMember(st.Bot) {
		s.release()
		return Source{}, nil, fmt.Errorf("irc: %s is offline", st.Bot)
	}
	return src, s, nil
}

// request reaches the bot and asks it for the file.
func (m *Manager) request(ctx context.Context, d *download, st state) (*link, error) {
	src, s, err := m.reach(ctx, d.cfg, st)
	if err != nil {
		return nil, err
	}
	l := &link{session: s}
	if err := l.ask(ctx, src, st); err != nil {
		l.close()
		return nil, err
	}
	return l, nil
}

// run waits for a download's offer and receives it, asking again after a lost
// connection. l is nil when nothing has been asked yet.
func (m *Manager) run(ctx context.Context, d *download, l *link) {
	defer func() {
		if l != nil {
			l.close()
		}
		m.finish(d)
	}()
	d.mu.Lock()
	st := d.st
	d.mu.Unlock()
	timedOut := fmt.Sprintf("%s didn't send the file within 3 hours", st.Bot)
	timeout := time.NewTimer(m.offerTimeout)
	defer timeout.Stop()
	delay := m.retryMin

	// pause waits before asking again; false ends the download.
	pause := func() bool {
		select {
		case <-time.After(delay):
			delay = min(2*delay, 10*m.retryMin)
			return true
		case <-timeout.C:
			m.fail(d, timedOut)
		case <-ctx.Done():
		}
		return false
	}

	for {
		if l == nil {
			var err error
			if l, err = m.request(ctx, d, st); err != nil {
				switch {
				case ctx.Err() != nil:
					return
				case errors.Is(err, errNoSource):
					m.fail(d, err.Error())
					return
				}
				m.note(d, err.Error())
				if !pause() {
					return
				}
				continue
			}
		}
		var o offer
		select {
		case o = <-l.request.offer:
		case n := <-l.request.notice:
			if n.certain && strings.Contains(strings.ToLower(n.text), "try another server") {
				m.fail(d, oneLine(n.text, maxMessageLength))
				return
			}
			m.note(d, n.text)
			continue
		case <-l.request.turn:
			if err := l.session.send(ctx, l.request.line); err != nil {
				m.logger.Debug("irc: asking again", "file", st.File, "error", err) // the closed session is handled below
			}
			continue
		case <-l.session.done:
			select {
			case o = <-l.request.offer:
			default:
				l.close()
				l = nil
				if !pause() {
					return
				}
				continue
			}
		case <-timeout.C:
			m.fail(d, timedOut)
			return
		case <-ctx.Done():
			return
		}
		if err := m.transfer(ctx, d, l.session.local, o); err != nil {
			if ctx.Err() == nil {
				m.fail(d, err.Error())
			}
			return
		}
		m.update(d, func(st *state) { st.Status, st.Message = stateCompleted, "" })
		return
	}
}

// finish drops a download whose goroutine ends. Remove keeps its own entry
// until the files are gone.
func (m *Manager) finish(d *download) {
	d.cancel()
	m.mu.Lock()
	if !d.removed && m.downloads[d.dir] == d {
		delete(m.downloads, d.dir)
	}
	m.mu.Unlock()
	close(d.done)
	m.wg.Done()
}

func (m *Manager) update(d *download, change func(*state)) {
	d.mu.Lock()
	defer d.mu.Unlock()
	change(&d.st)
	if err := d.saveLocked(); err != nil {
		m.logger.Error("irc: saving a download", "file", d.st.File, "error", err)
	}
}

func (m *Manager) note(d *download, text string) {
	if text = oneLine(text, maxMessageLength); text != "" {
		m.update(d, func(st *state) { st.Message = text })
	}
}

func (m *Manager) fail(d *download, reason string) {
	m.logger.Warn("irc: download failed", "file", d.st.File, "reason", reason)
	m.update(d, func(st *state) { st.Status, st.Error = stateFailed, reason })
}

// transfer receives the offered file into content/, unpacking a .zip.
func (m *Manager) transfer(ctx context.Context, d *download, local bool, o offer) error {
	d.received.Store(0)
	m.update(d, func(st *state) {
		st.Status, st.Size, st.Message = stateDownloading, o.size, ""
		d.started = time.Now()
	})
	content := filepath.Join(d.dir, contentDir)
	if err := os.RemoveAll(content); err != nil {
		return err
	}
	if err := os.MkdirAll(content, 0o755); err != nil {
		return err
	}
	name := safeName(o.name)
	target := filepath.Join(content, name)
	part := target + ".part"
	f, err := os.Create(part)
	if err != nil {
		return err
	}
	err = errors.Join(receive(ctx, o, local, f, maxFileBytes, &d.received), f.Close())
	if err != nil {
		_ = os.Remove(part)
		return err
	}
	if !strings.EqualFold(filepath.Ext(name), ".zip") {
		return os.Rename(part, target)
	}
	// Moved out of content so that no entry can collide with the archive.
	archive := filepath.Join(d.dir, "payload.zip")
	if err := os.Rename(part, archive); err != nil {
		return err
	}
	defer os.Remove(archive)
	if err := unzip(ctx, archive, content, maxZipEntries, maxZipBytes); err != nil {
		_ = os.RemoveAll(content)
		return fmt.Errorf("unpacking %s: %w", name, err)
	}
	return nil
}

// unzip extracts the regular files of archive into dir. Entries that would leave
// it, too many entries and too much data are errors.
func unzip(ctx context.Context, archive, dir string, maxEntries int, maxBytes int64) error {
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	src := &budgetReaderAt{r: f, left: maxZipDirectoryBytes}
	zr, err := zip.NewReader(src, info.Size())
	if err != nil {
		return err
	}
	src.unlimited = true
	if len(zr.File) > maxEntries {
		return fmt.Errorf("the archive has more than %d entries", maxEntries)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()

	left := maxBytes
	for _, entry := range zr.File {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := filepath.FromSlash(strings.ReplaceAll(entry.Name, `\`, "/"))
		if !filepath.IsLocal(name) {
			return fmt.Errorf("the archive entry %q points outside the folder", entry.Name)
		}
		if !entry.Mode().IsRegular() {
			continue // folders come with their files; links are not followed
		}
		if err := root.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			return err
		}
		n, err := extract(ctx, root, name, entry, left)
		if err != nil {
			return err
		}
		if left -= n; left < 0 {
			return fmt.Errorf("the archive unpacks to more than %d bytes", maxBytes)
		}
	}
	return nil
}

// extract writes at most limit+1 bytes of entry, so the caller sees an overrun.
func extract(ctx context.Context, root *os.Root, name string, entry *zip.File, limit int64) (int64, error) {
	r, err := entry.Open()
	if err != nil {
		return 0, err
	}
	defer r.Close()
	w, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(w, &contextReader{ctx: ctx, r: io.LimitReader(r, limit+1)})
	return n, errors.Join(err, w.Close())
}

// contextReader stops a copy once ctx is done.
type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (c *contextReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

// budgetReaderAt fails once more than left bytes have been asked of it, until
// it is made unlimited.
type budgetReaderAt struct {
	r         io.ReaderAt
	left      int64
	unlimited bool
}

func (b *budgetReaderAt) ReadAt(p []byte, off int64) (int, error) {
	if !b.unlimited {
		if b.left -= int64(len(p)); b.left < 0 {
			return 0, errors.New("the archive's list of files is too large")
		}
	}
	return b.r.ReadAt(p, off)
}
