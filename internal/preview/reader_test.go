package preview

import (
	"bytes"
	"strings"
	"testing"
)

func apply(rs, doc string) string {
	return string(bytes.Join(ParseReaderSettings(rs).Apply([]byte(doc)), nil))
}

func TestReaderSettingsInjection(t *testing.T) {
	got := apply("s110.l18.fserif.tdark.wn.ml", `<?xml version="1.0"?><html><head><title>x</title></head><body/></html>`)
	for _, want := range []string{
		`<head><style id="bookarr-reader">`, "font-size:110%", "line-height:1.8", "Georgia", "#111827!important",
		"max-width:34em", "padding:3em", `</style><title>x</title>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %s", want, got)
		}
	}
}

func TestReaderSettingsInvalidTokens(t *testing.T) {
	const doc = `<html><head></head></html>`
	got := apply(`s999.s111.l20.fcomic.t</style><script>.wx.mxl.q..s`, doc)
	if want := apply("", doc); got != want {
		t.Errorf("invalid tokens changed the result: %s", got)
	}
	if strings.Contains(got, "<script") {
		t.Errorf("injected: %s", got)
	}
}

func TestReaderSettingsWithoutHead(t *testing.T) {
	if got := apply("", `<?xml version="1.0"?><html xmlns="x"><header/></html>`); !strings.HasPrefix(got, `<?xml version="1.0"?><html xmlns="x"><style`) {
		t.Errorf("no head: %s", got)
	}
	if got := apply("", `<p>hi</p>`); !strings.HasPrefix(got, "<style") || !strings.HasSuffix(got, "</style><p>hi</p>") {
		t.Errorf("fragment: %s", got)
	}
}

func TestReaderSettingsKeptAcrossLinks(t *testing.T) {
	doc := `<head></head><a href="c2.xhtml#n">1</a><a class="x" href='c3.xhtml'>2</a><a href="#here">3</a><a href="https://example.com/">4</a>`
	got := apply("tdark.s100.junk", doc)
	want := `<a href="c2.xhtml?rs=tdark#n">1</a><a class="x" href='c3.xhtml?rs=tdark'>2</a><a href="#here">3</a><a href="https://example.com/">4</a>`
	if !strings.HasSuffix(got, want) {
		t.Errorf("links: %s", got)
	}
}
