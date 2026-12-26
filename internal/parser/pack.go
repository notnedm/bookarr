package parser

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/notnedm/bookarr/internal/model"
)

// Pack is what a release title says about containing several books.
type Pack struct {
	IsPack bool
	// Complete means the release claims to hold a whole series or set. For a
	// sized set (trilogy, quartet, ...) From and To are set as well.
	Complete bool
	From, To int      // positions of a stated range, 0 when none
	Titles   []string // titles listed in the release name
}

var (
	// "Books 1-4", "Vols 1 to 3".
	pluralRangeRe = regexp.MustCompile(`(?i)\b(?:books|bks|vols|volumes|novels)\.?\s*#?\s*(\d{1,2})\s*(?:-|–|—|~|&|to\b|thru\b|through\b)\s*#?\s*(\d{1,2})\b`)
	// "Book 1-3", "#1-3": no spaces, so "Book 2 - 10 Days" stays a single book.
	tightRangeRe = regexp.MustCompile(`(?i)(?:\b(?:book|bk|vol|volume)\.?\s*#?|#)(\d{1,2})[-–]#?(\d{1,2})\b`)
	// A bare "1-3"; only ranges starting at 0 or 1 count, so dates and titles
	// like "11-22-63" do not.
	bareRangeRe = regexp.MustCompile(`(?:^|[\s\[({])0?([01])\s?[-–]\s?0?(\d{1,2})(?:$|[\s\])},])`)

	packWordRe = regexp.MustCompile(`(?i)\b(duology|trilogy|quadrilogy|tetralogy|quartet|quintet|box[ -]?set|boxed[ -]set|omnibus|collection|bundle|collected (?:works|novels|series)|complete (?:series|saga|set|works|novels)|complete\b.{0,60}?\b(?:series|saga))\b`)
	// A single numbered book: "Book 2", "#3", "Book One".
	oneBookRe = regexp.MustCompile(`(?i)(?:\b(?:book|bk|vol|volume)\.?\s*#?\s*(?:\d+|one|two|three|four|five|six|seven)\b|#\s*\d+)`)

	bracketRe  = regexp.MustCompile(`\[[^\]]*\]|\([^)]*\)|\{[^}]*\}`)
	segmentRe  = regexp.MustCompile(`\s+[-–—]\s+`)
	listSepRe  = regexp.MustCompile(`\s*,\s+(?:and\s+|&\s+)?|\s+&\s+|\s*\+\s*|\s+/\s+|\s+(?:and|And|AND)\s+`)
	strongSeps = []string{",", "+", " / "}
)

var setSizes = map[string]int{"duology": 2, "trilogy": 3, "quadrilogy": 4, "tetralogy": 4, "quartet": 4, "quintet": 5}

// ParsePack reports whether a release title describes a multi-book release.
func ParsePack(title string) Pack {
	s := strings.ReplaceAll(title, "_", " ")
	if strings.Count(s, ".") > strings.Count(s, " ") {
		s = strings.ReplaceAll(s, ".", " ")
	}

	var p Pack
	for _, re := range []*regexp.Regexp{pluralRangeRe, tightRangeRe, bareRangeRe} {
		if m := re.FindStringSubmatch(s); m != nil {
			from, _ := strconv.Atoi(m[1])
			to, _ := strconv.Atoi(m[2])
			if from < to {
				p.IsPack, p.From, p.To = true, from, to
				break
			}
		}
	}
	if !p.IsPack && oneBookRe.MatchString(s) {
		return p // "(Mistborn Trilogy, Book 2)" is one book
	}
	if m := packWordRe.FindStringSubmatch(s); m != nil {
		p.IsPack = true
		word := strings.ToLower(m[1])
		if n := setSizes[word]; n > 0 && p.To == 0 {
			p.From, p.To, p.Complete = 1, n, true
		} else if p.To == 0 || strings.Contains(word, "complete") {
			p.Complete = true
		}
	}
	if p.Titles = listedTitles(s); len(p.Titles) > 0 {
		p.IsPack = true
	}
	return p
}

// listedTitles finds a list such as "The Martian, Artemis, Project Hail Mary"
// or "Dune + Dune Messiah". "&" and "and" alone are too common in single
// titles to make a list.
func listedTitles(s string) []string {
	s = bracketRe.ReplaceAllString(s, " ")
	fields := strings.Fields(s)
	for i := 1; i < len(fields); i++ {
		w := fold(strings.Trim(fields[i], ".,;:-"))
		if isTechWord(w) || isYear(w) {
			fields = fields[:i]
			break
		}
	}
	segments := segmentRe.Split(strings.Join(fields, " "), -1)
	for i, seg := range segments {
		parts := listSepRe.Split(strings.TrimSpace(seg), -1)
		strong := slices.ContainsFunc(strongSeps, func(sep string) bool { return strings.Contains(seg, sep) })
		explicit := strings.Contains(seg, "+") || strings.Contains(seg, " / ")
		if !strong || len(parts) < 2 || (len(parts) < 3 && !explicit) {
			continue
		}
		// A leading segment is usually the authors ("Preston, Douglas & Child, Lincoln").
		if i == 0 && len(segments) > 1 && !explicit && (strings.Contains(seg, "&") || strings.Contains(seg, " and ")) {
			continue
		}
		if slices.ContainsFunc(parts, func(part string) bool {
			for _, r := range part {
				return !unicode.IsUpper(r) && !unicode.IsDigit(r)
			}
			return true
		}) {
			continue
		}
		return parts
	}
	return nil
}

// Words normalises text for matching: folded, apostrophes removed, "&" spelled
// out, everything else split on punctuation.
func Words(s string) []string { return words(s) }

// TitleWords returns the words of a book title that a release or file name is
// expected to carry: no subtitle and no leading article.
func TitleWords(title string) []string {
	if i := strings.IndexAny(title, ":(["); i > 0 {
		title = title[:i]
	}
	w := words(title)
	if len(w) > 1 && (w[0] == "the" || w[0] == "a" || w[0] == "an") {
		w = w[1:]
	}
	return w
}

// FindTitles returns, per title, the index in text where it appears as a
// contiguous phrase, or -1. Longer titles claim their words first, so "Dune
// Messiah" is not also read as "Dune".
func FindTitles(text []string, titles [][]string) []int {
	order := make([]int, len(titles))
	out := make([]int, len(titles))
	for i := range titles {
		order[i], out[i] = i, -1
	}
	slices.SortStableFunc(order, func(a, b int) int { return len(titles[b]) - len(titles[a]) })
	used := make([]bool, len(text))
	for _, i := range order {
		n := len(titles[i])
		if n == 0 {
			continue
		}
		// The last occurrence: titles usually follow the series name.
		for at := len(text) - n; at >= 0; at-- {
			if slices.Equal(text[at:at+n], titles[i]) && !slices.Contains(used[at:at+n], true) {
				out[i] = at
				for j := at; j < at+n; j++ {
					used[j] = true
				}
				break
			}
		}
	}
	return out
}

// Surnames returns the words that identify the authors in a release name.
func Surnames(authors []string) []string {
	return newBookWords(BookRef{Authors: authors}).surnames
}

// EvaluatePack judges a release covering books books of one series. b names
// the series, and every word of the covered titles, so none reads as a tag.
// Coverage is the caller's decision, so the title rule does not apply, and the
// size limits are per book.
func EvaluatePack(p Profile, b BookRef, r model.Release, books int) Decision {
	p.MinSizeMB *= int64(books)
	p.MaxSizeMB *= int64(books)
	d := Evaluate(p, b, r)
	d.Rejections = slices.DeleteFunc(d.Rejections, func(s string) bool { return s == rejectTitle })
	d.Accepted = len(d.Rejections) == 0
	return d
}
