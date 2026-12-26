package preview

import (
	"archive/zip"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"path"
	"slices"
	"strings"

	"github.com/notnedm/bookarr/internal/model"
)

const (
	// MaxEntrySize is the largest archive entry that is served.
	MaxEntrySize = 50 << 20
	maxXMLSize   = 8 << 20 // container, package and table of contents
	maxEntries   = 10_000  // chapters or table of contents lines
)

var (
	// ErrNotFound means the archive has no such entry.
	ErrNotFound = errors.New("preview: no such entry")
	// ErrTooLarge means an entry exceeds the size limit.
	ErrTooLarge = errors.New("preview: entry too large")
	// ErrInvalid means the file is not a readable EPUB.
	ErrInvalid = errors.New("preview: not a valid EPUB")
)

// Book is the reading structure of an EPUB.
type Book struct {
	Title string
	Spine []model.PreviewEntry // chapters in reading order
	TOC   []model.PreviewEntry
}

// Entry returns the archive member named by a zip-root relative path. Paths
// that could point outside the archive are never matched.
func Entry(zr *zip.Reader, name string) (*zip.File, error) {
	if !fs.ValidPath(name) || name == "." || strings.ContainsRune(name, '\\') {
		return nil, ErrNotFound
	}
	for _, f := range zr.File {
		if f.Name == name {
			if f.UncompressedSize64 > MaxEntrySize {
				return nil, ErrTooLarge
			}
			return f, nil
		}
	}
	return nil, ErrNotFound
}

var contentTypes = map[string]string{
	".xhtml": "application/xhtml+xml",
	".xht":   "application/xhtml+xml",
	".html":  "text/html; charset=utf-8",
	".htm":   "text/html; charset=utf-8",
	".css":   "text/css; charset=utf-8",
	".svg":   "image/svg+xml",
	".png":   "image/png",
	".jpg":   "image/jpeg",
	".jpeg":  "image/jpeg",
	".gif":   "image/gif",
	".webp":  "image/webp",
	".ttf":   "font/ttf",
	".otf":   "font/otf",
	".woff":  "font/woff",
	".woff2": "font/woff2",
}

// ContentType is the media type served for an entry, by extension.
func ContentType(name string) string {
	if t := contentTypes[strings.ToLower(path.Ext(name))]; t != "" {
		return t
	}
	return "application/octet-stream"
}

type opfItem struct {
	ID         string `xml:"id,attr"`
	Href       string `xml:"href,attr"`
	MediaType  string `xml:"media-type,attr"`
	Properties string `xml:"properties,attr"`
}

type opfPackage struct {
	Titles   []string  `xml:"metadata>title"`
	Manifest []opfItem `xml:"manifest>item"`
	Spine    struct {
		TOC   string `xml:"toc,attr"`
		Items []struct {
			IDRef  string `xml:"idref,attr"`
			Linear string `xml:"linear,attr"`
		} `xml:"itemref"`
	} `xml:"spine"`
}

// target is a place inside the archive.
type target struct{ entry, fragment string }

// resolve turns an href found in a document of directory dir into a target.
// External and escaping links are refused.
func resolve(dir, href string) (target, bool) {
	p, fragment, _ := strings.Cut(strings.TrimSpace(href), "#")
	if p == "" || strings.Contains(p, ":") && strings.Index(p, ":") < strings.IndexByte(p+"/", '/') {
		return target{}, false
	}
	if unescaped, err := url.PathUnescape(p); err == nil {
		p = unescaped
	}
	p = path.Join(dir, p)
	if !fs.ValidPath(p) || p == "." {
		return target{}, false
	}
	return target{p, fragment}, true
}

// url is the target as the client appends it to the resource base URL.
func (t target) url() string {
	segments := strings.Split(t.entry, "/")
	for i, s := range segments {
		segments[i] = url.PathEscape(s)
	}
	u := strings.Join(segments, "/")
	if t.fragment != "" {
		u += "#" + t.fragment
	}
	return u
}

type tocLine struct {
	target
	title string
	level int
}

func decoder(r io.Reader) *xml.Decoder {
	d := xml.NewDecoder(r)
	d.Strict = false
	d.Entity = xml.HTMLEntity
	d.CharsetReader = func(_ string, in io.Reader) (io.Reader, error) { return in, nil }
	return d
}

// withEntry runs fn over one of the small XML documents of the archive.
func withEntry(zr *zip.Reader, name string, fn func(io.Reader) error) error {
	f, err := Entry(zr, name)
	if err != nil {
		return err
	}
	if f.UncompressedSize64 > maxXMLSize {
		return ErrTooLarge
	}
	rc, err := f.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	return fn(io.LimitReader(rc, maxXMLSize))
}

func decodeEntry(zr *zip.Reader, name string, dst any) error {
	return withEntry(zr, name, func(r io.Reader) error { return decoder(r).Decode(dst) })
}

// Parse reads the title, spine and table of contents of an EPUB.
func Parse(zr *zip.Reader) (Book, error) {
	var book Book
	var container struct {
		Rootfiles []struct {
			Path string `xml:"full-path,attr"`
		} `xml:"rootfiles>rootfile"`
	}
	if err := decodeEntry(zr, "META-INF/container.xml", &container); err != nil {
		return book, fmt.Errorf("%w: container.xml: %w", ErrInvalid, err)
	}
	if len(container.Rootfiles) == 0 {
		return book, fmt.Errorf("%w: no package document", ErrInvalid)
	}
	opfPath := container.Rootfiles[0].Path
	var opf opfPackage
	if err := decodeEntry(zr, opfPath, &opf); err != nil {
		return book, fmt.Errorf("%w: package document: %w", ErrInvalid, err)
	}
	if len(opf.Titles) > 0 {
		book.Title = strings.TrimSpace(opf.Titles[0])
	}

	dir := path.Dir(opfPath)
	items := make(map[string]opfItem, len(opf.Manifest))
	var nav, ncx string
	for _, item := range opf.Manifest {
		items[item.ID] = item
		t, ok := resolve(dir, item.Href)
		if !ok {
			continue
		}
		if slices.Contains(strings.Fields(item.Properties), "nav") {
			nav = t.entry
		}
		if item.ID == opf.Spine.TOC || ncx == "" && item.MediaType == "application/x-dtbncx+xml" {
			ncx = t.entry
		}
	}

	// A broken table of contents leaves the book readable chapter by chapter.
	var toc []tocLine
	if nav != "" {
		toc = navTOC(zr, nav)
	}
	if len(toc) == 0 && ncx != "" {
		toc = ncxTOC(zr, ncx)
	}
	titles := make(map[string]string, len(toc))
	for _, line := range toc {
		book.TOC = append(book.TOC, model.PreviewEntry{Href: line.url(), Title: line.title, Level: line.level})
		if titles[line.entry] == "" {
			titles[line.entry] = line.title
		}
	}

	for _, ref := range opf.Spine.Items {
		item, ok := items[ref.IDRef]
		if !ok || ref.Linear == "no" || len(book.Spine) == maxEntries {
			continue
		}
		if t, ok := resolve(dir, item.Href); ok {
			t.fragment = ""
			book.Spine = append(book.Spine, model.PreviewEntry{Href: t.url(), Title: titles[t.entry]})
		}
	}
	if len(book.Spine) == 0 {
		return book, fmt.Errorf("%w: no chapters", ErrInvalid)
	}
	return book, nil
}

// navTOC reads the <nav epub:type="toc"> list of an EPUB 3 navigation document.
func navTOC(zr *zip.Reader, name string) []tocLine {
	var out []tocLine
	dir := path.Dir(name)
	_ = withEntry(zr, name, func(r io.Reader) error {
		d := decoder(r)
		d.AutoClose = xml.HTMLAutoClose
		inTOC, lists := false, 0
		var link *tocLine // the <a> being read
		var text strings.Builder
		for len(out) < maxEntries {
			token, err := d.Token()
			if err != nil {
				return err
			}
			switch t := token.(type) {
			case xml.StartElement:
				switch {
				case t.Name.Local == "nav":
					inTOC = slices.Contains(strings.Fields(attr(t, "type")), "toc")
				case inTOC && t.Name.Local == "ol":
					lists++
				case inTOC && t.Name.Local == "a":
					if to, ok := resolve(dir, attr(t, "href")); ok {
						link = &tocLine{target: to, level: max(lists-1, 0)}
						text.Reset()
					}
				}
			case xml.CharData:
				if link != nil {
					text.Write(t)
				}
			case xml.EndElement:
				switch {
				case inTOC && t.Name.Local == "nav":
					return nil
				case inTOC && t.Name.Local == "ol":
					lists--
				case link != nil && t.Name.Local == "a":
					if link.title = strings.Join(strings.Fields(text.String()), " "); link.title != "" {
						out = append(out, *link)
					}
					link = nil
				}
			}
		}
		return nil
	})
	return out
}

func attr(t xml.StartElement, local string) string {
	for _, a := range t.Attr {
		if a.Name.Local == local {
			return a.Value
		}
	}
	return ""
}

type navPoint struct {
	Label   string `xml:"navLabel>text"`
	Content struct {
		Src string `xml:"src,attr"`
	} `xml:"content"`
	Points []navPoint `xml:"navPoint"`
}

// ncxTOC reads the table of contents of an EPUB 2.
func ncxTOC(zr *zip.Reader, name string) []tocLine {
	var doc struct {
		Points []navPoint `xml:"navMap>navPoint"`
	}
	if decodeEntry(zr, name, &doc) != nil {
		return nil
	}
	var out []tocLine
	dir := path.Dir(name)
	var walk func([]navPoint, int)
	walk = func(points []navPoint, level int) {
		for _, p := range points {
			title := strings.Join(strings.Fields(p.Label), " ")
			if to, ok := resolve(dir, p.Content.Src); ok && title != "" && len(out) < maxEntries {
				out = append(out, tocLine{to, title, level})
			}
			walk(p.Points, level+1)
		}
	}
	walk(doc.Points, 0)
	return out
}
