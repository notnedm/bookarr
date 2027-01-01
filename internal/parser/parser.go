// Package parser extracts facts from release titles and scores releases against
// a quality profile.
package parser

import (
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/notnedm/bookarr/internal/model"
)

// Parsed is what a release title says about its content. Empty fields mean
// "not stated".
type Parsed struct {
	Format      string
	MediaType   model.MediaType
	BitrateKbps int
	Languages   []string // ISO 639-1
	Abridged    bool
	Retail      bool
}

// Formats per media type, in default preference order.
var (
	ebookFormats = []string{"epub", "azw3", "mobi", "pdf", "cbz", "cbr", "fb2", "djvu", "txt"}
	audioFormats = []string{"m4b", "mp3", "m4a", "flac", "ogg", "opus", "aac", "wma"}
)

// canonicalFormat lowercases a format name; "azw" is treated as "azw3".
func canonicalFormat(s string) string {
	s = strings.ToLower(s)
	if s == "azw" {
		return "azw3"
	}
	return s
}

func formatMediaType(format string) (model.MediaType, bool) {
	if slices.Contains(ebookFormats, format) {
		return model.MediaEbook, true
	}
	if slices.Contains(audioFormats, format) {
		return model.MediaAudiobook, true
	}
	return "", false
}

// FormatFromPath identifies a file by its extension.
func FormatFromPath(path string) (format string, mt model.MediaType, ok bool) {
	format = canonicalFormat(strings.TrimPrefix(filepath.Ext(path), "."))
	mt, ok = formatMediaType(format)
	if !ok {
		return "", "", false
	}
	return format, mt, true
}

// Language names that are unlikely to be anything but a language tag.
var autonyms = map[string]string{
	"deutsch": "de", "francais": "fr", "espanol": "es", "castellano": "es", "italiano": "it",
	"nederlands": "nl", "portugues": "pt", "svenska": "sv", "polski": "pl",
}

// Language names that also occur in book titles; counted only in tag positions.
var languageNames = map[string]string{
	"english": "en", "german": "de", "french": "fr", "spanish": "es", "italian": "it",
	"dutch": "nl", "portuguese": "pt", "russian": "ru", "polish": "pl", "swedish": "sv",
	"japanese": "ja", "chinese": "zh", "norwegian": "no", "danish": "da", "finnish": "fi",
}

// Three-letter codes; counted only when bracketed or upper case.
var languageCodes3 = map[string]string{
	"eng": "en", "ger": "de", "deu": "de", "fre": "fr", "fra": "fr", "spa": "es", "esp": "es",
	"ita": "it", "nld": "nl", "dut": "nl", "por": "pt", "rus": "ru", "pol": "pl", "swe": "sv",
	"jpn": "ja", "chi": "zh", "nor": "no", "dan": "da", "fin": "fi",
}

// Two-letter codes; counted when bracketed and upper case.
var languageCodes2 = map[string]string{
	"en": "en", "de": "de", "fr": "fr", "es": "es", "it": "it", "nl": "nl", "pt": "pt",
	"ru": "ru", "pl": "pl", "sv": "sv", "ja": "ja",
}

// bitrateRe matches "64kbps", "128 kbps", "96kb/s" and the usual "64k" steps.
var bitrateRe = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])(?:(\d{2,3})[ ._-]?(?:kbps|kbits?|kb/s)|(32|48|56|64|96|128|160|192|256|320)k)(?:$|[^a-z0-9])`)

type token struct {
	raw       string
	norm      string // lower case, diacritics folded
	bracketed bool
}

// Squash reduces s to its lowercase letters and digits, for comparing titles
// and queries that differ in spacing and punctuation.
func Squash(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, s)
}

func tokenize(s string) []token {
	var (
		out   []token
		depth int
		start = -1
	)
	flush := func(end int) {
		if start >= 0 {
			raw := s[start:end]
			out = append(out, token{raw: raw, norm: fold(raw), bracketed: depth > 0})
			start = -1
		}
	}
	for i, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.Is(unicode.Mn, r) {
			if start < 0 {
				start = i
			}
			continue
		}
		flush(i)
		switch r {
		case '[', '(', '{':
			depth++
		case ']', ')', '}':
			depth = max(depth-1, 0)
		}
	}
	flush(len(s))
	return out
}

var diacritics = func() map[rune]string {
	m := map[rune]string{'ß': "ss", 'æ': "ae", 'œ': "oe", 'þ': "th"}
	for base, variants := range map[string]string{
		"a": "àáâãäåāăą", "c": "çćĉċč", "d": "ďđð", "e": "èéêëēĕėęě", "g": "ĝğġģ", "h": "ĥħ",
		"i": "ìíîïĩīĭįı", "j": "ĵ", "k": "ķ", "l": "ĺļľŀł", "n": "ñńņňŉ", "o": "òóôõöøōŏő",
		"r": "ŕŗř", "s": "śŝşšș", "t": "ţťŧț", "u": "ùúûüũūŭůűų", "w": "ŵ", "y": "ýÿŷ", "z": "źżž",
	} {
		for _, r := range variants {
			m[r] = base
		}
	}
	return m
}()

// fold lowercases s and strips diacritics.
func fold(s string) string {
	s = strings.ToLower(s)
	if !strings.ContainsFunc(s, func(r rune) bool { return r > unicode.MaxASCII }) {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		if repl, ok := diacritics[r]; ok {
			b.WriteString(repl)
		} else if !unicode.Is(unicode.Mn, r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func isUpper(s string) bool {
	return s == strings.ToUpper(s) && s != strings.ToLower(s)
}

func isYear(s string) bool {
	return len(s) == 4 && (strings.HasPrefix(s, "19") || strings.HasPrefix(s, "20")) &&
		s[2] >= '0' && s[2] <= '9' && s[3] >= '0' && s[3] <= '9'
}

// isTechWord reports whether a word describes a release rather than a book.
func isTechWord(s string) bool {
	switch s {
	case "retail", "ebook", "audiobook", "unabridged", "abridged", "kbps", "vbr":
		return true
	case "opus", "txt": // ordinary words too
		return false
	}
	_, ok := formatMediaType(canonicalFormat(s))
	return ok
}

// facts is everything found in a title, before reducing it to one format.
type facts struct {
	Parsed
	ebook []string // detected ebook formats, best first
	audio []string // detected audiobook formats, best first
}

// Parse reads format, media type, bitrate, language and edition facts from a
// release title.
func Parse(releaseTitle string) Parsed {
	return analyze(releaseTitle, tokenize(releaseTitle), nil).Parsed
}

// analyze extracts facts. Unbracketed words in known (the wanted book's title
// and authors) are never read as language or ambiguous format tags.
func analyze(title string, tokens []token, known map[string]bool) facts {
	var f facts
	mixedCase := strings.ContainsFunc(title, unicode.IsLower)

	firstTech := len(tokens)
	for i := 1; i < len(tokens); i++ {
		if isTechWord(tokens[i].norm) || isYear(tokens[i].norm) {
			firstTech = i
			break
		}
	}

	var audioHint, ebookHint bool
	found := map[string]bool{}
	for i, t := range tokens {
		var next, prev string
		if i+1 < len(tokens) {
			next = tokens[i+1].norm
		}
		if i > 0 {
			prev = tokens[i-1].norm
		}
		caps := mixedCase && isUpper(t.raw)
		inTitle := !t.bracketed && known[t.norm]
		// Position in which an ambiguous word reads as a tag.
		tagged := t.bracketed || caps || i > firstTech || i == len(tokens)-1 ||
			next == "edition" || isTechWord(next) || isYear(next)

		switch t.norm {
		case "audiobook", "unabridged", "narrated", "narrator", "vbr", "kbps":
			audioHint = true
		case "abridged":
			audioHint, f.Abridged = true, true
		case "audio":
			audioHint = audioHint || next == "book"
		case "read":
			audioHint = audioHint || (next == "by" && (t.bracketed || i > firstTech))
		case "ebook":
			ebookHint = true
		case "e":
			ebookHint = ebookHint || next == "book"
		case "retail":
			f.Retail = true
		}

		format := canonicalFormat(t.norm)
		if _, ok := formatMediaType(format); ok {
			ambiguous := format == "opus" || format == "txt" || format == "ogg"
			if !ambiguous || (tagged && !inTitle) {
				found[format] = true
			}
		}

		if inTitle {
			continue
		}
		lang := autonyms[t.norm]
		if lang == "" && tagged {
			lang = languageNames[t.norm]
		}
		if lang == "" && (t.bracketed || caps) {
			lang = languageCodes3[t.norm]
		}
		if lang == "" && isUpper(t.raw) {
			switch {
			case t.bracketed:
				lang = languageCodes2[t.norm]
			// Bare codes: only those that are not English words, in tag position.
			case mixedCase && prev != "" && (i > firstTech || i == len(tokens)-1):
				switch t.norm {
				case "de", "fr", "es", "nl":
					lang = t.norm
				}
			}
		}
		if lang != "" && !slices.Contains(f.Languages, lang) {
			f.Languages = append(f.Languages, lang)
		}
	}

	if m := bitrateRe.FindStringSubmatch(title); m != nil {
		f.BitrateKbps, _ = strconv.Atoi(m[1] + m[2])
		audioHint = true
	}

	for _, format := range audioFormats {
		if found[format] {
			f.audio = append(f.audio, format)
		}
	}
	for _, format := range ebookFormats {
		// "CBR" next to audio evidence means constant bitrate, not a comic.
		if found[format] && !(format == "cbr" && (audioHint || len(f.audio) > 0)) {
			f.ebook = append(f.ebook, format)
		}
	}
	// Audiobooks often ship a companion PDF.
	if (audioHint || len(f.audio) > 0) && len(f.ebook) == 1 && f.ebook[0] == "pdf" {
		f.ebook = nil
	}

	switch {
	case len(f.audio) > 0 && len(f.ebook) > 0: // bundle: media type stays open
		f.Format = f.ebook[0]
	case len(f.audio) > 0:
		f.MediaType, f.Format = model.MediaAudiobook, f.audio[0]
	case len(f.ebook) > 0:
		f.MediaType, f.Format = model.MediaEbook, f.ebook[0]
	case audioHint && !ebookHint:
		f.MediaType = model.MediaAudiobook
	case (ebookHint || f.Retail) && !audioHint:
		f.MediaType = model.MediaEbook
	}
	return f
}
