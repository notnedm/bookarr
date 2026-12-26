package metadata

import (
	"regexp"
	"strings"

	"github.com/notnedm/bookarr/internal/model"
)

// Formats that make a record a different book from the plain text of the same
// name. The plain form is "".
const (
	formatGraphic = "graphic"
	formatOmnibus = "omnibus"
)

var (
	// Both match normalised text.
	graphicWords = regexp.MustCompile(`\b(graphic novels?|comics?|manga|illustrated edition)\b`)
	omnibusWords = regexp.MustCompile(`\b(box(ed)? set|boxset|omnibus|collection|(trilogy|quartet) box(ed)?)\b`)

	// bookNumber is a subtitle saying nothing but the place in a series.
	bookNumber = regexp.MustCompile(`^(book|bk|volume|vol) (\d+|one|two|three|four|five|six|seven|eight|nine|ten|eleven|twelve)$`)
	// keepsTitle marks subtitles that only make sense after their title.
	keepsTitle = regexp.MustCompile(`^and\b|\bedition\b|^(a|an) (.* )?(novel|novella|story|tale|thriller|mystery|memoir|romance)$`)
)

// FormatOf tells what kind of book the wording of a record describes: "graphic"
// for comic adaptations and illustrated editions, "omnibus" for several books
// in one, else "". Records of different formats are never the same book.
func FormatOf(title, subtitle, series string) string {
	text := normalize(title + " " + subtitle + " " + series)
	if graphicWords.MatchString(text) {
		return formatGraphic
	}
	if omnibusWords.MatchString(text) {
		return formatOmnibus
	}
	for _, s := range []string{title, subtitle, series} {
		if strings.Contains(s, " / ") || bookRange.MatchString(s) {
			return formatOmnibus
		}
	}
	return ""
}

// cleanTitle repairs titles that carry the series name in place of the book's
// and drops subtitles that add nothing.
func cleanTitle(w *model.Work) {
	sub := normalize(w.Subtitle)
	if sub == "" {
		return
	}
	title := normalize(w.Title)
	if bookNumber.MatchString(sub) || strings.Contains(" "+title+" ", " "+sub+" ") {
		w.Subtitle = ""
		return
	}
	// "Percy Jackson" / "Sea of Monsters" in "Percy Jackson and the Olympians".
	series := strings.TrimPrefix(normalize(w.Series), "the ")
	title = strings.TrimPrefix(title, "the ")
	if title != "" && strings.HasPrefix(series+" ", title+" ") && !keepsTitle.MatchString(sub) &&
		!collectionWord.MatchString(w.Subtitle) && FormatOf("", w.Subtitle, "") == "" {
		w.Title, w.Subtitle = w.Subtitle, ""
	}
}
