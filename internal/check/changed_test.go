package check

import (
	"strings"
	"testing"
	"time"

	"github.com/Mimic890/yomibako/internal/build"
	"github.com/Mimic890/yomibako/internal/source"
	"github.com/Mimic890/yomibako/internal/state"
)

// recordedTitle is a title whose only volume holds the chapters given, with their change times.
func recordedTitle(chapters []source.Chapter) state.Title {
	title := state.Title{Source: "fake", Slug: "1--x", Name: "Икс", Kind: "novel", Layout: build.LayoutVolumes}
	title.SetVolume(state.Volume{
		Label:    "1",
		Number:   1,
		Chapters: len(chapters),
		IDs:      build.ChapterKeys(chapters),
		Dates:    build.ChapterDates(chapters),
	})
	return title
}

func chapterAt(ref string, index float64, at time.Time) source.Chapter {
	return source.Chapter{Volume: "1", Number: ref, Index: index, Ref: ref, Updated: at}
}

// The site re-released the translation of a chapter the file already holds: the count says nothing
// new, and that is exactly why the check has to look at the change time.
func TestCheckFindsRewrittenChapter(t *testing.T) {
	was := time.Date(2022, 8, 9, 0, 0, 0, 0, time.UTC)
	now := time.Date(2026, 12, 7, 5, 13, 0, 0, time.UTC)
	title := recordedTitle([]source.Chapter{
		chapterAt("1", 1, was),
		chapterAt("2", 2, was),
	})
	site := fakeSource{chapters: []source.Chapter{
		chapterAt("1", 1, was),
		chapterAt("2", 2, now),
	}}

	report := Check(t.Context(), site, title)
	if report.Err != nil {
		t.Fatalf("Check: %v", report.Err)
	}
	if len(report.Updated) != 1 || len(report.Updated[0].Changed) != 1 {
		t.Fatalf("updated = %+v, want one volume with one rewritten chapter", report.Updated)
	}
	if report.Updated[0].Missing != 0 {
		t.Fatalf("nothing is missing, but missing = %d", report.Updated[0].Missing)
	}
	if !report.HasNews() {
		t.Fatal("a rewritten chapter is news and HasNews must say so")
	}
	if summary := report.Summary(); !strings.Contains(summary, "обновился перевод") {
		t.Fatalf("summary = %q", summary)
	}
}

// A file recorded before the dates were stored cannot be compared: rebuilding it once is the fix,
// and until then the check stays quiet instead of calling every chapter outdated.
func TestCheckWithoutDatesIsQuiet(t *testing.T) {
	at := time.Date(2026, 12, 7, 5, 13, 0, 0, time.UTC)
	title := state.Title{Source: "fake", Slug: "1--x", Name: "Икс", Kind: "novel", Layout: build.LayoutVolumes}
	title.SetVolume(state.Volume{Label: "1", Number: 1, Chapters: 1, IDs: []string{"1|1"}})

	report := Check(t.Context(), fakeSource{chapters: []source.Chapter{chapterAt("1", 1, at)}}, title)
	if report.Err != nil {
		t.Fatalf("Check: %v", report.Err)
	}
	if len(report.Updated) != 0 || report.HasNews() {
		t.Fatalf("an undated record reported news: %+v", report.Updated)
	}
}
