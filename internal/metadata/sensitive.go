package metadata

import (
	"regexp"
	"slices"
	"strings"
)

// Sensitive content (ARCHITECTURE §20.5): books about hate symbols and the
// like, whose covers many households do not want on a home page.
var (
	sensitiveTopic = regexp.MustCompile(`(?i)\b(holocaust|nazis?|nazism|neo-?naz(?:is?|ism)|national socialism|` +
		`hitler|swastikas?|concentration[ -]camps?|ku[ -]klux[ -]klan|white[ -](?:supremacy|supremacists?)|genocides?)\b`)
	// Science fiction's "nuclear holocaust" is not the Holocaust.
	otherHolocaust = regexp.MustCompile(`(?i)\b(nuclear|atomic)[ -]holocaust\b`)
)

// sensitiveTitles are works whose subjects may not give them away, as
// normalised titles without their subtitle.
var sensitiveTitles = []string{
	"maus", "maus i", "maus ii", "maus 1", "maus 2", "the complete maus", "metamaus",
	"mein kampf", "the turner diaries", "the protocols of the elders of zion",
}

// IsSensitive reports whether a work with this title and these subjects is kept
// off the home page by default. Pass the provider's full subject list.
func IsSensitive(title string, subjects []string) bool {
	main := title
	if i := strings.IndexAny(main, ":(["); i > 0 {
		main = main[:i]
	}
	return slices.Contains(sensitiveTitles, normalize(main)) ||
		sensitiveText(title) || slices.ContainsFunc(subjects, sensitiveText)
}

func sensitiveText(s string) bool {
	if !sensitiveTopic.MatchString(s) {
		return false
	}
	return sensitiveTopic.MatchString(otherHolocaust.ReplaceAllString(s, ""))
}
