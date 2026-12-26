package metadata

import (
	"context"
	"slices"

	"github.com/notnedm/bookarr/internal/model"
)

// Find returns the one book identified by isbn (ISBN-10 or -13) or, when isbn
// is empty, by title and first author. Unlike Search it only answers with a
// book that verifiably is the one asked for, in any language; otherwise it
// returns ErrNotFound.
func (s *Service) Find(ctx context.Context, isbn, title, author string) (*model.Work, error) {
	sq := searchQuery{limit: 10, class: classWork}
	var matches func(*candidate) bool
	if isbn != "" {
		_, isbn13 := parseISBN(isbn)
		if isbn13 == "" {
			return nil, ErrNotFound
		}
		sq.isbn = isbn13
		matches = func(c *candidate) bool { return slices.Contains(c.isbns, isbn13) }
	} else {
		if title == "" || author == "" {
			return nil, ErrNotFound
		}
		want := newCandidate(srcOpenLibrary, model.Work{Title: title, Authors: []model.AuthorRef{{Name: author}}}, nil, nil)
		sq.title, _ = splitTitle(title, "")
		sq.author = author
		matches = func(c *candidate) bool { return sameTitle(want, c) }
	}
	clusters, err := s.searchClusters(ctx, s.config(), sq)
	if err != nil {
		return nil, err
	}
	for _, cl := range clusters {
		if slices.ContainsFunc(cl.members, matches) {
			w := cl.work()
			return &w, nil
		}
	}
	return nil, ErrNotFound
}
