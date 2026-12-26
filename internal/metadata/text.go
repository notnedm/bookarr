package metadata

import (
	"encoding/json"
	"html"
	"regexp"
	"strings"
	"time"
	"unicode"
)

var (
	htmlBreak = regexp.MustCompile(`(?i)<\s*(br|/p|/div|/li)\b[^>]*>`)
	htmlTag   = regexp.MustCompile(`</?[a-zA-Z][^>]*>`)
	blankRuns = regexp.MustCompile(`\n{3,}`)
	year      = regexp.MustCompile(`\b(1[0-9]{3}|20[0-9]{2})\b`)
)

// plainText strips the HTML some providers put in descriptions.
func plainText(s string) string {
	s = htmlBreak.ReplaceAllString(s, "\n")
	s = htmlTag.ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	return strings.TrimSpace(blankRuns.ReplaceAllString(s, "\n\n"))
}

// normDate reduces a provider date to "YYYY-MM-DD" or "YYYY".
func normDate(s string) string {
	if len(s) >= 10 {
		if _, err := time.Parse(time.DateOnly, s[:10]); err == nil {
			return s[:10]
		}
	}
	return year.FindString(s)
}

// mostlyNonLatin reports whether most letters of s are of another script.
func mostlyNonLatin(s string) bool {
	balance := 0
	for _, r := range s {
		switch {
		case unicode.Is(unicode.Latin, r):
			balance--
		case unicode.IsLetter(r):
			balance++
		}
	}
	return balance > 0
}

// textValue decodes Open Library text, either a string or {"value": string}.
type textValue string

func (t *textValue) UnmarshalJSON(b []byte) error {
	if len(b) > 0 && b[0] == '{' {
		var v struct {
			Value string `json:"value"`
		}
		err := json.Unmarshal(b, &v)
		*t = textValue(v.Value)
		return err
	}
	return json.Unmarshal(b, (*string)(t))
}

func first[T any](s []T) T {
	var zero T
	if len(s) == 0 {
		return zero
	}
	return s[0]
}

func firstN[T any](s []T, n int) []T {
	return s[:min(len(s), n)]
}
