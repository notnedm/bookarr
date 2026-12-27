package metadata

import (
	"slices"
	"strings"
)

// cleanGenres reduces a provider's category or subject list to at most
// maxGenres genres: Google's "A / B / C" paths are split, catalogue noise is
// dropped and repeats are ignored regardless of case. Order is kept.
func cleanGenres(raw []string) []string {
	var out []string
	for _, entry := range raw {
		for part := range strings.SplitSeq(entry, " / ") {
			part = strings.TrimSpace(part)
			if part == "" || noiseGenre(part) ||
				slices.ContainsFunc(out, func(g string) bool { return strings.EqualFold(g, part) }) {
				continue
			}
			if out = append(out, part); len(out) == maxGenres {
				return out
			}
		}
	}
	return out
}

// noiseGenre reports subjects that describe the record or the copy, not the
// genre of the book.
func noiseGenre(s string) bool {
	s = strings.ToLower(s)
	switch s {
	case "general", "accessible book", "protected daisy", "in library", "lending library",
		"large type books", "overdrive", "new york times bestseller", "new york times reviewed":
		return true
	}
	return strings.HasPrefix(s, "nyt:") || strings.HasPrefix(s, "serie:") || strings.HasPrefix(s, "series:") ||
		strings.Contains(s, "translations into") || strings.Contains(s, "audiobook")
}
