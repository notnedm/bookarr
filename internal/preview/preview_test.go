package preview

import (
	"archive/zip"
	"bytes"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/notnedm/bookarr/internal/model"
)

func archive(t *testing.T, files map[string]string) *zip.Reader {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for name, body := range files {
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		f.Write([]byte(body))
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil && !errors.Is(err, zip.ErrInsecurePath) {
		t.Fatal(err)
	}
	return zr
}

const container = `<?xml version="1.0"?><container xmlns="urn:oasis:names:tc:opendocument:xmlns:container">
<rootfiles><rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/></rootfiles></container>`

func opf(extra, spineAttr string) string {
	return `<?xml version="1.0"?><package xmlns="http://www.idpf.org/2007/opf">
<metadata xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:title>Emma</dc:title><meta name="cover" content="x"/></metadata>
<manifest>
<item id="c1" href="text/ch%201.xhtml" media-type="application/xhtml+xml"/>
<item id="c2" href="text/ch2.xhtml" media-type="application/xhtml+xml"/>
<item id="out" href="../../evil.xhtml" media-type="application/xhtml+xml"/>` + extra + `</manifest>
<spine` + spineAttr + `><itemref idref="c1"/><itemref idref="out"/><itemref idref="c2"/></spine></package>`
}

var wantSpine = []model.PreviewEntry{{Href: "OEBPS/text/ch%201.xhtml", Title: "One"}, {Href: "OEBPS/text/ch2.xhtml", Title: "Two"}}

var wantTOC = []model.PreviewEntry{
	{Href: "OEBPS/text/ch%201.xhtml", Title: "One"},
	{Href: "OEBPS/text/ch2.xhtml#part", Title: "Two", Level: 1},
}

func TestParse(t *testing.T) {
	ncx := `<?xml version="1.0"?><ncx xmlns="http://www.daisy.org/z3986/2005/ncx/"><navMap>
<navPoint><navLabel><text>One</text></navLabel><content src="text/ch%201.xhtml"/>
<navPoint><navLabel><text>Two</text></navLabel><content src="text/ch2.xhtml#part"/></navPoint></navPoint></navMap></ncx>`
	nav := `<?xml version="1.0"?><!DOCTYPE html><html xmlns="http://www.w3.org/1999/xhtml" xmlns:epub="http://www.idpf.org/2007/ops"><head><meta charset="utf-8"></head><body>
<nav epub:type="landmarks"><ol><li><a href="../text/ch2.xhtml">Start</a></li></ol></nav>
<nav epub:type="toc"><h1>Contents&nbsp;</h1><ol><li><a href="../text/ch%201.xhtml"><span>One</span></a>
<ol><li><a href="../text/ch2.xhtml#part">Two</a></li></ol></li></ol></nav></body></html>`
	for name, files := range map[string]map[string]string{
		"ncx": {
			"OEBPS/content.opf": opf(`<item id="ncx" href="toc.ncx" media-type="application/x-dtbncx+xml"/>`, ` toc="ncx"`),
			"OEBPS/toc.ncx":     ncx,
		},
		"nav": {
			"OEBPS/content.opf":   opf(`<item id="nav" href="nav/nav.xhtml" properties="nav" media-type="application/xhtml+xml"/>`, ""),
			"OEBPS/nav/nav.xhtml": nav,
		},
	} {
		files["META-INF/container.xml"] = container
		book, err := Parse(archive(t, files))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if book.Title != "Emma" || !slices.Equal(book.Spine, wantSpine) || !slices.Equal(book.TOC, wantTOC) {
			t.Errorf("%s: %+v", name, book)
		}
	}
	if _, err := Parse(archive(t, map[string]string{"a.txt": "x"})); !errors.Is(err, ErrInvalid) {
		t.Errorf("not an EPUB: %v", err)
	}
}

func TestEntryRefusesTraversal(t *testing.T) {
	zr := archive(t, map[string]string{"OEBPS/a.css": "a", "../secret": "s", "/abs": "s", `..\win`: "s"})
	if _, err := Entry(zr, "OEBPS/a.css"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"../secret", "/abs", `..\win`, "OEBPS/../OEBPS/a.css", "OEBPS//a.css", "", "."} {
		if _, err := Entry(zr, name); !errors.Is(err, ErrNotFound) {
			t.Errorf("Entry(%q) = %v", name, err)
		}
	}
}

func TestToken(t *testing.T) {
	s := NewSigner()
	now := time.Unix(1_000_000, 0)
	s.now = func() time.Time { return now }
	token := s.Sign(7, 3, time.Hour)
	if file, user, err := s.Verify(token); err != nil || file != 7 || user != 3 {
		t.Fatalf("Verify = %d, %d, %v", file, user, err)
	}
	// Changing any character, or signing with another key, voids it.
	for i := range token {
		c := byte('A')
		if token[i] == c {
			c = 'B'
		}
		if _, _, err := s.Verify(token[:i] + string(c) + token[i+1:]); err == nil {
			t.Fatalf("tampered at %d accepted", i)
		}
	}
	if _, _, err := NewSigner().Verify(token); !errors.Is(err, ErrToken) {
		t.Errorf("foreign key: %v", err)
	}
	now = now.Add(time.Hour)
	if _, _, err := s.Verify(token); !errors.Is(err, ErrToken) {
		t.Errorf("expired: %v", err)
	}
}
