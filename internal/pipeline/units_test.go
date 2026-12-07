package pipeline

import (
	"testing"

	"github.com/Mimic890/yomibako/internal/build"
	"github.com/Mimic890/yomibako/internal/source"
)

func testVolumes() []build.Volume {
	return []build.Volume{
		{Label: "1", Number: 1, Chapters: []source.Chapter{
			{DisplayTitle: "Том 1 Глава 1"},
			{DisplayTitle: "Том 1 Глава 2"},
		}},
		{Label: "2", Number: 2, Chapters: []source.Chapter{
			{DisplayTitle: "Том 2 Глава 3"},
		}},
	}
}

func TestExpandSingleFile(t *testing.T) {
	opts := Options{Title: source.Title{Title: "Икс"}, Volumes: testVolumes(), Layout: build.LayoutSingle}
	units := Expand(opts)
	if len(units) != 1 {
		t.Fatalf("expected one unit, got %d", len(units))
	}
	if len(units[0].Chapters) != 3 {
		t.Fatalf("expected every chapter in the single file, got %d", len(units[0].Chapters))
	}
}

func TestExpandPerChapter(t *testing.T) {
	opts := Options{Title: source.Title{Title: "Икс"}, Volumes: testVolumes(), Layout: build.LayoutChapters}
	units := Expand(opts)
	if len(units) != 3 {
		t.Fatalf("expected one unit per chapter, got %d", len(units))
	}
	labels := map[string]bool{}
	for _, unit := range units {
		if len(unit.Chapters) != 1 {
			t.Fatalf("unit %q holds %d chapters", unit.Label, len(unit.Chapters))
		}
		labels[unit.Label] = true
	}
	if len(labels) != 3 {
		t.Fatalf("chapter units share a label, they would overwrite each other: %v", labels)
	}
}

func TestExpandPerVolume(t *testing.T) {
	opts := Options{Title: source.Title{Title: "Икс"}, Volumes: testVolumes()}
	units := Expand(opts)
	if len(units) != 2 {
		t.Fatalf("expected one unit per volume, got %d", len(units))
	}
	if got := VolumeDirName(units[0]); got != "Том 01" {
		t.Fatalf("unexpected folder name: %q", got)
	}
}
