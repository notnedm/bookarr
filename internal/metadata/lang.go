package metadata

import (
	"slices"
	"strings"
)

// languages maps ISO 639-1 to ISO 639-2/B (MARC, used by Open Library), plus
// the ISO 639-2/T code and the English name (used by Audible).
var languages = []struct{ iso1, marc, alt, name string }{
	{"af", "afr", "", "afrikaans"},
	{"ar", "ara", "", "arabic"},
	{"bg", "bul", "", "bulgarian"},
	{"bn", "ben", "", "bengali"},
	{"ca", "cat", "", "catalan"},
	{"cs", "cze", "ces", "czech"},
	{"cy", "wel", "cym", "welsh"},
	{"da", "dan", "", "danish"},
	{"de", "ger", "deu", "german"},
	{"el", "gre", "ell", "greek"},
	{"en", "eng", "", "english"},
	{"es", "spa", "", "spanish"},
	{"et", "est", "", "estonian"},
	{"eu", "baq", "eus", "basque"},
	{"fa", "per", "fas", "persian"},
	{"fi", "fin", "", "finnish"},
	{"fr", "fre", "fra", "french"},
	{"ga", "gle", "", "irish"},
	{"he", "heb", "", "hebrew"},
	{"hi", "hin", "", "hindi"},
	{"hr", "hrv", "", "croatian"},
	{"hu", "hun", "", "hungarian"},
	{"hy", "arm", "hye", "armenian"},
	{"id", "ind", "", "indonesian"},
	{"is", "ice", "isl", "icelandic"},
	{"it", "ita", "", "italian"},
	{"ja", "jpn", "", "japanese"},
	{"ka", "geo", "kat", "georgian"},
	{"ko", "kor", "", "korean"},
	{"la", "lat", "", "latin"},
	{"lt", "lit", "", "lithuanian"},
	{"lv", "lav", "", "latvian"},
	{"mk", "mac", "mkd", "macedonian"},
	{"ms", "may", "msa", "malay"},
	{"nl", "dut", "nld", "dutch"},
	{"no", "nor", "nob", "norwegian"},
	{"pl", "pol", "", "polish"},
	{"pt", "por", "", "portuguese"},
	{"ro", "rum", "ron", "romanian"},
	{"ru", "rus", "", "russian"},
	{"sk", "slo", "slk", "slovak"},
	{"sl", "slv", "", "slovenian"},
	{"sq", "alb", "sqi", "albanian"},
	{"sr", "srp", "", "serbian"},
	{"sv", "swe", "", "swedish"},
	{"ta", "tam", "", "tamil"},
	{"th", "tha", "", "thai"},
	{"tr", "tur", "", "turkish"},
	{"uk", "ukr", "", "ukrainian"},
	{"ur", "urd", "", "urdu"},
	{"vi", "vie", "", "vietnamese"},
	{"zh", "chi", "zho", "chinese"},
}

var languageCodes = func() map[string]string {
	m := make(map[string]string, len(languages)*4)
	for _, l := range languages {
		for _, k := range []string{l.iso1, l.marc, l.alt, l.name} {
			if k != "" {
				m[k] = l.iso1
			}
		}
	}
	m["mandarin_chinese"] = "zh"
	return m
}()

// normLang converts a MARC code, locale tag, English name or Open Library
// language key to ISO 639-1. It returns "" when the language is unknown and the
// input itself for codes without an ISO 639-1 mapping, which therefore never
// match a filter.
func normLang(s string) string {
	s = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(s, "/languages/")))
	if i := strings.IndexByte(s, '-'); i > 0 {
		s = s[:i]
	}
	switch s {
	case "", "und", "mul", "zxx":
		return ""
	}
	if code, ok := languageCodes[s]; ok {
		return code
	}
	return s
}

// marcCode returns the MARC code for an ISO 639-1 language, or "".
func marcCode(iso1 string) string {
	for _, l := range languages {
		if l.iso1 == iso1 {
			return l.marc
		}
	}
	return ""
}

func normLangs(codes []string) []string {
	var out []string
	for _, c := range codes {
		if l := normLang(c); l != "" && !slices.Contains(out, l) {
			out = append(out, l)
		}
	}
	return out
}

// languageFilter normalises a requested language list; nil means any.
func languageFilter(codes []string) []string {
	if slices.ContainsFunc(codes, func(c string) bool { return strings.EqualFold(strings.TrimSpace(c), "all") }) {
		return nil
	}
	return normLangs(codes)
}

// languageAllowed reports whether a work with the given languages passes the
// filter. Unknown languages pass.
func languageAllowed(have, want []string) bool {
	return len(want) == 0 || len(have) == 0 ||
		slices.ContainsFunc(have, func(l string) bool { return slices.Contains(want, l) })
}

// pickLanguage chooses the language to display for a multi-language work: a
// requested one, else English, else the first.
func pickLanguage(have, want []string) string {
	for _, l := range want {
		if slices.Contains(have, l) {
			return l
		}
	}
	if slices.Contains(have, "en") {
		return "en"
	}
	if len(have) > 0 {
		return have[0]
	}
	return ""
}
