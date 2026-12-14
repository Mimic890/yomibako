package xhtml

import (
	"strings"
	"testing"
)

// A chapter body is a block of paragraphs with emphasis and illustrations. The converter used to
// hand back one flat paragraph for every source, because ParseFragment refused the context node.
func TestFromHTMLKeepsParagraphs(t *testing.T) {
	fragment := `<p>Первый абзац.</p><p style="text-align:justify"><em>Мысль</em> внутри.</p>`
	got := FromHTML(fragment, Options{})
	if strings.Count(got, "<p>") != 2 {
		t.Fatalf("paragraphs are lost: %q", got)
	}
	if !strings.Contains(got, "<em>Мысль</em>") {
		t.Fatalf("emphasis is lost: %q", got)
	}
	// The style attribute has no place in a book: the stylesheet decides the look.
	if strings.Contains(got, "text-align") {
		t.Fatalf("attributes are kept: %q", got)
	}
}

// An illustration inside the text stays where the text put it.
func TestFromHTMLKeepsImagesInPlace(t *testing.T) {
	fragment := `<p>До</p><p><img data-src="/api/media/7"></p><p>После</p>`
	got := FromHTML(fragment, Options{ResolveImage: func(src string) string {
		if src != "/api/media/7" {
			t.Fatalf("unexpected src %q", src)
		}
		return "../images/img-7.webp"
	}})
	if !strings.Contains(got, `<img src="../images/img-7.webp"`) {
		t.Fatalf("the illustration was dropped: %q", got)
	}
	if strings.Index(got, "До") > strings.Index(got, "<img") || strings.Index(got, "<img") > strings.Index(got, "После") {
		t.Fatalf("the illustration moved: %q", got)
	}
}

func TestTextReadsParagraphs(t *testing.T) {
	got := Text(`<div><p>Один</p><p>Два</p></div>`)
	if got != "Один\n\nДва" {
		t.Fatalf("text = %q", got)
	}
}
