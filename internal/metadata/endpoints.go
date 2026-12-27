package metadata

import (
	"cmp"
	"strings"
)

// Public provider endpoints, used when Config does not override them.
const (
	defaultOpenLibraryURL       = "https://openlibrary.org"
	defaultOpenLibraryCoversURL = "https://covers.openlibrary.org"
	defaultGoogleBooksURL       = "https://www.googleapis.com/books/v1"
	defaultHardcoverURL         = "https://api.hardcover.app/v1/graphql"
	defaultGoodreadsURL         = "https://www.goodreads.com"
)

// endpoint is the override without trailing slashes, or def.
func endpoint(override, def string) string {
	return cmp.Or(strings.TrimRight(strings.TrimSpace(override), "/"), def)
}

func (c Config) olBase() string { return endpoint(c.OpenLibraryURL, defaultOpenLibraryURL) }

func (c Config) olCovers() string {
	return endpoint(c.OpenLibraryCoversURL, defaultOpenLibraryCoversURL)
}

func (c Config) gbBase() string { return endpoint(c.GoogleBooksURL, defaultGoogleBooksURL) }

func (c Config) hcURL() string { return endpoint(c.HardcoverURL, defaultHardcoverURL) }

func (c Config) grBase() string { return endpoint(c.GoodreadsURL, defaultGoodreadsURL) }

// audibleBase is the Audible API of the configured region unless overridden.
func (c Config) audibleBase() string {
	tld, ok := audibleTLDs[strings.ToLower(c.AudibleRegion)]
	if !ok {
		tld = "com"
	}
	return endpoint(c.AudibleURL, "https://api.audible."+tld)
}

// EndpointOverrides lists the configured endpoint URLs, whose hosts also serve
// cover images.
func (s *Service) EndpointOverrides() []string {
	c := s.config()
	var out []string
	for _, u := range []string{c.OpenLibraryURL, c.OpenLibraryCoversURL, c.GoogleBooksURL, c.HardcoverURL, c.AudibleURL, c.GoodreadsURL} {
		if u != "" {
			out = append(out, u)
		}
	}
	return out
}
