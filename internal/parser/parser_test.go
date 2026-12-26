package parser

import (
	"reflect"
	"strings"
	"testing"

	"github.com/notnedm/bookarr/internal/model"
)

func TestParse(t *testing.T) {
	const e, a = model.MediaEbook, model.MediaAudiobook
	for _, tc := range []struct {
		title string
		want  Parsed
	}{
		{"Andy Weir - Project Hail Mary (2021) [EPUB]", Parsed{Format: "epub", MediaType: e}},
		{"Project.Hail.Mary.Andy.Weir.2021.RETAIL.EPUB.eBook-GRP", Parsed{Format: "epub", MediaType: e, Retail: true}},
		{"Brandon Sanderson - Mistborn (retail) (azw3 mobi)", Parsed{Format: "azw3", MediaType: e, Retail: true}},
		{"Terry Pratchett - Mort.azw", Parsed{Format: "azw3", MediaType: e}},
		{"Saga Vol 1 (2012) (Digital) (cbz)", Parsed{Format: "cbz", MediaType: e}},
		{"Some Textbook 3rd Edition PDF", Parsed{Format: "pdf", MediaType: e}},
		{"Stephen King - It.epub", Parsed{Format: "epub", MediaType: e}},
		{"The English Patient - Michael Ondaatje epub", Parsed{Format: "epub", MediaType: e}},
		{"The Italian Job - A. Writer [mobi]", Parsed{Format: "mobi", MediaType: e}},
		{"Magnum Opus - Some Author (epub)", Parsed{Format: "epub", MediaType: e}},
		{"Marquis de Sade - Justine epub", Parsed{Format: "epub", MediaType: e}},
		{"Frank Schätzing - Der Schwarm [German] [EPUB]", Parsed{Format: "epub", MediaType: e, Languages: []string{"de"}}},
		{"Frank.Schaetzing.Der.Schwarm.GERMAN.RETAIL.eBook", Parsed{MediaType: e, Languages: []string{"de"}, Retail: true}},
		{"Ken Follett - Die Säulen der Erde (Deutsch) mobi", Parsed{Format: "mobi", MediaType: e, Languages: []string{"de"}}},
		{"Joël Dicker - La Vérité (French) epub", Parsed{Format: "epub", MediaType: e, Languages: []string{"fr"}}},
		{"Victor Hugo - Les Miserables FRENCH epub", Parsed{Format: "epub", MediaType: e, Languages: []string{"fr"}}},
		{"Carlos Ruiz Zafón - La sombra del viento [Español] [epub]", Parsed{Format: "epub", MediaType: e, Languages: []string{"es"}}},
		{"Umberto Eco - Il nome della rosa [ITA] epub", Parsed{Format: "epub", MediaType: e, Languages: []string{"it"}}},
		{"Harry Mulisch - De ontdekking van de hemel [NL] epub", Parsed{Format: "epub", MediaType: e, Languages: []string{"nl"}}},
		{"Paulo Coelho - O Alquimista portuguese.epub", Parsed{Format: "epub", MediaType: e, Languages: []string{"pt"}}},
		{"Lem - Solaris [POL] fb2", Parsed{Format: "fb2", MediaType: e, Languages: []string{"pl"}}},
		{"Tolstoy - War and Peace (ENG, RUS) djvu", Parsed{Format: "djvu", MediaType: e, Languages: []string{"en", "ru"}}},
		{"Haruki Murakami - 1Q84 Japanese Edition epub", Parsed{Format: "epub", MediaType: e, Languages: []string{"ja"}}},
		{"Andy Weir - Project Hail Mary (Unabridged) M4B 64kbps", Parsed{Format: "m4b", MediaType: a, BitrateKbps: 64}},
		{"Dune - Frank Herbert [Audiobook] MP3 128 kbps", Parsed{Format: "mp3", MediaType: a, BitrateKbps: 128}},
		{"Dune read by Scott Brick (read by Simon Vance) MP3 VBR", Parsed{Format: "mp3", MediaType: a}},
		{"Neil Gaiman - Coraline [Abridged] [mp3 96k]", Parsed{Format: "mp3", MediaType: a, BitrateKbps: 96, Abridged: true}},
		{"The Hobbit narrated by Andy Serkis", Parsed{MediaType: a}},
		{"Sapiens (2015) Audio Book English", Parsed{MediaType: a, Languages: []string{"en"}}},
		{"Becoming - Michelle Obama m4b + pdf", Parsed{Format: "m4b", MediaType: a}},
		{"Circe - Madeline Miller MP3 64kbps CBR", Parsed{Format: "mp3", MediaType: a, BitrateKbps: 64}},
		{"Hoerbuch Momo GER 192kb/s", Parsed{MediaType: a, BitrateKbps: 192, Languages: []string{"de"}}},
		{"Tchaikovsky - Children of Time [FLAC]", Parsed{Format: "flac", MediaType: a}},
		{"Some Book 2019 opus", Parsed{Format: "opus", MediaType: a}},
		{"Plain Title - Some Author", Parsed{}},
	} {
		if got := Parse(tc.title); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("Parse(%q) = %+v, want %+v", tc.title, got, tc.want)
		}
	}
}

func TestFormatFromPath(t *testing.T) {
	for _, tc := range []struct {
		path, format string
		mt           model.MediaType
		ok           bool
	}{
		{"/books/A.EPUB", "epub", model.MediaEbook, true},
		{"/books/a.azw", "azw3", model.MediaEbook, true},
		{"disc 1/01.M4B", "m4b", model.MediaAudiobook, true},
		{"cover.jpg", "", "", false},
		{"mp3", "", "", false},
	} {
		format, mt, ok := FormatFromPath(tc.path)
		if format != tc.format || mt != tc.mt || ok != tc.ok {
			t.Errorf("FormatFromPath(%q) = %q %q %v", tc.path, format, mt, ok)
		}
	}
}

var (
	ebookProfile = Profile{MediaType: model.MediaEbook, Formats: []string{"epub", "azw3", "mobi"}, Languages: []string{"en"}, MaxSizeMB: 100}
	audioProfile = Profile{MediaType: model.MediaAudiobook, Formats: []string{"m4b", "mp3"}, Languages: []string{"en"}, MinBitrateKbps: 64, MinSizeMB: 50, RejectAbridged: true}
)

func release(title string) model.Release {
	return model.Release{Title: title, Protocol: "torrent", Seeders: 10, Size: 2 << 20}
}

func TestEvaluate(t *testing.T) {
	dune := BookRef{Title: "Dune", Authors: []string{"Frank Herbert"}}
	audio := func(title string) model.Release {
		r := release(title)
		r.Size = 500 << 20
		return r
	}
	noSeeders := release("Frank Herbert - Dune epub")
	noSeeders.Seeders = 0
	usenet := noSeeders
	usenet.Protocol = "usenet"
	huge := release("Frank Herbert - Dune epub")
	huge.Size = 200 << 20
	audioCategory := release("Frank Herbert - Dune")
	audioCategory.Categories = []int{3030}

	for _, tc := range []struct {
		name    string
		profile Profile
		book    BookRef
		release model.Release
		reject  string // substring of the only rejection; empty means accepted
	}{
		{"good ebook", ebookProfile, dune, release("Frank Herbert - Dune [EPUB]"), ""},
		{"unknown format", ebookProfile, dune, release("Frank Herbert - Dune"), ""},
		{"good audiobook", audioProfile, dune, audio("Frank Herbert - Dune M4B 64kbps"), ""},
		{"ebook for audiobook", audioProfile, dune, audio("Frank Herbert - Dune epub"), "Wrong media type"},
		{"audiobook for ebook", ebookProfile, dune, release("Frank Herbert - Dune Unabridged"), "Wrong media type"},
		{"category media type", ebookProfile, dune, audioCategory, "Wrong media type"},
		{"bundle serves ebook", ebookProfile, dune, release("Frank Herbert - Dune (epub + m4b)"), ""},
		{"disallowed format", ebookProfile, dune, release("Frank Herbert - Dune pdf"), "Format PDF"},
		{"foreign language", ebookProfile, dune, release("Frank Herbert - Dune [German] epub"), "Language de"},
		{"multi language", ebookProfile, dune, release("Frank Herbert - Dune [GER ENG] epub"), ""},
		{"default english rejected", Profile{MediaType: model.MediaEbook, Languages: []string{"de"}}, dune, release("Frank Herbert - Dune epub"), "Language en"},
		{"language word in title", ebookProfile, BookRef{"The French Lieutenant's Woman", []string{"John Fowles"}}, release("John Fowles (1969) The French Lieutenants Woman epub"), ""},
		{"low bitrate", audioProfile, dune, audio("Frank Herbert - Dune mp3 32kbps"), "Bitrate 32"},
		{"abridged", audioProfile, dune, audio("Frank Herbert - Dune Abridged mp3"), "abridged"},
		{"too small", audioProfile, dune, release("Frank Herbert - Dune m4b"), "below the minimum"},
		{"too big", ebookProfile, dune, huge, "above the maximum"},
		{"no seeders", ebookProfile, dune, noSeeders, "No seeders"},
		{"usenet without seeders", ebookProfile, dune, usenet, ""},
		{"wrong title", ebookProfile, dune, release("Frank Herbert - The Dosadi Experiment epub"), "does not match"},
		{"wrong author", ebookProfile, BookRef{"It", []string{"Stephen King"}}, release("It Ends with Us - Colleen Hoover epub"), "does not match"},
		{"short title needs author", ebookProfile, dune, release("Dune epub"), "does not match"},
		{"long title without author", ebookProfile, BookRef{"The Seven Husbands of Evelyn Hugo", []string{"Taylor Jenkins Reid"}}, release("The Seven Husbands of Evelyn Hugo epub"), ""},
		{"diacritics and subtitle", ebookProfile, BookRef{"Les Misérables: A Novel", []string{"Hugo, Victor"}}, release("Victor.Hugo.Les.Miserables.epub"), ""},
		{"apostrophe", ebookProfile, BookRef{"Ender's Game", []string{"Orson Scott Card"}}, release("Orson Scott Card - Enders Game epub"), ""},
		{"suffix author", ebookProfile, BookRef{"Slaughterhouse-Five", []string{"Kurt Vonnegut Jr."}}, release("Vonnegut - Slaughterhouse Five epub"), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := Evaluate(tc.profile, tc.book, tc.release)
			if tc.reject == "" {
				if !d.Accepted {
					t.Errorf("rejected: %v", d.Rejections)
				}
				return
			}
			if d.Accepted || len(d.Rejections) != 1 || !strings.Contains(d.Rejections[0], tc.reject) {
				t.Errorf("accepted=%v rejections=%q, want only %q", d.Accepted, d.Rejections, tc.reject)
			}
		})
	}
}

func TestScoreOrdering(t *testing.T) {
	dune := BookRef{Title: "Dune", Authors: []string{"Frank Herbert"}}
	score := func(title string, seeders int) int {
		r := release(title)
		r.Seeders = seeders
		return Evaluate(ebookProfile, dune, r).Score
	}
	for _, tc := range []struct {
		name          string
		better, worse int
	}{
		{"format outranks seeders", score("Frank Herbert - Dune epub", 1), score("Frank Herbert - Dune mobi", 5000)},
		{"known format outranks unknown", score("Frank Herbert - Dune mobi", 1), score("Frank Herbert - Dune", 5000)},
		{"retail bonus", score("Frank Herbert - Dune retail epub", 10), score("Frank Herbert - Dune epub", 10)},
		{"seeders", score("Frank Herbert - Dune epub", 100), score("Frank Herbert - Dune epub", 2)},
		{"exact title over sequel", score("Frank Herbert - Dune epub", 10), score("Frank Herbert - Dune Messiah epub", 20)},
	} {
		if tc.better <= tc.worse {
			t.Errorf("%s: %d <= %d", tc.name, tc.better, tc.worse)
		}
	}
	if d := Evaluate(ebookProfile, dune, release("Frank Herbert - Dune (mobi, epub)")); d.Format != "epub" {
		t.Errorf("format = %q, want best of bundle", d.Format)
	}
}

func TestBetter(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want bool
	}{
		{"epub", "mobi", true}, {"mobi", "epub", false}, {"epub", "epub", false},
		{"mobi", "pdf", true}, {"pdf", "mobi", false}, {"AZW", "mobi", true},
	} {
		if got := Better(ebookProfile, tc.a, tc.b); got != tc.want {
			t.Errorf("Better(%q, %q) = %v", tc.a, tc.b, got)
		}
	}
}
