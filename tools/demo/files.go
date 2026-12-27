package main

import (
	"archive/zip"
	"bytes"
	_ "embed"
	"encoding/binary"
	"fmt"
	"html"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// One second of silence each; audio files are padded from these.
var (
	//go:embed media/silence.mp3
	silenceMP3 []byte
	//go:embed media/silence.m4b
	silenceM4B []byte
)

func writeFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

// writeAudio writes a playable file that reports the size of a minutes long
// 64 kbps recording. The padding is a hole, so it takes no disk space.
func writeAudio(path string, minutes int) error {
	size := int64(minutes) * 60 * 8000
	data := silenceMP3
	if filepath.Ext(path) == ".m4b" {
		// An MP4 "free" box covers the padding, so the file stays well formed.
		data = binary.BigEndian.AppendUint32(bytes.Clone(silenceM4B), uint32(size-int64(len(silenceM4B))))
		data = append(data, "free"...)
	}
	if err := writeFile(path, data); err != nil {
		return err
	}
	return os.Truncate(path, size)
}

// ozChapterTitles are the chapters of The Wonderful Wizard of Oz, for the
// player screenshot.
var ozChapterTitles = []string{
	"The Cyclone", "The Council with the Munchkins", "How Dorothy Saved the Scarecrow",
	"The Road Through the Forest", "The Rescue of the Tin Woodman", "The Cowardly Lion",
	"The Journey to the Great Oz", "The Deadly Poppy Field", "The Queen of the Field Mice",
	"The Guardian of the Gates", "The Wonderful City of Oz", "The Search for the Wicked Witch",
	"The Rescue", "The Winged Monkeys", "The Discovery of Oz, the Terrible",
	"The Magic Art of the Great Humbug", "How the Balloon Was Launched", "Away to the South",
	"Attacked by the Fighting Trees", "The Dainty China Country", "The Lion Becomes the King of Beasts",
	"The Country of the Quadlings", "Glinda the Good Witch Grants Dorothy's Wish", "Home Again",
}

// writeChapteredAudio writes a silent M4B of the given length with chapters,
// so the player shows a real timeline. It needs ffmpeg; without it the file is
// writeAudio's chapterless one.
func writeChapteredAudio(path string, minutes int, titles []string) error {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		return writeAudio(path, minutes)
	}
	total := minutes * 60_000 // milliseconds
	var meta strings.Builder
	meta.WriteString(";FFMETADATA1\n")
	// Chapters of uneven length (±20 %), adding up to the whole book.
	weights, sum := make([]int, len(titles)), 0
	for i := range weights {
		weights[i] = 80 + (i*37)%41
		sum += weights[i]
	}
	start := 0
	for i, title := range titles {
		end := start + total*weights[i]/sum
		if i == len(titles)-1 {
			end = total
		}
		fmt.Fprintf(&meta, "[CHAPTER]\nTIMEBASE=1/1000\nSTART=%d\nEND=%d\ntitle=%s\n", start, end, strings.NewReplacer("=", `\=`, ";", `\;`, "#", `\#`).Replace(title))
		start = end
	}
	metaPath := path + ".ffmeta"
	if err := writeFile(metaPath, []byte(meta.String())); err != nil {
		return err
	}
	defer os.Remove(metaPath)
	cmd := exec.Command(ffmpeg, "-loglevel", "error", "-y", "-f", "lavfi", "-i", "anullsrc=r=8000:cl=mono",
		"-i", metaPath, "-map", "0:a", "-map_metadata", "1", "-map_chapters", "1",
		"-t", fmt.Sprint(minutes*60), "-c:a", "aac", "-b:a", "8k", "-f", "mp4", path)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("ffmpeg: %v: %s", err, out)
	}
	return nil
}

// ozChapters are the openings of the first three chapters of The Wonderful
// Wizard of Oz (public domain), for the preview screenshot.
var ozChapters = []chapter{
	{"The Cyclone", []string{
		"Dorothy lived in the midst of the great Kansas prairies, with Uncle Henry, who was a farmer, and Aunt Em, who was the farmer’s wife. Their house was small, for the lumber to build it had to be carried by wagon many miles.",
		"There were four walls, a floor and a roof, which made one room; and this room contained a rusty looking cookstove, a cupboard for the dishes, a table, three or four chairs, and the beds.",
		"When Dorothy stood in the doorway and looked around, she could see nothing but the great gray prairie on every side. Not a tree nor a house broke the broad sweep of flat country that reached to the edge of the sky in all directions.",
	}},
	{"The Council with the Munchkins", []string{
		"She was awakened by a shock, so sudden and severe that if Dorothy had not been lying on the soft bed she might have been hurt.",
		"The cyclone had set the house down very gently—for a cyclone—in the midst of a country of marvelous beauty. There were lovely patches of greensward all about, with stately trees bearing rich and luscious fruits.",
	}},
	{"How Dorothy Saved the Scarecrow", []string{
		"When Dorothy was left alone she began to feel hungry. So she went to the cupboard and cut herself some bread, which she spread with butter.",
		"She gave some to Toto, and taking a pail from the shelf she carried it down to the little brook and filled it with clear, sparkling water.",
	}},
}

type chapter struct {
	title      string
	paragraphs []string
}

func chapters(b *book) []chapter {
	if b.slug == "wonderful-wizard-of-oz" {
		return ozChapters
	}
	out := make([]chapter, 3)
	for i := range out {
		out[i] = chapter{fmt.Sprintf("Chapter %d", i+1), []string{b.description, "This is a short sample edition made for the Bookarr demo."}}
	}
	return out
}

func xhtml(title, body string) string {
	return `<?xml version="1.0" encoding="utf-8"?>
<!DOCTYPE html>
<html xmlns="http://www.w3.org/1999/xhtml" xmlns:epub="http://www.idpf.org/2007/ops">
<head><title>` + html.EscapeString(title) + `</title><link rel="stylesheet" type="text/css" href="style.css"/></head>
<body>` + body + `</body></html>`
}

const (
	containerXML = `<?xml version="1.0"?><container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container">` +
		`<rootfiles><rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/></rootfiles></container>`
	stylesheet = `body{font-family:Georgia,serif;line-height:1.6;margin:2em auto;max-width:34em;padding:0 1em}h1{text-align:center;font-weight:normal;margin:2em 0}p{text-align:justify;text-indent:1.4em;margin:0 0 .4em}`
)

// writeEPUB writes a three chapter EPUB 3 with the book's cover.
func writeEPUB(path string, b *book) error {
	cover, err := covers.ReadFile("covers/" + b.slug + ".jpg")
	if err != nil {
		return err
	}
	title, id := html.EscapeString(b.title), "urn:bookarr-demo:"+b.slug
	var manifest, spine, nav, ncx strings.Builder
	files := map[string]string{"style.css": stylesheet}
	var names []string
	for i, c := range chapters(b) {
		name := fmt.Sprintf("chapter%d.xhtml", i+1)
		body := "<h1>" + html.EscapeString(c.title) + "</h1>"
		for _, p := range c.paragraphs {
			body += "<p>" + html.EscapeString(p) + "</p>"
		}
		files[name] = xhtml(c.title, body)
		names = append(names, name)
		fmt.Fprintf(&manifest, `<item id="c%d" href="%s" media-type="application/xhtml+xml"/>`, i+1, name)
		fmt.Fprintf(&spine, `<itemref idref="c%d"/>`, i+1)
		fmt.Fprintf(&nav, `<li><a href="%s">%s</a></li>`, name, html.EscapeString(c.title))
		fmt.Fprintf(&ncx, `<navPoint id="n%d" playOrder="%d"><navLabel><text>%s</text></navLabel><content src="%s"/></navPoint>`,
			i+1, i+1, html.EscapeString(c.title), name)
	}
	files["nav.xhtml"] = xhtml("Contents", `<nav epub:type="toc"><h1>Contents</h1><ol>`+nav.String()+`</ol></nav>`)
	files["toc.ncx"] = `<?xml version="1.0" encoding="utf-8"?><ncx xmlns="http://www.daisy.org/z3986/2005/ncx/" version="2005-1">` +
		`<head><meta name="dtb:uid" content="` + id + `"/></head><docTitle><text>` + title + `</text></docTitle><navMap>` + ncx.String() + `</navMap></ncx>`
	files["content.opf"] = `<?xml version="1.0" encoding="utf-8"?><package xmlns="http://www.idpf.org/2007/opf" version="3.0" unique-identifier="id">` +
		`<metadata xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:identifier id="id">` + id + `</dc:identifier><dc:title>` + title +
		`</dc:title><dc:creator>` + html.EscapeString(b.by.name) + `</dc:creator><dc:language>en</dc:language>` +
		`<meta property="dcterms:modified">2020-01-01T00:00:00Z</meta><meta name="cover" content="cover"/></metadata><manifest>` +
		`<item id="cover" href="cover.jpg" media-type="image/jpeg" properties="cover-image"/>` +
		`<item id="nav" href="nav.xhtml" media-type="application/xhtml+xml" properties="nav"/>` +
		`<item id="ncx" href="toc.ncx" media-type="application/x-dtbncx+xml"/><item id="css" href="style.css" media-type="text/css"/>` +
		manifest.String() + `</manifest><spine toc="ncx">` + spine.String() + `</spine></package>`
	names = append(names, "content.opf", "nav.xhtml", "toc.ncx", "style.css")

	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	add := func(name string, method uint16, data []byte) {
		if err == nil {
			w, e := z.CreateHeader(&zip.FileHeader{Name: name, Method: method})
			if e == nil {
				_, e = w.Write(data)
			}
			err = e
		}
	}
	add("mimetype", zip.Store, []byte("application/epub+zip"))
	add("META-INF/container.xml", zip.Deflate, []byte(containerXML))
	for _, name := range names {
		add("OEBPS/"+name, zip.Deflate, []byte(files[name]))
	}
	add("OEBPS/cover.jpg", zip.Store, cover)
	if err != nil {
		return err
	}
	if err := z.Close(); err != nil {
		return err
	}
	return writeFile(path, buf.Bytes())
}

// writePDF writes a one page PDF naming the book.
func writePDF(path string, b *book) error {
	text := fmt.Sprintf("BT /F1 20 Tf 72 720 Td (%s) Tj ET", strings.NewReplacer(`\`, `\\`, "(", `\(`, ")", `\)`).Replace(b.title))
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(text), text),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
	}
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.4\n")
	offsets := make([]int, len(objects))
	for i, o := range objects {
		offsets[i] = buf.Len()
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xref := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)
	for _, off := range offsets {
		fmt.Fprintf(&buf, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xref)
	return writeFile(path, buf.Bytes())
}
