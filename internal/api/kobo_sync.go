package api

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/notnedm/bookarr/internal/store"
)

const (
	koboSyncHeader = "x-kobo-synctoken"
	koboTokenStart = "bookarr."
	koboBatch      = 100 // books per sync response
	koboTime       = "2006-01-02T15:04:05Z"
	koboGenre      = "00000000-0000-0000-0000-000000000001"
)

type koboName struct{ Name string }

type koboEntitlement struct {
	Accessibility       string
	ActivePeriod        struct{ From string }
	Created             string
	CrossRevisionId     string
	Id                  string
	IsRemoved           bool
	IsHiddenFromArchive bool
	IsLocked            bool
	LastModified        string
	OriginCategory      string
	RevisionId          string
	Status              string
}

type koboDownload struct {
	Format   string
	Size     int64
	Url      string
	Platform string
}

type koboSeries struct {
	Id          string
	Name        string
	Number      string
	NumberFloat float64
}

type koboMetadata struct {
	Categories              []string
	ContributorRoles        []koboName
	Contributors            []string
	CoverImageId            string
	CrossRevisionId         string
	CurrentDisplayPrice     map[string]any
	CurrentLoveDisplayPrice map[string]any
	Description             string
	DownloadUrls            []koboDownload
	EntitlementId           string
	ExternalIds             []string
	Genre                   string
	IsEligibleForKoboLove   bool
	IsInternetArchive       bool
	IsPreOrder              bool
	IsSocialEnabled         bool
	Language                string
	PhoneticPronunciations  struct{}
	PublicationDate         string `json:",omitempty"`
	Publisher               struct{ Imprint, Name string }
	RevisionId              string
	Series                  *koboSeries `json:",omitempty"`
	Title                   string
	WorkId                  string
}

type koboChange struct {
	BookEntitlement koboEntitlement
	BookMetadata    koboMetadata
	ReadingState    *koboReadingState `json:",omitempty"` // new books only
}

type koboReadingState struct {
	Created           string
	CurrentBookmark   struct{ LastModified string }
	EntitlementId     string
	LastModified      string
	PriorityTimestamp string
	Statistics        struct{ LastModified string }
	StatusInfo        struct {
		LastModified        string
		Status              string
		TimesStartedReading int
	}
}

// koboUnread is the reading state of a book not yet opened. It is dated when the
// book was added, so anything the device recorded since is newer.
func koboUnread(id string, added time.Time) *koboReadingState {
	t := added.UTC().Format(koboTime)
	s := &koboReadingState{Created: t, EntitlementId: id, LastModified: t, PriorityTimestamp: t}
	s.CurrentBookmark.LastModified, s.Statistics.LastModified, s.StatusInfo.LastModified = t, t, t
	s.StatusInfo.Status = "ReadyToRead"
	return s
}

// koboItem is one element of the sync response; exactly one field is set.
type koboItem struct {
	NewEntitlement     *koboChange `json:",omitempty"`
	ChangedEntitlement *koboChange `json:",omitempty"`
}

// koboUUID derives a stable UUID from s.
func koboUUID(s string) string {
	sum := sha256.Sum256([]byte("bookarr-kobo:" + s))
	b := sum[:16]
	b[6] = b[6]&0x0f | 0x80 // version 8: custom
	b[8] = b[8]&0x3f | 0x80
	h := hex.EncodeToString(b)
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

// koboBookUUID is the identity of a book on devices. It follows the provider
// id, so a book deleted and added again is the same book.
func koboBookUUID(b store.KoboLibraryBook) string { return koboUUID(b.ForeignID) }

// koboVersion fingerprints everything sent about b, to notice changes.
func koboVersion(endpoint string, b store.KoboLibraryBook) string {
	h := sha256.New()
	// The endpoint is part of the URLs the device stores.
	base, _, _ := strings.Cut(endpoint, koboPath)
	fmt.Fprintf(h, "%q %q %q %q %q %q %q %q %q %q %q %d %d %d",
		base, b.Title, b.Authors, b.Description, b.CoverURL, b.Language, b.Publisher, b.PublishedDate, b.Series,
		b.SeriesPosition, b.File.Path, b.File.ID, b.File.Size, b.File.AddedAt.Unix())
	return hex.EncodeToString(h.Sum(nil)[:16])
}

func koboBookEntitlement(id string, created time.Time, removed bool) koboEntitlement {
	now := time.Now().UTC().Format(koboTime)
	e := koboEntitlement{
		Accessibility: "Full", Created: created.UTC().Format(koboTime), CrossRevisionId: id, Id: id,
		IsRemoved: removed, LastModified: now, OriginCategory: "Imported", RevisionId: id, Status: "Active",
	}
	e.ActivePeriod.From = now
	return e
}

// emptyKoboMetadata has the fields every book sends, without any download.
func emptyKoboMetadata(id, title string) koboMetadata {
	return koboMetadata{
		Categories: []string{koboGenre}, ContributorRoles: []koboName{}, Contributors: []string{},
		CoverImageId: id, CrossRevisionId: id,
		CurrentDisplayPrice:     map[string]any{"CurrencyCode": "USD", "TotalAmount": 0},
		CurrentLoveDisplayPrice: map[string]any{"TotalAmount": 0},
		DownloadUrls:            []koboDownload{}, EntitlementId: id, ExternalIds: []string{}, Genre: koboGenre,
		IsSocialEnabled: true, Language: "en", RevisionId: id, Title: title, WorkId: id,
	}
}

func koboBookMetadata(endpoint string, b store.KoboLibraryBook) koboMetadata {
	id := koboBookUUID(b)
	m := emptyKoboMetadata(id, b.Title)
	if b.Authors != "" {
		m.Contributors = strings.Split(b.Authors, "\x1f")
		for _, name := range m.Contributors {
			m.ContributorRoles = append(m.ContributorRoles, koboName{name})
		}
	}
	m.Description = b.Description
	m.Language = cmp.Or(b.Language, m.Language)
	m.Publisher.Name = b.Publisher
	for _, layout := range []string{time.DateOnly, "2006-01", "2006"} {
		if t, err := time.Parse(layout, b.PublishedDate); err == nil {
			m.PublicationDate = t.Format(koboTime)
			break
		}
	}
	if b.Series != "" {
		number, _ := strconv.ParseFloat(b.SeriesPosition, 64) // 0 = unnumbered
		m.Series = &koboSeries{Id: koboUUID("series:" + b.Series), Name: b.Series, Number: b.SeriesPosition, NumberFloat: number}
	}
	// The size is the EPUB's: the KEPUB only exists while it is downloaded.
	m.DownloadUrls = []koboDownload{{Format: "KEPUB", Size: b.File.Size, Url: endpoint + "/download/" + id, Platform: "Generic"}}
	return m
}

// koboAck reads the last batch the device received from its sync token; 0 for a
// device that has no token of ours.
func koboAck(token string) int64 {
	n, _ := strings.CutPrefix(token, koboTokenStart)
	ack, err := strconv.ParseInt(n, 10, 64)
	if err != nil || ack < 0 || n == token {
		return 0
	}
	return ack
}

type koboPending struct {
	row    store.KoboBook
	resend bool // sent in a batch the device never acknowledged
	item   koboItem
}

// koboPlan compares the library with what the device was told and returns the
// next batch, the rows that record it, and whether more remains.
//
// A batch is numbered ack+1. The device returns that number with its next sync,
// so anything numbered above ack was lost on the way and is sent again.
func koboPlan(endpoint string, ack int64, library []store.KoboLibraryBook, sent []store.KoboBook) (items []koboItem, rows []store.KoboBook, more bool) {
	rev := ack + 1
	known := make(map[string]store.KoboBook, len(sent))
	for _, row := range sent {
		known[row.UUID] = row
	}
	var pending []koboPending
	for _, b := range library {
		id, version := koboBookUUID(b), koboVersion(endpoint, b)
		old, ok := known[id]
		delete(known, id)
		resend := ok && old.Rev > ack
		if ok && (old.State == store.KoboDeclined || old.State == store.KoboSent && old.Version == version && !resend) {
			continue
		}
		p := koboPending{
			row:    store.KoboBook{UUID: id, MediaID: b.MediaID, Title: b.Title, Version: version, State: store.KoboSent, FirstRev: rev, Rev: rev},
			resend: resend,
		}
		change := &koboChange{BookEntitlement: koboBookEntitlement(id, b.AddedAt, false), BookMetadata: koboBookMetadata(endpoint, b)}
		if ok && old.State == store.KoboSent && old.FirstRev <= ack {
			p.row.FirstRev = old.FirstRev
			p.item.ChangedEntitlement = change
		} else {
			change.ReadingState = koboUnread(id, b.AddedAt)
			p.item.NewEntitlement = change
		}
		pending = append(pending, p)
	}
	// What is left of known is no longer in the library.
	for _, old := range sent {
		if _, gone := known[old.UUID]; !gone {
			continue
		}
		resend := old.Rev > ack
		if old.State == store.KoboDeclined || old.State == store.KoboRemoved && !resend {
			continue
		}
		old.State, old.Rev = store.KoboRemoved, rev
		pending = append(pending, koboPending{row: old, resend: resend, item: koboItem{ChangedEntitlement: &koboChange{
			BookEntitlement: koboBookEntitlement(old.UUID, time.Now(), true), BookMetadata: emptyKoboMetadata(old.UUID, old.Title),
		}}})
	}
	// Lost books go first: the next acknowledgement covers this batch's number,
	// so none of them may be left for later.
	slices.SortStableFunc(pending, func(a, b koboPending) int {
		switch {
		case a.resend == b.resend:
			return 0
		case a.resend:
			return -1
		}
		return 1
	})
	if more = len(pending) > koboBatch; more {
		pending = pending[:koboBatch]
	}
	items = make([]koboItem, len(pending))
	rows = make([]store.KoboBook, len(pending))
	for i, p := range pending {
		items[i], rows[i] = p.item, p.row
	}
	return items, rows, more
}

func (s *Server) handleKoboSync(w http.ResponseWriter, r *http.Request, k koboRequest) {
	ctx := r.Context()
	ack := koboAck(r.Header.Get(koboSyncHeader))
	library, err := s.Store.KoboLibrary(ctx, k.device.UserID, k.device.KeepFinished, 0)
	if err != nil {
		s.koboFail(w, r, err)
		return
	}
	// Without a token the device is new or was reset: it has nothing.
	var sent []store.KoboBook
	if ack > 0 {
		if sent, err = s.Store.KoboBooks(ctx, k.device.ID); err != nil {
			s.koboFail(w, r, err)
			return
		}
	}
	items, rows, more := koboPlan(k.endpoint, ack, library, sent)
	if err := s.Store.SaveKoboSync(ctx, k.device.ID, ack == 0, rows); err != nil {
		s.koboFail(w, r, err)
		return
	}
	if len(items) > 0 {
		ack++
	}
	w.Header().Set(koboSyncHeader, koboTokenStart+strconv.FormatInt(ack, 10))
	if more {
		w.Header().Set("x-kobo-sync", "continue")
	}
	writeJSON(w, http.StatusOK, items)
}
