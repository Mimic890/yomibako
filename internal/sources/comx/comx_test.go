package comx

import (
	"testing"

	"github.com/Mimic890/yomibako/internal/source"
)

func TestNormalizeSlug(t *testing.T) {
	cases := map[string]string{
		"https://com-x.life/11082-chelovek-benzopila-2-2026.html":          "11082-chelovek-benzopila-2-2026",
		"https://com-x.life/11082-chelovek-benzopila-2-2026.html#chapters": "11082-chelovek-benzopila-2-2026",
		"https://ru.com-x.life/11082-chelovek-benzopila-2-2026.html":       "11082-chelovek-benzopila-2-2026",
		"https://com-x.life/reader/11082/556677":                           "11082",
		"11082-chelovek-benzopila-2-2026":                                  "11082-chelovek-benzopila-2-2026",
	}
	for input, want := range cases {
		if got := normalizeSlug(input); got != want {
			t.Errorf("normalizeSlug(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestExtractData(t *testing.T) {
	page := []byte(`<html><script>window.__DATA__ = {"news_id":11082,"chapters":[{"id":556677,"title":"Глава 1","number":1,"date":"2024-01-01"}],"host":"img.com-x.life","host_ru":"rus.com-x.life","images":[]};window.other=1</script></html>`)

	data, err := extractData(page)
	if err != nil {
		t.Fatalf("extractData: %v", err)
	}
	if data.NewsID != 11082 || len(data.Chapters) != 1 || data.Chapters[0].ID != 556677 {
		t.Fatalf("unexpected data: %+v", data)
	}
	if data.Host != "img.com-x.life" {
		t.Errorf("host = %q", data.Host)
	}
}

func TestIsChallenge(t *testing.T) {
	if !isChallenge([]byte(`<html><script>var s="pow_nonce";</script></html>`)) {
		t.Error("challenge page not recognised")
	}
	if isChallenge([]byte(`<html><script>window.__DATA__ = {"news_id":1}</script></html>`)) {
		t.Error("a real page was taken for a challenge")
	}
}

// The site lists chapters newest first, which used to leave every volume backwards.
func TestSortChapters(t *testing.T) {
	chapters := []source.Chapter{
		{Volume: "2", Number: "11", Index: 11},
		{Volume: "1", Number: "8.5", Index: 8.5},
		{Volume: "1", Number: "8", Index: 8},
		{Volume: "1", Number: "7", Index: 7},
	}
	sortChapters(chapters)

	want := []string{"7", "8", "8.5", "11"}
	for i, number := range want {
		if chapters[i].Number != number {
			t.Fatalf("chapter %d = %q, want %q", i, chapters[i].Number, number)
		}
	}
}
