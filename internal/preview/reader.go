package preview

import (
	"bytes"
	"regexp"
	"strconv"
	"strings"
)

// MaxStyledSize is the largest document that reader settings are applied to.
const MaxStyledSize = 8 << 20

const (
	minSize, maxSize, sizeStep = 75, 200, 5
	defaultSize                = 100
)

// The allowed values of each setting by token; the empty string of a field of
// ReaderSettings means its default.
var (
	lineHeights = map[string]string{"12": "1.2", "15": "1.5", "18": "1.8"}
	fonts       = map[string]string{
		"original": "",
		"serif":    `Georgia,"Iowan Old Style","Times New Roman",serif`,
		"sans":     `system-ui,-apple-system,"Segoe UI",Roboto,Helvetica,Arial,sans-serif`,
	}
	// "system" follows the device: light, or dark under prefers-color-scheme.
	themes = map[string]struct{ bg, fg, link string }{
		"system": {"#fff", "#111827", "#1d4ed8"},
		"light":  {"#fff", "#111827", "#1d4ed8"},
		"sepia":  {"#f4ecd8", "#433422", "#8a4b14"},
		"dark":   {"#111827", "#d1d5db", "#93c5fd"},
	}
	widths  = map[string]string{"n": "34em", "w": "46em", "f": "none"}
	margins = map[string]string{"s": "0.5em", "m": "1.5em", "l": "3em"}
)

// ReaderSettings is how the reader wants chapters to look.
type ReaderSettings struct {
	size                                   int
	lineHeight, font, theme, width, margin string // tokens without their prefix
}

var defaults = ReaderSettings{size: defaultSize, lineHeight: "15", font: "original", theme: "system", width: "w", margin: "m"}

// ParseReaderSettings reads the compact form, such as "s110.l15.fserif.tdark.wn.mm".
// Unknown and invalid tokens are ignored.
func ParseReaderSettings(rs string) ReaderSettings {
	s := defaults
	for token := range strings.SplitSeq(rs, ".") {
		if token == "" {
			continue
		}
		value := token[1:]
		switch token[0] {
		case 's':
			if n, err := strconv.Atoi(value); err == nil && n >= minSize && n <= maxSize && n%sizeStep == 0 {
				s.size = n
			}
		case 'l':
			set(&s.lineHeight, lineHeights, value)
		case 'f':
			set(&s.font, fonts, value)
		case 't':
			set(&s.theme, themes, value)
		case 'w':
			set(&s.width, widths, value)
		case 'm':
			set(&s.margin, margins, value)
		}
	}
	return s
}

func set[V any](field *string, allowed map[string]V, value string) {
	if _, ok := allowed[value]; ok {
		*field = value
	}
}

// encode is the canonical compact form; defaults are left out.
func (s ReaderSettings) encode() string {
	var tokens []string
	if s.size != defaultSize {
		tokens = append(tokens, "s"+strconv.Itoa(s.size))
	}
	for _, t := range [][3]string{
		{"l", s.lineHeight, defaults.lineHeight},
		{"f", s.font, defaults.font},
		{"t", s.theme, defaults.theme},
		{"w", s.width, defaults.width},
		{"m", s.margin, defaults.margin},
	} {
		if t[1] != t[2] {
			tokens = append(tokens, t[0]+t[1])
		}
	}
	return strings.Join(tokens, ".")
}

// style is the stylesheet element. It comes before the book's own styles, so
// everything is !important. It holds no "<" or "&" and so is valid XHTML.
func (s ReaderSettings) style() string {
	theme := themes[s.theme]
	var b strings.Builder
	b.WriteString(`<style id="bookarr-reader">`)
	b.WriteString("html{font-size:" + strconv.Itoa(s.size) + "%!important}")
	colours := func(t struct{ bg, fg, link string }, override bool) {
		b.WriteString("html,body{background:" + t.bg + "!important;color:" + t.fg + "!important}")
		if override {
			// The book's own colours would be unreadable on these backgrounds.
			b.WriteString("body *{color:inherit!important;background-color:transparent!important}")
		}
		b.WriteString("a:link,a:visited{color:" + t.link + "!important}")
	}
	colours(theme, s.theme == "sepia" || s.theme == "dark")
	if s.theme == "system" {
		b.WriteString("@media (prefers-color-scheme:dark){")
		colours(themes["dark"], true)
		b.WriteString("}")
	}
	b.WriteString("body{box-sizing:border-box!important;max-width:" + widths[s.width] + "!important;margin:0 auto!important;padding:" + margins[s.margin] + "!important}")
	b.WriteString("body,body p,body div,body li{line-height:" + lineHeights[s.lineHeight] + "!important}")
	if family := fonts[s.font]; family != "" {
		b.WriteString("body,body p,body div,body span{font-family:" + family + "!important}")
	}
	b.WriteString("img,svg{max-width:100%!important}img{height:auto!important}")
	b.WriteString("</style>")
	return b.String()
}

var (
	headTag = regexp.MustCompile(`(?i)<head(\s[^>]*)?>`)
	htmlTag = regexp.MustCompile(`(?i)<html(\s[^>]*)?>`)
	// relativeLink ends where the query of a link to another document belongs.
	relativeLink = regexp.MustCompile(`(?i)(<a\s(?:[^>]*?\s)?href\s*=\s*["'][^"'#?:<>]+)(["'#])`)
)

// Apply returns an HTML or XHTML document with the settings, as the parts to
// write one after another. Links to other chapters carry the settings along.
func (s ReaderSettings) Apply(doc []byte) [][]byte {
	// UTF-16 cannot take ASCII markup.
	if bytes.HasPrefix(doc, []byte{0xff, 0xfe}) || bytes.HasPrefix(doc, []byte{0xfe, 0xff}) {
		return [][]byte{doc}
	}
	if query := s.encode(); query != "" {
		doc = relativeLink.ReplaceAll(doc, []byte("${1}?rs="+query+"${2}"))
	}
	// After <head>; without one, inside <html> so that XHTML stays well-formed.
	at := 0
	if loc := headTag.FindIndex(doc); loc != nil {
		at = loc[1]
	} else if loc := htmlTag.FindIndex(doc); loc != nil {
		at = loc[1]
	}
	return [][]byte{doc[:at], []byte(s.style()), doc[at:]}
}
