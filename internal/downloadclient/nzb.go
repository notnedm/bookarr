package downloadclient

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
)

const maxNZBBytes = 20 << 20

// FetchNZB downloads an NZB file, following up to five redirects, and checks
// that it is one. Errors never include the URL path or query, which often
// carry API keys.
func FetchNZB(ctx context.Context, hc *http.Client, url string) ([]byte, error) {
	f, err := fetch(ctx, hc, url, "NZB", maxNZBBytes)
	if err != nil {
		return nil, err
	}
	if f.magnet != "" {
		return nil, errors.New("downloadclient: fetch NZB: redirected to a magnet link")
	}
	if err := checkNZB(f.body); err != nil {
		return nil, fmt.Errorf("downloadclient: fetch NZB from %s: response is not an NZB file (content type %q): %w",
			f.host, f.contentType, err)
	}
	return f.body, nil
}

// FetchFile downloads what a user-supplied http(s) link points at, up to 20 MiB,
// following up to five redirects; a redirect to magnet: returns the magnet link
// instead. name is the served file name, "" when unknown. The content is not
// checked. Errors never include more of the URL than its host.
func FetchFile(ctx context.Context, hc *http.Client, url string) (data []byte, name, magnet string, err error) {
	f, err := fetch(ctx, hc, url, "download", maxNZBBytes)
	return f.body, f.name, f.magnet, err
}

// CheckNZB reports why data is not a complete NZB document listing files.
func CheckNZB(data []byte) error { return checkNZB(data) }

// checkNZB streams through the XML, requiring an <nzb> root with a <file>.
func checkNZB(nzb []byte) error {
	dec := xml.NewDecoder(bytes.NewReader(nzb))
	// NZBs often declare ISO-8859-1. Only the structure is checked here.
	dec.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return asciiReader{r}, nil }
	root, files := "", 0
	for {
		token, err := dec.RawToken()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if start, ok := token.(xml.StartElement); ok {
			if root == "" {
				root = start.Name.Local
			} else if start.Name.Local == "file" {
				files++
			}
		}
	}
	// RawToken does not match tags; a truncated document lacks its end tag.
	if root != "nzb" || !bytes.Contains(nzb[max(0, len(nzb)-1024):], []byte("</nzb>")) {
		return errors.New("no complete <nzb> document")
	}
	if files == 0 {
		return errors.New("it lists no files")
	}
	return nil
}

// asciiReader replaces every non-ASCII byte, making any ASCII-compatible
// charset valid UTF-8.
type asciiReader struct{ r io.Reader }

func (a asciiReader) Read(p []byte) (int, error) {
	n, err := a.r.Read(p)
	for i, b := range p[:n] {
		if b >= 0x80 {
			p[i] = '?'
		}
	}
	return n, err
}
