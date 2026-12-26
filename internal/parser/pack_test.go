package parser

import (
	"slices"
	"testing"
)

func TestParsePack(t *testing.T) {
	pack := Pack{IsPack: true, Complete: true}
	span := func(from, to int) Pack { return Pack{IsPack: true, From: from, To: to} }
	sized := func(n int) Pack { return Pack{IsPack: true, Complete: true, From: 1, To: n} }
	list := func(titles ...string) Pack { return Pack{IsPack: true, Titles: titles} }
	one := Pack{}

	for title, want := range map[string]Pack{
		"The Hunger Games Trilogy":                                   sized(3),
		"Suzanne.Collins.The.Hunger.Games.Trilogy.EPUB":              sized(3),
		"Robin Hobb - Farseer Trilogy (retail) [EPUB]":               sized(3),
		"The Broken Earth Trilogy Box Set":                           sized(3),
		"Inheritance Cycle Quartet M4B":                              sized(4),
		"Andy Weir - The Martian, Artemis, Project Hail Mary":        list("The Martian", "Artemis", "Project Hail Mary"),
		"Dune + Dune Messiah (Frank Herbert) EPUB":                   list("Dune", "Dune Messiah"),
		"Red Rising / Golden Son / Morning Star":                     list("Red Rising", "Golden Son", "Morning Star"),
		"Stormlight Archive Books 1-4":                               span(1, 4),
		"Brandon Sanderson - Stormlight Archive, Books 1 to 4 [M4B]": span(1, 4),
		"The Expanse 1-9 epub":                                       span(1, 9),
		"Discworld #1-5":                                             span(1, 5),
		"Mistborn Book 1-3":                                          span(1, 3),
		"Harry Potter Complete Collection":                           pack,
		"Terry Pratchett - Discworld Complete Series":                pack,
		"The Complete Sherlock Holmes Series":                        pack,
		"Narnia Omnibus":                                             pack,
		"Harry Potter Boxed Set":                                     pack,

		"Andy Weir - Project Hail Mary EPUB":                      one,
		"Frank Herbert - Dune Messiah (Dune #2)":                  one,
		"Suzanne Collins - Catching Fire (Hunger Games, Book 2)":  one,
		"The Final Empire (Mistborn Trilogy, Book 1)":             one,
		"Jane Austen - Pride and Prejudice":                       one,
		"C.S. Lewis - The Lion, the Witch and the Wardrobe":       one,
		"Terry Pratchett & Neil Gaiman - Good Omens":              one,
		"Preston, Douglas & Child, Lincoln - Relic":               one,
		"Stephen King - 11-22-63":                                 one,
		"Joseph Heller - Catch-22 (1961) MOBI":                    one,
		"Ken Liu - The Paper Menagerie and Other Stories":         one,
		"Stormlight Archive Book 2 - 10th Anniversary Unabridged": one,
	} {
		got := ParsePack(title)
		if got.IsPack != want.IsPack || got.Complete != want.Complete || got.From != want.From || got.To != want.To ||
			!slices.Equal(got.Titles, want.Titles) {
			t.Errorf("ParsePack(%q) = %+v, want %+v", title, got, want)
		}
	}
}

func TestFindTitlesPrefersLongest(t *testing.T) {
	titles := [][]string{TitleWords("Dune"), TitleWords("Dune Messiah")}
	got := FindTitles(Words("Frank Herbert - Dune Messiah"), titles)
	if got[0] != -1 || got[1] < 0 {
		t.Errorf("FindTitles = %v", got)
	}
}
