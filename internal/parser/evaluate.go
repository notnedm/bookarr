package parser

import (
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/notnedm/bookarr/internal/model"
)

const rejectTitle = "Title or author does not match the book"

// Profile is the quality profile releases are judged against.
type Profile struct {
	MediaType      model.MediaType
	Formats        []string // allowed, best first; empty allows any
	CutoffFormat   string
	MinBitrateKbps int
	Languages      []string // ISO 639-1; empty allows any
	MinSizeMB      int64    // 0 = unlimited
	MaxSizeMB      int64    // 0 = unlimited
	RejectAbridged bool
}

// BookRef identifies the wanted book.
type BookRef struct {
	Title   string
	Authors []string
}

// Decision is the verdict on one release.
type Decision struct {
	Parsed
	Accepted   bool
	Rejections []string
	Score      int
}

// formatRank returns the position of format in the profile, or -1.
func formatRank(p Profile, format string) int {
	format = canonicalFormat(format)
	return slices.IndexFunc(p.Formats, func(f string) bool { return canonicalFormat(f) == format })
}

// Better reports whether format a ranks above format b in the profile. Formats
// missing from the profile rank below every listed one.
func Better(p Profile, a, b string) bool {
	i, j := formatRank(p, a), formatRank(p, b)
	return i >= 0 && (j < 0 || i < j)
}

// Evaluate judges a release for a book. Among several formats in one release
// the best one in the profile is reported and scored.
func Evaluate(p Profile, b BookRef, r model.Release) Decision {
	tokens := tokenize(r.Title)
	title := newBookWords(b)
	f := analyze(r.Title, tokens, title.known)
	if f.MediaType == "" && len(f.audio) == 0 && len(f.ebook) == 0 {
		f.MediaType = categoryMediaType(r.Categories)
	}

	var rejections []string
	reject := func(format string, args ...any) {
		rejections = append(rejections, fmt.Sprintf(format, args...))
	}

	// Formats relevant to the wanted media type; a bundle may carry both.
	formats := f.ebook
	if p.MediaType == model.MediaAudiobook {
		formats = f.audio
	}
	wrongType := len(formats) == 0 &&
		(len(f.audio) > 0 || len(f.ebook) > 0 || (f.MediaType != "" && f.MediaType != p.MediaType))
	if p.MediaType.Valid() && wrongType {
		other := model.MediaAudiobook
		if p.MediaType == model.MediaAudiobook {
			other = model.MediaEbook
		}
		reject("Wrong media type: release is an %s", other)
	}

	rank := -1
	if len(formats) > 0 {
		f.MediaType = p.MediaType
		f.Format = formats[0]
		for _, format := range formats {
			if i := formatRank(p, format); i >= 0 && (rank < 0 || i < rank) {
				rank, f.Format = i, format
			}
		}
		if len(p.Formats) > 0 && rank < 0 {
			reject("Format %s is not allowed by the profile", strings.ToUpper(f.Format))
		}
	}

	languages := f.Languages
	if len(languages) == 0 {
		languages = []string{"en"}
	}
	if len(p.Languages) > 0 && !slices.ContainsFunc(languages, func(l string) bool {
		return slices.ContainsFunc(p.Languages, func(want string) bool { return strings.EqualFold(l, want) })
	}) {
		reject("Language %s is not wanted", strings.Join(languages, ", "))
	}

	audio := p.MediaType == model.MediaAudiobook
	if audio && f.BitrateKbps > 0 && f.BitrateKbps < p.MinBitrateKbps {
		reject("Bitrate %d kbps is below the minimum of %d kbps", f.BitrateKbps, p.MinBitrateKbps)
	}
	if r.Size > 0 {
		mb := float64(r.Size) / (1 << 20)
		if p.MinSizeMB > 0 && mb < float64(p.MinSizeMB) {
			reject("Size %.1f MB is below the minimum of %d MB", mb, p.MinSizeMB)
		}
		if p.MaxSizeMB > 0 && mb > float64(p.MaxSizeMB) {
			reject("Size %.1f MB is above the maximum of %d MB", mb, p.MaxSizeMB)
		}
	}
	if p.RejectAbridged && f.Abridged {
		reject("Release is abridged")
	}
	if r.Protocol == "torrent" && r.Seeders <= 0 {
		reject("No seeders")
	}
	matched, extra := title.match(tokens)
	if !matched {
		reject(rejectTitle)
	}

	// Format rank dominates; the rest orders releases of equal format.
	score := 0
	switch {
	case rank >= 0:
		score = (len(p.Formats) - rank) * 1000
	case len(formats) > 0 && len(p.Formats) == 0:
		score = 1000
	}
	if r.Protocol == "usenet" {
		score += 100
	} else if r.Seeders > 0 {
		score += int(20 * math.Log2(1+float64(r.Seeders)))
	}
	if audio {
		score += min(f.BitrateKbps, 320) / 4
	}
	if f.Retail {
		score += 50
	}
	if r.Size > 0 {
		lo, hi := int64(30<<10), int64(200<<20)
		if audio {
			lo, hi = 20<<20, 5<<30
		}
		if r.Size >= lo && r.Size <= hi {
			score += 20
		} else {
			score -= 50
		}
	}
	// Unexplained words suggest a sequel or collection ("Dune Messiah").
	score -= min(extra*30, 150)

	return Decision{Parsed: f.Parsed, Accepted: len(rejections) == 0, Rejections: rejections, Score: score}
}

func categoryMediaType(categories []int) model.MediaType {
	var audio, ebook bool
	for _, c := range categories {
		audio = audio || c == 3030
		ebook = ebook || (c >= 7000 && c < 8000)
	}
	switch {
	case audio && !ebook:
		return model.MediaAudiobook
	case ebook && !audio:
		return model.MediaEbook
	}
	return ""
}

var stopWords = map[string]bool{"a": true, "an": true, "the": true, "of": true, "and": true, "or": true, "to": true, "in": true, "on": true}

// bookWords is a book's title and authors in matching form.
type bookWords struct {
	significant []string // main-title words that must appear
	surnames    []string
	known       map[string]bool // every word of the title and authors
}

// words normalises text for matching: folded, apostrophes removed, "&" spelled
// out, everything else split on punctuation.
func words(s string) []string {
	s = strings.NewReplacer("'", "", "’", "", "&", " and ").Replace(s)
	tokens := tokenize(s)
	out := make([]string, len(tokens))
	for i, t := range tokens {
		out[i] = t.norm
	}
	return out
}

func newBookWords(b BookRef) bookWords {
	w := bookWords{known: map[string]bool{}}
	for _, word := range words(b.Title) {
		w.known[word] = true
	}
	// Releases rarely carry subtitles or parenthesised series names.
	main := b.Title
	if i := strings.IndexAny(main, ":(["); i > 0 {
		main = main[:i]
	}
	all := words(main)
	for _, word := range all {
		if !stopWords[word] {
			w.significant = append(w.significant, word)
		}
	}
	if len(w.significant) == 0 {
		w.significant = all
	}
	for _, author := range b.Authors {
		if last, first, ok := strings.Cut(author, ","); ok && !isSuffix(strings.TrimSpace(first)) {
			author = first + " " + last
		}
		parts := words(author)
		for _, word := range parts {
			w.known[word] = true
		}
		for len(parts) > 1 && isSuffix(parts[len(parts)-1]) {
			parts = parts[:len(parts)-1]
		}
		if len(parts) > 0 {
			w.surnames = append(w.surnames, parts[len(parts)-1])
		}
	}
	return w
}

func isSuffix(s string) bool {
	switch strings.ToLower(strings.TrimSuffix(s, ".")) {
	case "jr", "sr", "ii", "iii", "iv", "phd", "md":
		return true
	}
	return false
}

// match applies the title rule: at least 70% of the significant main-title
// words must appear, plus one author surname. The surname may be omitted only
// when the title is distinctive on its own (4+ significant words, all present).
//
// extra counts unbracketed words that are neither part of the book nor release
// jargon.
func (w bookWords) match(tokens []token) (ok bool, extra int) {
	// Index the release with apostrophes collapsed, matching words().
	present := make(map[string]bool, len(tokens))
	for i, t := range tokens {
		present[t.norm] = true
		if t.norm == "s" && i > 0 { // "Ender's" or "Ender.s" tokenises as "ender", "s"
			present[tokens[i-1].norm+"s"] = true
		}
		if !t.bracketed && !w.known[t.norm] && !stopWords[t.norm] && len(t.norm) > 1 &&
			!isTechWord(t.norm) && !isYear(t.norm) && !isNumber(t.norm) && !isLanguageWord(t.norm) {
			extra++
		}
	}
	if len(w.significant) == 0 {
		return false, extra
	}
	hits := 0
	for _, word := range w.significant {
		if present[word] {
			hits++
		}
	}
	if hits*10 < len(w.significant)*7 {
		return false, extra
	}
	if len(w.surnames) == 0 || slices.ContainsFunc(w.surnames, func(s string) bool { return present[s] }) {
		return true, extra
	}
	return len(w.significant) >= 4 && hits == len(w.significant), extra
}

func isNumber(s string) bool {
	return strings.Trim(s, "0123456789") == ""
}

func isLanguageWord(s string) bool {
	return autonyms[s] != "" || languageNames[s] != "" || languageCodes3[s] != ""
}
