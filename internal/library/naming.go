package library

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/notnedm/bookarr/internal/store"
)

// maxComponentBytes keeps names below the 255 byte limit of common filesystems
// with room for temporary suffixes and encryption overhead.
const maxComponentBytes = 180

const partToken = "{ - Part 00}"

var (
	tokenRe = regexp.MustCompile(`\{[^{}]*\}`)
	yearRe  = regexp.MustCompile(`\d{4}`)

	// Leftovers of empty tokens.
	emptyBracketsRe = regexp.MustCompile(`[\(\[\{][\s\-,#]*[\)\]\}]`)
	openDashRe      = regexp.MustCompile(`([\(\[])[\s\-,#]+`)
	closeDashRe     = regexp.MustCompile(`[\s\-,#]+([\)\]])`)
	doubleDashRe    = regexp.MustCompile(`\s+-(\s+#?-)+\s+`)
)

type nameVars struct {
	book   *store.Book
	format string
	part   string // rendered " - Part 01", "" for single files
}

// partSuffix is the " - Part NN" of file index (1-based) out of total.
func partSuffix(index, total int) string {
	if total < 2 {
		return ""
	}
	return fmt.Sprintf(" - Part %0*d", len(fmt.Sprint(total)), index)
}

func (v nameVars) value(token string) (string, bool) {
	b := v.book
	author := ""
	if len(b.Authors) > 0 {
		author = b.Authors[0].Name
	}
	switch token {
	case "{Author Name}":
		return author, true
	case "{Author SortName}":
		return lastFirst(author), true
	case "{Book Title}":
		return b.Title, true
	case "{Book TitleThe}":
		return titleThe(b.Title), true
	case "{Release Year}":
		return yearRe.FindString(b.PublishedDate), true
	case "{Series}":
		return b.Series, true
	case "{Series Position}":
		return b.SeriesPosition, true
	case "{Narrator}":
		if b.Audiobook == nil {
			return "", true
		}
		return strings.Join(b.Audiobook.Narrators, ", "), true
	case "{Format}":
		return strings.ToUpper(v.format), true
	case partToken:
		return v.part, true
	}
	return "", false
}

// render expands one path component of a template and sanitises the result.
func (v nameVars) render(template string) string {
	empty := false
	out := tokenRe.ReplaceAllStringFunc(template, func(token string) string {
		val, ok := v.value(token)
		if !ok {
			return token
		}
		// Values are cleaned first: a "/" or control character must not
		// survive, but the leading space of the part suffix must.
		val = stripUnsafe(val)
		if val == "" {
			empty = true
		}
		return val
	})
	if empty {
		out = emptyBracketsRe.ReplaceAllString(out, "")
		out = openDashRe.ReplaceAllString(out, "$1")
		out = closeDashRe.ReplaceAllString(out, "$1")
		out = doubleDashRe.ReplaceAllString(strings.Join(strings.Fields(out), " "), " - ")
		out = strings.Trim(out, " -,#_")
	}
	return sanitize(out)
}

// folder expands a folder template into a relative slash-separated path,
// dropping empty components. It is never empty.
func (v nameVars) folder(template string) string {
	var parts []string
	for _, c := range strings.Split(template, "/") {
		if name := v.render(c); name != "" {
			parts = append(parts, name)
		}
	}
	if len(parts) == 0 {
		return v.fallback()
	}
	return strings.Join(parts, "/")
}

// file expands a file template and appends ext. A multi-file template lacking
// the part token gets the part appended, and truncation never removes it.
func (v nameVars) file(template, ext string) string {
	stem := v.render(template)
	if v.part != "" && !strings.Contains(template, partToken) {
		stem = sanitize(stem + v.part)
	}
	if stem == "" {
		stem = v.fallback()
	}
	if len(stem)+len(ext) > maxComponentBytes {
		bare := v
		bare.part = ""
		if stem = bare.render(template); stem == "" {
			stem = v.fallback()
		}
		stem = strings.TrimRight(truncate(stem, maxComponentBytes-len(v.part)-len(ext)), " .") + v.part
	}
	return stem + ext
}

func (v nameVars) fallback() string {
	if name := sanitize(v.book.Title); name != "" {
		return name
	}
	return fmt.Sprintf("Book %d", v.book.ID)
}

// stripUnsafe removes the characters no path component may contain.
func stripUnsafe(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case strings.ContainsRune(`<>:"/\|?*`, r):
			return -1
		case unicode.IsSpace(r):
			return ' '
		case unicode.IsControl(r), r == utf8.RuneError:
			return -1
		}
		return r
	}, s)
}

// sanitize makes s safe as a single path component; the result may be empty.
// Leading dots are dropped too, so nothing becomes hidden or traverses.
func sanitize(s string) string {
	s = strings.Join(strings.Fields(stripUnsafe(s)), " ")
	s = strings.TrimLeft(s, ". ")
	return strings.TrimRight(truncate(s, maxComponentBytes), ". ")
}

// truncate shortens s to at most n bytes at a rune boundary.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	n = max(n, 0)
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// titleThe moves a leading article to the end: "The Hobbit" → "Hobbit, The".
func titleThe(title string) string {
	for _, article := range []string{"The", "An", "A"} {
		n := len(article)
		if len(title) > n+1 && title[n] == ' ' && strings.EqualFold(title[:n], article) {
			return title[n+1:] + ", " + title[:n]
		}
	}
	return title
}

// lastFirst turns "Ursula K. Le Guin" into "Guin, Ursula K. Le", matching the
// store's author sort names.
func lastFirst(name string) string {
	name = strings.TrimSpace(name)
	i := strings.LastIndexByte(name, ' ')
	if i < 0 {
		return name
	}
	return name[i+1:] + ", " + strings.TrimSpace(name[:i])
}
