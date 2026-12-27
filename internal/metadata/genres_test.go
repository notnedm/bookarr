package metadata

import (
	"slices"
	"testing"

	"github.com/notnedm/bookarr/internal/model"
)

func TestCleanGenres(t *testing.T) {
	got := cleanGenres([]string{
		"Translations into Indonesian", "nyt:trade_fiction_paperback=2008-01-05",
		"Serie:Percy_Jackson_and_the_Olympians", "series:Dune", "General", "Accessible book",
		"Protected DAISY", "In library", "Lending library", "Large type books", "OverDrive",
		"New York Times bestseller", "New York Times reviewed", "Children's audiobooks",
		"Juvenile Fiction / Fantasy / General", " fantasy ", "Camps",
	})
	if want := []string{"Juvenile Fiction", "Fantasy", "Camps"}; !slices.Equal(got, want) {
		t.Errorf("genres = %q, want %q", got, want)
	}
	long := []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k"}
	if got := cleanGenres(long); !slices.Equal(got, long[:maxGenres]) {
		t.Errorf("capped = %q", got)
	}
}

func TestGenrePrecedence(t *testing.T) {
	member := func(src source, genres ...string) *candidate {
		return newCandidate(src, model.Work{Title: "Dune", Genres: genres}, nil, nil)
	}
	for _, tc := range []struct {
		members []*candidate
		want    string
	}{
		{[]*candidate{member(srcOpenLibrary, "ol"), member(srcGoogle, "gb"), member(srcHardcover, "hc")}, "hc"},
		{[]*candidate{member(srcOpenLibrary, "ol"), member(srcGoogle, "gb"), member(srcGoodreads, "gr")}, "gr"},
		{[]*candidate{member(srcOpenLibrary, "ol"), member(srcGoogle, "gb"), member(srcHardcover)}, "gb"},
		{[]*candidate{member(srcOpenLibrary, "ol"), member(srcGoogle)}, "ol"},
	} {
		if got := (&cluster{members: tc.members}).work().Genres; !slices.Equal(got, []string{tc.want}) {
			t.Errorf("genres = %q, want %q", got, tc.want)
		}
	}
}
