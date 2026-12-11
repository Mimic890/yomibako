package tui

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Mimic890/yomibako/internal/build"
	"github.com/Mimic890/yomibako/internal/pipeline"
	"github.com/Mimic890/yomibako/internal/state"
)

// A volume that grew on the site stays in the pending list, with only the chapters the file does
// not hold: dropping it as "already built" hid the very update the news list was about.
func TestPendingKeepsAGrownVolume(t *testing.T) {
	model := testModel(t)
	model.volumes = volumesFixture()
	model.layout = build.LayoutVolumes
	model.chosen = map[string]bool{"1": true}

	entry := model.app.State.Upsert(state.Title{
		Source: model.src.Name(),
		Slug:   model.title.Slug,
		Name:   model.title.Title,
		Kind:   string(model.src.Kind()),
		Layout: build.LayoutVolumes,
	})
	first := model.volumes[0]
	entry.SetVolume(state.Volume{
		Label:    "1",
		Number:   1,
		Chapters: 3,
		IDs:      build.ChapterKeys(first.Chapters[:3]),
		File:     "Том 01.epub",
	})

	dir := filepath.Join(model.app.Config.OutPath(), pipeline.SafeName(model.title.Title))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	entry.Dir = dir
	if err := os.WriteFile(filepath.Join(dir, "Том 01.epub"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	labels, chapters := model.pending()
	if len(labels) != 1 || labels[0] != "1" {
		t.Fatalf("pending = %v, want the grown volume", labels)
	}
	if chapters != 1 {
		t.Fatalf("chapters = %d, want the one missing chapter", chapters)
	}
}
