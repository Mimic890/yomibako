package pipeline

import (
	"path/filepath"
	"testing"

	"github.com/Mimic890/yomibako/internal/build"
	"github.com/Mimic890/yomibako/internal/source"
)

func TestTargetPathLayouts(t *testing.T) {
	out := t.TempDir()
	opts := Options{Title: source.Title{Title: "Икс"}, OutDir: out}
	volume := build.Volume{Label: "1", Number: 1, Display: "Глава 3"}

	cases := map[string]string{
		build.LayoutVolumes:        "Икс/Том 01.epub",
		build.LayoutVolumeFolder:   "Икс/Том 01/Том 01.epub",
		build.LayoutChapters:       "Икс/Глава 3.epub",
		build.LayoutVolumeChapters: "Икс/Том 01/Глава 3.epub",
		build.LayoutSingle:         "Икс/Икс.epub",
	}
	for layout, want := range cases {
		opts.Layout = layout
		got, err := targetPath(opts, Unit{Volume: volume}, "epub")
		if err != nil {
			t.Fatalf("%s: %v", layout, err)
		}
		rel, err := filepath.Rel(out, got)
		if err != nil {
			t.Fatal(err)
		}
		if rel != filepath.FromSlash(want) {
			t.Fatalf("%s: path = %q, want %q", layout, rel, want)
		}
	}
}

// A chapter file remembers which volume it belongs to, so the state can count chapters per volume.
func TestExpandKeepsParentVolume(t *testing.T) {
	opts := Options{
		Title:   source.Title{Title: "Икс"},
		Layout:  build.LayoutVolumeChapters,
		Volumes: testVolumes(),
	}
	units := Expand(opts)
	if len(units) != 3 {
		t.Fatalf("units = %d", len(units))
	}
	if units[0].Parent != "1" || units[2].Parent != "2" {
		t.Fatalf("parent volumes = %q, %q", units[0].Parent, units[2].Parent)
	}
	for _, unit := range units {
		if unit.Display == "" {
			t.Fatalf("unit %q has no name", unit.Label)
		}
	}
}
