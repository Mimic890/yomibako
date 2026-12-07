package check

import (
	"context"
	"testing"

	"github.com/Mimic890/yomibako/internal/source"
	"github.com/Mimic890/yomibako/internal/state"
)

// stateTitle is a tracked title with the first volume downloaded.
func stateTitle() state.Title {
	title := state.Title{Source: "fake", Slug: "1--x", Name: "Икс", Kind: "novel"}
	title.SetVolume(state.Volume{Label: "1", Number: 1, Chapters: 1})
	return title
}

type fakeSource struct {
	chapters []source.Chapter
	err      error
}

func (f fakeSource) Name() string      { return "fake" }
func (f fakeSource) Kind() source.Kind { return source.KindNovel }
func (f fakeSource) Search(context.Context, string, int) (source.SearchResult, error) {
	return source.SearchResult{}, nil
}
func (f fakeSource) Title(context.Context, string) (source.Title, error) {
	return source.Title{Title: "Икс"}, nil
}
func (f fakeSource) Chapters(context.Context, string) ([]source.Chapter, error) {
	return f.chapters, f.err
}
func (f fakeSource) FetchImage(context.Context, string) (source.Image, error) {
	return source.Image{}, nil
}

func chapters(labels ...string) []source.Chapter {
	out := make([]source.Chapter, 0, len(labels))
	for _, label := range labels {
		out = append(out, source.Chapter{Volume: label, Number: label, Index: float64(len(out) + 1)})
	}
	return out
}

func TestCheckFindsNewVolumes(t *testing.T) {
	src := fakeSource{chapters: chapters("1", "2", "3")}
	title := stateTitle()

	report := Check(context.Background(), src, title)
	if report.Err != nil {
		t.Fatalf("Check: %v", report.Err)
	}
	if len(report.New) != 2 || report.New[0].Label != "2" {
		t.Fatalf("new volumes = %+v", report.New)
	}
	if !report.HasNews() {
		t.Fatal("HasNews is false with new volumes")
	}
}

func TestCheckFindsGrownVolume(t *testing.T) {
	src := fakeSource{chapters: chapters("1", "1", "1")}
	title := stateTitle()

	report := Check(context.Background(), src, title)
	if len(report.Updated) != 1 {
		t.Fatalf("updated = %+v", report.Updated)
	}
	if report.Updated[0].Have != 1 || report.Updated[0].Site != 3 {
		t.Fatalf("update details = %+v", report.Updated[0])
	}
}

func TestCheckNothingNew(t *testing.T) {
	src := fakeSource{chapters: chapters("1")}
	title := stateTitle()

	report := Check(context.Background(), src, title)
	if report.HasNews() {
		t.Fatalf("unexpected news: %+v", report)
	}
	if report.Summary() != "нового нет" {
		t.Fatalf("summary = %q", report.Summary())
	}
}
