package api

import (
	"regexp"
	"slices"

	"github.com/notnedm/bookarr/internal/metadata"
	"github.com/notnedm/bookarr/internal/model"
)

// asksOmnibus matches a search for a multi-book record.
var asksOmnibus = regexp.MustCompile(`(?i)\b(box(ed)?[ -]?set|omnibus|collection|complete|trilogy|books? *\d+ *(-|–|—|to) *\d+)\b|/`)

// isOmnibus tells whether b holds several books (§20.2).
func isOmnibus(b model.BookDTO) bool {
	return len(b.Collection) > 0 || metadata.IsOmnibus(b.Title, b.Subtitle)
}

// dropOmnibus removes multi-book records, unless the search query asks for one
// (§20.2). It filters books in place.
func dropOmnibus(books []model.BookDTO, query string) []model.BookDTO {
	if asksOmnibus.MatchString(query) {
		return books
	}
	return slices.DeleteFunc(books, isOmnibus)
}
