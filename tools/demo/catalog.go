package main

import (
	"embed"
	"fmt"
	"slices"
	"strings"
)

// covers are public domain scans; see covers/SOURCES.md.
//
//go:embed covers/*.jpg
var covers embed.FS

type author struct {
	id, name, born, died, bio string
}

var authors = []*author{
	{name: "L. Frank Baum", born: "15 May 1856", died: "6 May 1919", bio: "American author of the Oz books."},
	{name: "Arthur Conan Doyle", born: "22 May 1859", died: "7 July 1930", bio: "British writer and physician who created Sherlock Holmes."},
	{name: "L. M. Montgomery", born: "30 November 1874", died: "24 April 1942", bio: "Canadian author of Anne of Green Gables."},
	{name: "Lewis Carroll"}, {name: "J. M. Barrie"}, {name: "Kenneth Grahame"}, {name: "Frances Hodgson Burnett"},
	{name: "Robert Louis Stevenson"}, {name: "Jack London"}, {name: "Mark Twain"}, {name: "Louisa May Alcott"},
	{name: "Jane Austen"}, {name: "Charlotte Brontë"}, {name: "Bram Stoker"}, {name: "H. G. Wells"},
	{name: "Edgar Rice Burroughs"}, {name: "Agatha Christie"}, {name: "John Buchan"}, {name: "Wilkie Collins"},
	{name: "F. Scott Fitzgerald"}, {name: "Benjamin Franklin"}, {name: "Frederick Douglass"},
	{name: "Booker T. Washington"}, {name: "W. E. B. Du Bois"}, {name: "Henry David Thoreau"},
}

type series struct {
	name, asin, description string
}

var (
	oz     = &series{"Oz", "B0DEMOOZ00", "Dorothy and her friends in the fairyland of Oz."}
	holmes = &series{"Sherlock Holmes", "B0DEMOSH00", "The cases of the consulting detective of Baker Street, as told by Dr. Watson."}
	anne   = &series{"Anne of Green Gables", "B0DEMOAG00", "Anne Shirley grows up on Prince Edward Island."}

	allSeries = []*series{oz, holmes, anne}
)

// book is one public domain work of the demo catalogue.
type book struct {
	slug, title, author string
	year, pages         int
	publisher           string
	subjects            []string
	series              *series
	position            int
	minutes             int // of the audiobook
	description         string

	// Set by init.
	n  int // 1-based: cover id, Open Library work number
	by *author
}

func (b *book) workID() string    { return fmt.Sprintf("OL%dW", 9000000+b.n) }
func (b *book) foreignID() string { return "ol:" + b.workID() }
func (b *book) asin() string      { return fmt.Sprintf("B0DEMO%04d", b.n) }

func (b *book) narrator() string {
	narrators := []string{"Eleanor Marsh", "Thomas Wren", "Clara Whitfield", "Julian Ashby"}
	return narrators[b.n%len(narrators)]
}

const (
	fantasy = "Fantasy"
	scifi   = "Science fiction"
	mystery = "Mystery and detective stories"
	romance = "Romance"
	thrill  = "Thriller"
	bio     = "Biography"
	history = "History"
	young   = "Young adult fiction"
	advent  = "Adventure"
)

var books = []*book{
	{slug: "wonderful-wizard-of-oz", title: "The Wonderful Wizard of Oz", author: "L. Frank Baum", year: 1900, pages: 259, publisher: "George M. Hill Company", subjects: []string{fantasy, young, advent}, series: oz, position: 1, minutes: 238,
		description: "A Kansas cyclone carries Dorothy and her dog Toto to the Land of Oz. To find her way home she follows the yellow brick road to the Emerald City, gathering a Scarecrow, a Tin Woodman and a Cowardly Lion on the way."},
	{slug: "marvelous-land-of-oz", title: "The Marvelous Land of Oz", author: "L. Frank Baum", year: 1904, pages: 287, publisher: "Reilly & Britton", subjects: []string{fantasy, young}, series: oz, position: 2, minutes: 286,
		description: "A boy named Tip flees the witch Mombi with Jack Pumpkinhead and finds the Emerald City under siege."},
	{slug: "ozma-of-oz", title: "Ozma of Oz", author: "L. Frank Baum", year: 1907, pages: 270, publisher: "Reilly & Britton", subjects: []string{fantasy, advent}, series: oz, position: 3, minutes: 254,
		description: "Washed ashore in the Land of Ev, Dorothy joins Princess Ozma to rescue a royal family from the Nome King."},
	{slug: "dorothy-and-the-wizard-in-oz", title: "Dorothy and the Wizard in Oz", author: "L. Frank Baum", year: 1908, pages: 256, publisher: "Reilly & Britton", subjects: []string{fantasy, advent}, series: oz, position: 4, minutes: 247,
		description: "An earthquake drops Dorothy and the Wizard into strange countries far below the ground."},
	{slug: "road-to-oz", title: "The Road to Oz", author: "L. Frank Baum", year: 1909, pages: 261, publisher: "Reilly & Britton", subjects: []string{fantasy, young}, series: oz, position: 5, minutes: 231,
		description: "Dorothy sets out to show a shaggy stranger the way and ends up at Ozma's birthday party."},
	{slug: "emerald-city-of-oz", title: "The Emerald City of Oz", author: "L. Frank Baum", year: 1910, pages: 295, publisher: "Reilly & Britton", subjects: []string{fantasy}, series: oz, position: 6, minutes: 342,
		description: "Dorothy brings Aunt Em and Uncle Henry to live in Oz while the Nome King plots an invasion."},

	{slug: "study-in-scarlet", title: "A Study in Scarlet", author: "Arthur Conan Doyle", year: 1887, pages: 176, publisher: "Ward, Lock & Co.", subjects: []string{mystery, thrill}, series: holmes, position: 1, minutes: 260,
		description: "Dr. Watson takes lodgings with an eccentric named Sherlock Holmes and is soon drawn into a murder in an empty house."},
	{slug: "sign-of-the-four", title: "The Sign of the Four", author: "Arthur Conan Doyle", year: 1890, pages: 189, publisher: "Spencer Blackett", subjects: []string{mystery, thrill}, series: holmes, position: 2, minutes: 265,
		description: "A yearly gift of a single pearl leads Holmes to a stolen treasure and a pact between four men."},
	{slug: "adventures-of-sherlock-holmes", title: "The Adventures of Sherlock Holmes", author: "Arthur Conan Doyle", year: 1892, pages: 307, publisher: "George Newnes", subjects: []string{mystery}, series: holmes, position: 3, minutes: 690,
		description: "Twelve cases, from A Scandal in Bohemia to The Adventure of the Copper Beeches."},
	{slug: "memoirs-of-sherlock-holmes", title: "The Memoirs of Sherlock Holmes", author: "Arthur Conan Doyle", year: 1893, pages: 279, publisher: "George Newnes", subjects: []string{mystery}, series: holmes, position: 4, minutes: 540,
		description: "Further cases, ending with the detective's struggle with Professor Moriarty at the Reichenbach Falls."},
	{slug: "hound-of-the-baskervilles", title: "The Hound of the Baskervilles", author: "Arthur Conan Doyle", year: 1902, pages: 359, publisher: "George Newnes", subjects: []string{mystery, thrill}, series: holmes, position: 5, minutes: 383,
		description: "An old family curse and a gigantic hound on Dartmoor put the heir to Baskerville Hall in danger."},

	{slug: "anne-of-green-gables", title: "Anne of Green Gables", author: "L. M. Montgomery", year: 1908, pages: 429, publisher: "L. C. Page & Co.", subjects: []string{young, romance}, series: anne, position: 1, minutes: 618,
		description: "The Cuthberts meant to adopt a boy to help on the farm. The talkative red-haired girl waiting at the station has other plans."},
	{slug: "anne-of-avonlea", title: "Anne of Avonlea", author: "L. M. Montgomery", year: 1909, pages: 367, publisher: "L. C. Page & Co.", subjects: []string{young, romance}, series: anne, position: 2, minutes: 570,
		description: "At sixteen, Anne returns to the Avonlea school as its teacher."},

	{slug: "alices-adventures-in-wonderland", title: "Alice's Adventures in Wonderland", author: "Lewis Carroll", year: 1865, pages: 192, publisher: "Macmillan", subjects: []string{fantasy, young}, minutes: 164,
		description: "Alice follows a White Rabbit down a hole into a world where nothing keeps its size or its sense."},
	{slug: "peter-pan", title: "Peter Pan", author: "J. M. Barrie", year: 1911, pages: 267, publisher: "Hodder & Stoughton", subjects: []string{fantasy, young, advent}, minutes: 300,
		description: "The Darling children fly to the Neverland with a boy who will not grow up."},
	{slug: "wind-in-the-willows", title: "The Wind in the Willows", author: "Kenneth Grahame", year: 1908, pages: 302, publisher: "Methuen", subjects: []string{fantasy, young}, minutes: 397,
		description: "Mole, Rat, Badger and the irrepressible Mr. Toad on the river bank and the open road."},
	{slug: "secret-garden", title: "The Secret Garden", author: "Frances Hodgson Burnett", year: 1911, pages: 375, publisher: "Frederick A. Stokes", subjects: []string{young}, minutes: 492,
		description: "A lonely girl finds a walled garden that has been locked for ten years."},
	{slug: "treasure-island", title: "Treasure Island", author: "Robert Louis Stevenson", year: 1883, pages: 292, publisher: "Cassell & Co.", subjects: []string{advent, young, thrill}, minutes: 428,
		description: "A sea chest, a map and a one-legged cook carry Jim Hawkins after buried gold."},
	{slug: "kidnapped", title: "Kidnapped", author: "Robert Louis Stevenson", year: 1886, pages: 311, publisher: "Cassell & Co.", subjects: []string{advent, history, thrill}, minutes: 489,
		description: "David Balfour is sold aboard a brig and flees across the Scottish Highlands."},
	{slug: "call-of-the-wild", title: "The Call of the Wild", author: "Jack London", year: 1903, pages: 231, publisher: "Macmillan", subjects: []string{advent}, minutes: 195,
		description: "Buck, a ranch dog, is stolen and sold into the Klondike gold rush."},
	{slug: "tom-sawyer", title: "The Adventures of Tom Sawyer", author: "Mark Twain", year: 1876, pages: 274, publisher: "American Publishing Company", subjects: []string{young, advent}, minutes: 430,
		description: "Whitewashed fences, a midnight graveyard and a cave on the Mississippi."},
	{slug: "little-women", title: "Little Women", author: "Louisa May Alcott", year: 1868, pages: 430, publisher: "Roberts Brothers", subjects: []string{young, romance}, minutes: 1100,
		description: "Meg, Jo, Beth and Amy March grow up while their father is away at war."},
	{slug: "pride-and-prejudice", title: "Pride and Prejudice", author: "Jane Austen", year: 1813, pages: 476, publisher: "T. Egerton", subjects: []string{romance}, minutes: 695,
		description: "Elizabeth Bennet and Mr. Darcy misjudge each other thoroughly before they get it right."},
	{slug: "jane-eyre", title: "Jane Eyre", author: "Charlotte Brontë", year: 1847, pages: 532, publisher: "Smith, Elder & Co.", subjects: []string{romance, thrill}, minutes: 1148,
		description: "An orphaned governess, a brooding employer and a secret in the attic of Thornfield Hall."},
	{slug: "dracula", title: "Dracula", author: "Bram Stoker", year: 1897, pages: 418, publisher: "Archibald Constable", subjects: []string{thrill, fantasy, mystery}, minutes: 940,
		description: "Journals and letters record the Count's arrival in England and the small band that hunts him."},
	{slug: "time-machine", title: "The Time Machine", author: "H. G. Wells", year: 1895, pages: 152, publisher: "William Heinemann", subjects: []string{scifi, advent}, minutes: 205,
		description: "A Victorian inventor travels to the year 802,701."},
	{slug: "war-of-the-worlds", title: "The War of the Worlds", author: "H. G. Wells", year: 1898, pages: 303, publisher: "William Heinemann", subjects: []string{scifi, thrill}, minutes: 395,
		description: "Cylinders from Mars land in Surrey."},
	{slug: "princess-of-mars", title: "A Princess of Mars", author: "Edgar Rice Burroughs", year: 1917, pages: 326, publisher: "A. C. McClurg", subjects: []string{scifi, advent, romance}, minutes: 430,
		description: "John Carter wakes on the red planet Barsoom."},
	{slug: "tarzan-of-the-apes", title: "Tarzan of the Apes", author: "Edgar Rice Burroughs", year: 1914, pages: 401, publisher: "A. C. McClurg", subjects: []string{advent, scifi}, minutes: 515,
		description: "A child of English nobility is raised by apes in the African forest."},
	{slug: "mysterious-affair-at-styles", title: "The Mysterious Affair at Styles", author: "Agatha Christie", year: 1920, pages: 296, publisher: "John Lane", subjects: []string{mystery}, minutes: 415,
		description: "Hercule Poirot's first case: a poisoning behind a locked door."},
	{slug: "thirty-nine-steps", title: "The Thirty-Nine Steps", author: "John Buchan", year: 1915, pages: 253, publisher: "William Blackwood", subjects: []string{thrill, mystery, advent}, minutes: 260,
		description: "Richard Hannay goes on the run with a dead man's notebook."},
	{slug: "moonstone", title: "The Moonstone", author: "Wilkie Collins", year: 1868, pages: 528, publisher: "Tinsley Brothers", subjects: []string{mystery}, minutes: 1180,
		description: "A yellow diamond vanishes from a country house on the night it is given."},
	{slug: "great-gatsby", title: "The Great Gatsby", author: "F. Scott Fitzgerald", year: 1925, pages: 218, publisher: "Charles Scribner's Sons", subjects: []string{romance, history}, minutes: 289,
		description: "Nick Carraway watches his neighbour's parties and the green light across the bay."},
	{slug: "autobiography-of-benjamin-franklin", title: "The Autobiography of Benjamin Franklin", author: "Benjamin Franklin", year: 1791, pages: 242, publisher: "Houghton Mifflin", subjects: []string{bio, history}, minutes: 480,
		description: "Printer, inventor and statesman, in his own words."},
	{slug: "narrative-of-frederick-douglass", title: "Narrative of the Life of Frederick Douglass", author: "Frederick Douglass", year: 1845, pages: 125, publisher: "Anti-Slavery Office", subjects: []string{bio, history}, minutes: 270,
		description: "Douglass's account of his enslavement and escape."},
	{slug: "up-from-slavery", title: "Up from Slavery", author: "Booker T. Washington", year: 1901, pages: 330, publisher: "Doubleday, Page & Co.", subjects: []string{bio, history}, minutes: 460,
		description: "From slavery to the founding of the Tuskegee Institute."},
	{slug: "souls-of-black-folk", title: "The Souls of Black Folk", author: "W. E. B. Du Bois", year: 1903, pages: 265, publisher: "A. C. McClurg", subjects: []string{history, bio}, minutes: 430,
		description: "Essays on race, education and the veil."},
	{slug: "walden", title: "Walden", author: "Henry David Thoreau", year: 1854, pages: 357, publisher: "Ticknor and Fields", subjects: []string{bio, history}, minutes: 670,
		description: "Two years in a cabin by a pond."},
}

var bySlug = map[string]*book{}

// trending is the order of the fake trending list.
var trending []*book

func init() {
	byName := map[string]*author{}
	for i, a := range authors {
		a.id = fmt.Sprintf("OL%dA", 9100001+i)
		byName[a.name] = a
	}
	for i, b := range books {
		b.n, b.by = i+1, byName[b.author]
		if b.by == nil {
			panic("demo: unknown author " + b.author)
		}
		bySlug[b.slug] = b
	}
	for _, slug := range strings.Fields(`wonderful-wizard-of-oz pride-and-prejudice dracula hound-of-the-baskervilles
		great-gatsby secret-garden treasure-island jane-eyre peter-pan time-machine anne-of-green-gables
		mysterious-affair-at-styles alices-adventures-in-wonderland little-women war-of-the-worlds
		princess-of-mars call-of-the-wild wind-in-the-willows thirty-nine-steps tarzan-of-the-apes`) {
		trending = append(trending, bySlug[slug])
	}
}

// subjectSlug is Open Library's subject key form.
func subjectSlug(s string) string { return strings.ReplaceAll(strings.ToLower(s), " ", "_") }

func booksWhere(keep func(*book) bool) []*book {
	return slices.DeleteFunc(slices.Clone(books), func(b *book) bool { return !keep(b) })
}

// words reduces s to lowercase words for loose matching.
func words(s string) string {
	s = strings.NewReplacer("'", "", "’", "", "ë", "e", ".", " ", "-", " ", ":", " ", ",", " ").Replace(strings.ToLower(s))
	return strings.Join(strings.Fields(s), " ")
}

// matches reports whether every word of query occurs in the title or author.
func (b *book) matches(query string) bool {
	have := strings.Fields(words(b.title + " " + b.author))
	for _, w := range strings.Fields(words(query)) {
		if !slices.Contains(have, w) {
			return false
		}
	}
	return true
}
