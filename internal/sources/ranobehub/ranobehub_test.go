package ranobehub

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// page is what a title page renders for a short slug: the card, and the chapter list with the book
// id in it. A nearby block of other books must not win the lookup.
const page = `<html><body>
<h1 class="book-title-long book-title-cyrillic">Реинкарнация Безработного (ЛН)</h1>
<script>self.__next_f.push([1,"3d:{\"bookId\":1222,\"volume\":1,\"number\":1}"])</script>
<script>self.__next_f.push([1,"3d:{\"bookId\":1246,\"volume\":1,\"number\":1}"])</script>
<script>self.__next_f.push([1,"3d:{\"bookId\":1246,\"volume\":2,\"number\":18.1}"])</script>
</body></html>`

// The site answers a short slug ("mushoku-tensei-ln") while the API only knows the numeric id, and
// bonus chapters are numbered 18.1: neither may stop the title from being read.
func TestShortSlugAndFractionalChapters(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/ranobe/"):
			_, _ = w.Write([]byte(page))
		case r.URL.Path == "/api/books/1246/chapters":
			_, _ = w.Write([]byte(`{"items":[
				{"id":1,"volume":2,"number":0.5,"title":"Вступительные иллюстрации","changedAt":"2022-08-09T15:26:30.000Z"},
				{"id":2,"volume":2,"number":1,"title":"Начало","changedAt":"2026-12-07T05:13:14.000Z"},
				{"id":3,"volume":2,"number":18.1,"title":"Бонусная глава","changedAt":null}
			],"total":3}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	src := NewWithBase(server.URL)
	src.Client.Interval = 0

	title, err := src.Title(context.Background(), server.URL+"/ranobe/mushoku-tensei-ln")
	if err != nil {
		t.Fatalf("title: %v", err)
	}
	if title.Slug != "1246-mushoku-tensei-ln" {
		t.Fatalf("slug = %q, want the form with the id that the API needs", title.Slug)
	}
	if title.Title != "Реинкарнация Безработного (ЛН)" {
		t.Fatalf("title = %q", title.Title)
	}

	chapters, err := src.Chapters(context.Background(), title.Slug)
	if err != nil {
		t.Fatalf("chapters: %v", err)
	}
	if len(chapters) != 3 {
		t.Fatalf("chapters = %d, want 3", len(chapters))
	}
	if chapters[2].Index != 18.1 || chapters[2].Number != "18.1" {
		t.Fatalf("bonus chapter = %+v, want number 18.1", chapters[2])
	}
	if chapters[2].DisplayTitle != "Бонусная глава" {
		t.Fatalf("display title = %q", chapters[2].DisplayTitle)
	}
	if chapters[0].Number != "0.5" {
		t.Fatalf("illustration chapter = %q, want 0.5", chapters[0].Number)
	}
	// The change time is what tells a rewritten translation from a chapter nobody touched.
	if want := "2026-12-07T05:13:14Z"; chapters[1].Updated.UTC().Format(time.RFC3339) != want {
		t.Fatalf("chapter updated = %v, want %s", chapters[1].Updated, want)
	}
	if !chapters[2].Updated.IsZero() {
		t.Fatalf("a null changedAt became %v", chapters[2].Updated)
	}
}

func TestCanonicalSlugKeepsTheIdOnce(t *testing.T) {
	cases := []struct {
		id   int
		path string
		want string
	}{
		{1246, "mushoku-tensei-ln", "1246-mushoku-tensei-ln"},
		{1222, "1222-mushoku-tensei-isekai-ittara-honki-dasu-1", "1222-mushoku-tensei-isekai-ittara-honki-dasu-1"},
		{1222, "1222", "1222"},
	}
	for _, item := range cases {
		if got := canonicalSlug(item.id, item.path); got != item.want {
			t.Errorf("canonicalSlug(%d, %q) = %q, want %q", item.id, item.path, got, item.want)
		}
	}
}
