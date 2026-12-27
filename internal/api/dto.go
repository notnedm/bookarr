package api

import (
	"context"
	"path/filepath"
	"slices"
	"strings"

	"github.com/notnedm/bookarr/internal/auth"
	"github.com/notnedm/bookarr/internal/metadata"
	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

// bookDTOs merges works with the local library and request state, in the order
// of works. u may be nil. The number of queries does not depend on len(works).
func (s *Server) bookDTOs(ctx context.Context, works []model.Work, u *store.User) ([]model.BookDTO, error) {
	foreignIDs := make([]string, len(works))
	for i := range works {
		foreignIDs[i] = works[i].ForeignID
	}
	books, err := s.Store.BooksByForeignIDs(ctx, foreignIDs)
	if err != nil {
		return nil, err
	}
	local := make([]*store.Book, len(works))
	for i := range works {
		local[i] = books[works[i].ForeignID]
	}
	return s.assembleBooks(ctx, works, local, u)
}

// libraryDTOs is bookDTOs for books already loaded from the store.
func (s *Server) libraryDTOs(ctx context.Context, books []store.Book, u *store.User) ([]model.BookDTO, error) {
	works := make([]model.Work, len(books))
	local := make([]*store.Book, len(books))
	for i := range books {
		works[i] = workFromBook(books[i])
		local[i] = &books[i]
	}
	return s.assembleBooks(ctx, works, local, u)
}

// bookDTOByID returns the DTO of one stored book, or store.ErrNotFound.
func (s *Server) bookDTOByID(ctx context.Context, bookID int64, u *store.User) (model.BookDTO, error) {
	b, err := s.Store.GetBook(ctx, bookID)
	if err != nil {
		return model.BookDTO{}, err
	}
	out, err := s.libraryDTOs(ctx, []store.Book{*b}, u)
	if err != nil {
		return model.BookDTO{}, err
	}
	return out[0], nil
}

// assembleBooks builds DTOs for works, where local[i] is the stored book of
// works[i] or nil.
func (s *Server) assembleBooks(ctx context.Context, works []model.Work, local []*store.Book, u *store.User) ([]model.BookDTO, error) {
	bookIDs := make([]int64, 0, len(local))
	for _, b := range local {
		if b != nil {
			bookIDs = append(bookIDs, b.ID)
		}
	}
	media, err := s.Store.MediaByBookIDs(ctx, bookIDs)
	if err != nil {
		return nil, err
	}
	var mediaIDs []int64
	for _, rows := range media {
		for _, m := range rows {
			mediaIDs = append(mediaIDs, m.ID)
		}
	}
	files, err := s.Store.FilesByMediaIDs(ctx, mediaIDs)
	if err != nil {
		return nil, err
	}
	requests, err := s.Store.LatestRequests(ctx, bookIDs)
	if err != nil {
		return nil, err
	}
	downloads, err := s.Store.ActiveDownloadsByMediaIDs(ctx, mediaIDs)
	if err != nil {
		return nil, err
	}
	series, err := s.Store.SeriesForBooks(ctx, bookIDs)
	if err != nil {
		return nil, err
	}
	showPath := u != nil && u.Permissions.Has(model.PermManageLibrary)
	var conversion *store.Conversion // loaded once, when the first ebook needs it
	shelfByForeignID, shelfByBookID, err := s.shelfEntries(ctx, works, bookIDs, u)
	if err != nil {
		return nil, err
	}

	out := make([]model.BookDTO, len(works))
	for i := range works {
		dto := &out[i]
		dto.Work = normalizeWork(works[i])
		dto.Media = make(map[model.MediaType]*model.MediaInfoDTO, len(model.MediaTypes))
		for _, mt := range model.MediaTypes {
			dto.Media[mt] = &model.MediaInfoDTO{Status: model.StatusUnknown, Files: []model.MediaFileDTO{}}
		}
		dto.Shelf = shelfByForeignID[dto.ForeignID]
		b := local[i]
		if b == nil {
			continue
		}
		dto.ID = b.ID
		if dto.Shelf == nil {
			dto.Shelf = shelfByBookID[b.ID]
		}
		if links := series[b.ID]; len(links) > 0 && dto.SeriesForeignID == "" {
			dto.SeriesForeignID = links[0].ForeignID
			if dto.Series == "" {
				dto.Series, dto.SeriesPosition = links[0].Name, links[0].Position
			}
		}
		for mt, req := range requests[b.ID] {
			info := dto.Media[mt]
			info.RequestID = req.ID
			switch req.Status {
			case model.RequestPending:
				info.Status = model.StatusPending
			case model.RequestDeclined:
				info.Status = model.StatusDeclined
			}
		}
		// A media row overrides the request history, except when it is neither
		// on disk nor being acquired.
		for _, m := range media[b.ID] {
			info := dto.Media[m.MediaType]
			info.MediaID = m.ID
			info.Monitored = m.Monitored
			info.QualityProfileID = m.QualityProfileID
			info.RootFolderID = m.RootFolderID
			if showPath {
				info.Path = m.Path
			}
			switch {
			case m.Status == store.MediaAvailable:
				info.Status = model.StatusAvailable
			case m.Status == store.MediaDownloading || m.Monitored:
				info.Status = model.StatusProcessing
				if d, ok := downloads[m.ID]; ok {
					info.DownloadProgress = &d.Progress
				}
			}
			for _, f := range files[m.ID] {
				info.SizeOnDisk += f.Size
				info.Files = append(info.Files, fileDTO(m.Path, f))
			}
			if m.MediaType == model.MediaEbook && len(files[m.ID]) > 0 {
				if conversion == nil {
					c, err := s.Store.Conversion(ctx)
					if err != nil {
						return nil, err
					}
					conversion = &c
				}
				info.Kindle = s.Library.KindleInfo(m.ID, files[m.ID], *conversion)
			}
			// "In the library since" is the earliest media.
			if dto.AddedAt == nil || m.AddedAt.Before(*dto.AddedAt) {
				dto.AddedAt = &m.AddedAt
			}
		}
	}
	return out, nil
}

// shelfEntries loads u's shelf state for the works, by foreign id and by
// library book (the shelf may use another provider's id).
func (s *Server) shelfEntries(ctx context.Context, works []model.Work, bookIDs []int64, u *store.User) (
	byForeignID map[string]*model.ShelfEntry, byBookID map[int64]*model.ShelfEntry, err error,
) {
	if u == nil || auth.IsSystem(u) || len(works) == 0 {
		return nil, nil, nil
	}
	foreignIDs := make([]string, len(works))
	for i := range works {
		foreignIDs[i] = works[i].ForeignID
	}
	refs, err := s.Store.ShelfRefs(ctx, u.ID, foreignIDs, bookIDs)
	if err != nil || len(refs) == 0 {
		return nil, nil, err
	}
	byForeignID = make(map[string]*model.ShelfEntry, len(refs))
	byBookID = make(map[int64]*model.ShelfEntry, len(refs))
	for i := range refs { // oldest first: the latest update wins
		byForeignID[refs[i].ForeignID] = &refs[i].ShelfEntry
		if refs[i].BookID != 0 {
			byBookID[refs[i].BookID] = &refs[i].ShelfEntry
		}
	}
	return byForeignID, byBookID, nil
}

// fileDTO never exposes the absolute path.
func fileDTO(folder string, f store.MediaFile) model.MediaFileDTO {
	name := filepath.Base(f.Path)
	rel := name
	if folder != "" {
		if r, err := filepath.Rel(folder, f.Path); err == nil && r != ".." && !strings.HasPrefix(r, ".."+string(filepath.Separator)) {
			rel = filepath.ToSlash(r)
		}
	}
	return model.MediaFileDTO{
		ID: f.ID, Name: name, RelPath: rel, Size: f.Size,
		Format: f.Format, BitrateKbps: f.BitrateKbps, AddedAt: f.AddedAt,
	}
}

// normalizeWork makes sure array fields serialise as arrays, without mutating
// data shared with the caller (e.g. a metadata cache).
func normalizeWork(w model.Work) model.Work {
	if w.Authors == nil {
		w.Authors = []model.AuthorRef{}
	}
	if w.Audiobook != nil && w.Audiobook.Narrators == nil {
		a := *w.Audiobook
		a.Narrators = []string{}
		w.Audiobook = &a
	}
	return w
}

// workFromBook converts a stored book back to its metadata shape.
func workFromBook(b store.Book) model.Work {
	return normalizeWork(model.Work{
		ForeignID:      b.ForeignID,
		Title:          b.Title,
		Subtitle:       b.Subtitle,
		Description:    b.Description,
		Authors:        b.Authors,
		CoverURL:       b.CoverURL,
		Language:       b.Language,
		PublishedDate:  b.PublishedDate,
		Publisher:      b.Publisher,
		PageCount:      b.PageCount,
		Series:         b.Series,
		SeriesPosition: b.SeriesPosition,
		ISBN10:         b.ISBN10,
		ISBN13:         b.ISBN13,
		Genres:         slices.Clip(b.Genres),
		Rating:         b.Rating,
		RatingCount:    b.RatingCount,
		OpenLibraryID:  b.OpenLibraryID,
		GoogleID:       b.GoogleID,
		HardcoverID:    b.HardcoverID,
		Audiobook:      b.Audiobook,
		Sensitive:      metadata.IsSensitive(b.Title, b.Genres),
	})
}

// userRefDTO is userDTO for a user named inside another record (requester,
// history actor): sign-in activity is only shown on the user pages.
func userRefDTO(u store.User, ownerID int64) model.UserDTO {
	dto := userDTO(u, ownerID)
	dto.LastLoginAt, dto.LastSeenAt = nil, nil
	return dto
}

// userDTO converts a user; the caller sets RequestCount when it needs it.
func userDTO(u store.User, ownerID int64) model.UserDTO {
	return model.UserDTO{
		ID:           u.ID,
		AuthProvider: u.AuthProvider,
		PlexID:       u.PlexID,
		Username:     u.Username,
		Email:        u.Email,
		Avatar:       u.Avatar,
		Permissions:  u.Permissions,
		IsOwner:      u.ID == ownerID,
		CreatedAt:    u.CreatedAt,
		LastLoginAt:  u.LastLoginAt,
		LastSeenAt:   u.LastSeenAt,
	}
}
