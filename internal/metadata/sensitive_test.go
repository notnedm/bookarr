package metadata

import "testing"

func TestIsSensitive(t *testing.T) {
	for _, tc := range []struct {
		title    string
		subjects []string
		want     bool
	}{
		{title: "Maus", want: true},
		{title: "Maus I: A Survivor's Tale", want: true},
		{title: "A Survivor's Tale", subjects: []string{"Comics", "Holocaust, Jewish (1939-1945)"}, want: true},
		{title: "The Book", subjects: []string{"Neo-Nazism"}, want: true},
		{title: "Hitler's Willing Executioners", want: true},
		{title: "Emma", subjects: []string{"Fiction", "Courtship"}},
		{title: "Mausoleum", subjects: []string{"Ignazio (Fictitious character)"}},
		{title: "The Road", subjects: []string{"Nuclear holocaust"}},
	} {
		if got := IsSensitive(tc.title, tc.subjects); got != tc.want {
			t.Errorf("IsSensitive(%q, %v) = %v", tc.title, tc.subjects, got)
		}
	}
}

// The subject that gives a book away is often past the ten genres kept, and may
// come from a provider that does not give the merged work its identity.
func TestSensitiveSurvivesTruncationAndMerge(t *testing.T) {
	subjects := []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "Holocaust"}
	doc := olDoc{Key: "/works/OL1W", Title: "Night", Subject: subjects, AuthorName: []string{"Elie Wiesel"}}
	ol := doc.candidate("", nil)
	if !ol.w.Sensitive || len(ol.w.Genres) != maxGenres {
		t.Fatalf("open library = %+v", ol.w)
	}
	hc := newCandidate(srcHardcover, ol.w, nil, nil)
	hc.w.Sensitive, hc.w.ForeignID = false, "hc:1"
	if w := (&cluster{members: []*candidate{ol, hc}}).work(); !w.Sensitive {
		t.Errorf("merged = %+v", w)
	}
}
