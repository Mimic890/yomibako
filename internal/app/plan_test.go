package app

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/Mimic890/yomibako/internal/build"
	"github.com/Mimic890/yomibako/internal/check"
	"github.com/Mimic890/yomibako/internal/source"
	"github.com/Mimic890/yomibako/internal/state"
)

// chapters builds a list of site chapters numbered from first, with a stable reference each.
func chapters(first, last int) []source.Chapter {
	out := make([]source.Chapter, 0, last-first+1)
	for number := first; number <= last; number++ {
		out = append(out, source.Chapter{
			Index:        float64(number),
			Number:       fmt.Sprint(number),
			DisplayTitle: fmt.Sprintf("Глава %d", number),
			Ref:          fmt.Sprint(number),
		})
	}
	return out
}

func volumeOf(label string, list []source.Chapter) build.Volume {
	return build.Volume{Label: label, Chapters: list}
}

// recordedTitle is a state title whose volume is already on disk.
func recordedTitle(t *testing.T, a *App, layout string, have []source.Chapter) (*state.Title, string) {
	t.Helper()
	title := a.State.Upsert(state.Title{
		Source: "ranobelib", Slug: "1--test", Name: "Тест", Kind: "novel", Layout: layout,
	})
	title.Dir = filepath.Join(a.Config.OutPath(), "Тест")
	if err := os.MkdirAll(title.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	name := "Том 05.epub"
	if layout == build.LayoutVolumeFolder {
		if err := os.MkdirAll(filepath.Join(title.Dir, "Том 05"), 0o755); err != nil {
			t.Fatal(err)
		}
		title.Dir = filepath.Join(title.Dir, "Том 05")
	}
	path := filepath.Join(title.Dir, name)
	if err := os.WriteFile(path, []byte("book"), 0o644); err != nil {
		t.Fatal(err)
	}
	title.SetVolume(state.Volume{
		Label: "5", Number: 5, Chapters: len(have), IDs: build.ChapterKeys(have),
		File: name,
	})
	return title, path
}

func openTestApp(t *testing.T) *App {
	t.Helper()
	dir := t.TempDir()
	if _, err := Init(dir); err != nil {
		t.Fatalf("init: %v", err)
	}
	a, err := Open(dir)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	return a
}

// A volume that grew on the site is appended to, not skipped: the plan has to carry only the
// chapters the file does not hold yet.
func TestPlanAppendsOnlyMissingChapters(t *testing.T) {
	a := openTestApp(t)
	title, path := recordedTitle(t, a, build.LayoutVolumes, chapters(1, 10))
	volume := volumeOf("5", chapters(1, 12))
	planTitle := *title
	planTitle.Layout = build.LayoutVolumes

	units := a.plan(&planTitle, source.Title{Title: "Тест"}, []build.Volume{volume}, build.LayoutVolumes, UpdateAppend)
	if len(units) != 1 {
		t.Fatalf("units = %d, want 1", len(units))
	}
	if !units[0].Merge {
		t.Fatal("a grown volume is not planned as a merge")
	}
	if len(units[0].Volume.Chapters) != 2 {
		t.Fatalf("chapters to fetch = %d, want 2", len(units[0].Volume.Chapters))
	}
	if units[0].Path != path {
		t.Fatalf("path = %q, want %q", units[0].Path, path)
	}
}

func TestPlanRebuildDownloadsTheWholeVolume(t *testing.T) {
	a := openTestApp(t)
	title, _ := recordedTitle(t, a, build.LayoutVolumes, chapters(1, 10))
	volume := volumeOf("5", chapters(1, 12))
	planTitle := *title
	planTitle.Layout = build.LayoutVolumes

	units := a.plan(&planTitle, source.Title{Title: "Тест"}, []build.Volume{volume}, build.LayoutVolumes, UpdateRebuild)
	if len(units) != 1 || units[0].Merge {
		t.Fatalf("rebuild plan = %+v", units)
	}
	if len(units[0].Volume.Chapters) != 12 {
		t.Fatalf("chapters to fetch = %d, want 12", len(units[0].Volume.Chapters))
	}
}

// A record written by an older version only counts chapters, so a file like that is rebuilt even
// in append mode: guessing what is inside could drop or double a chapter.
func TestPlanRebuildsALegacyRecord(t *testing.T) {
	a := openTestApp(t)
	title, _ := recordedTitle(t, a, build.LayoutVolumes, nil)
	title.SetVolume(state.Volume{Label: "5", Number: 5, Chapters: 10, File: "Том 05.epub"})
	volume := volumeOf("5", chapters(1, 12))
	planTitle := *title
	planTitle.Layout = build.LayoutVolumes

	units := a.plan(&planTitle, source.Title{Title: "Тест"}, []build.Volume{volume}, build.LayoutVolumes, UpdateAppend)
	if len(units) != 1 || units[0].Merge {
		t.Fatalf("a legacy record was planned as %+v", units)
	}
}

func TestPlanSkipsACompleteVolume(t *testing.T) {
	a := openTestApp(t)
	title, _ := recordedTitle(t, a, build.LayoutVolumes, chapters(1, 12))
	volume := volumeOf("5", chapters(1, 12))
	planTitle := *title
	planTitle.Layout = build.LayoutVolumes

	if units := a.plan(&planTitle, source.Title{Title: "Тест"}, []build.Volume{volume}, build.LayoutVolumes, UpdateAppend); len(units) != 0 {
		t.Fatalf("a complete volume was planned again: %+v", units)
	}
}

// A whole title in one file is the same problem: the single record holds every chapter, and only
// the new ones are fetched.
func TestPlanSingleAppendsNewChapters(t *testing.T) {
	a := openTestApp(t)
	title := a.State.Upsert(state.Title{Source: "ranobelib", Slug: "1--test", Name: "Тест", Kind: "novel", Layout: build.LayoutSingle})
	title.Dir = filepath.Join(a.Config.OutPath(), "Тест")
	if err := os.MkdirAll(title.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(title.Dir, "Тест.epub"), []byte("book"), 0o644); err != nil {
		t.Fatal(err)
	}
	title.SetVolume(state.Volume{Label: "single", Chapters: 10, IDs: build.ChapterKeys(chapters(1, 10)), File: "Тест.epub"})

	volumes := []build.Volume{volumeOf("1", chapters(1, 6)), volumeOf("2", chapters(7, 12))}
	planTitle := *title
	planTitle.Layout = build.LayoutSingle

	units := a.plan(&planTitle, source.Title{Title: "Тест"}, volumes, build.LayoutSingle, UpdateAppend)
	if len(units) != 1 || !units[0].Merge {
		t.Fatalf("single-file plan = %+v", units)
	}
	if len(units[0].Volume.Chapters) != 2 {
		t.Fatalf("chapters to fetch = %d, want 2", len(units[0].Volume.Chapters))
	}
}

// Chapter layouts need no merge: a chapter that is missing is simply a file that is not there.
func TestPlanChapterLayoutBuildsMissingFiles(t *testing.T) {
	a := openTestApp(t)
	title := a.State.Upsert(state.Title{Source: "ranobelib", Slug: "1--test", Name: "Тест", Kind: "novel", Layout: build.LayoutChapters})
	title.Dir = filepath.Join(a.Config.OutPath(), "Тест")
	if err := os.MkdirAll(title.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	first := chapters(1, 1)[0]
	if err := os.WriteFile(filepath.Join(title.Dir, first.DisplayTitle+".epub"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	title.SetVolume(state.Volume{Label: first.DisplayTitle, Chapters: 1, IDs: build.ChapterKeys([]source.Chapter{first}), File: first.DisplayTitle + ".epub"})

	planTitle := *title
	planTitle.Layout = build.LayoutChapters
	volume := volumeOf("5", chapters(1, 2))
	units := a.plan(&planTitle, source.Title{Title: "Тест"}, []build.Volume{volume}, build.LayoutChapters, UpdateAppend)
	if len(units) != 1 {
		t.Fatalf("units = %d, want the one missing chapter", len(units))
	}
	if units[0].Merge {
		t.Fatal("a chapter file must never be merged")
	}
	if units[0].Volume.Chapters[0].DisplayTitle != chapters(1, 2)[1].DisplayTitle {
		t.Fatal("the wrong chapter was planned")
	}
}

func TestMissingChaptersOfAVolume(t *testing.T) {
	st := &state.State{}
	title := st.Upsert(state.Title{Source: "x", Slug: "y", Name: "Тест", Layout: build.LayoutVolumes})
	title.SetVolume(state.Volume{Label: "5", Chapters: 10, IDs: build.ChapterKeys(chapters(1, 10))})
	volume := volumeOf("5", chapters(1, 12))
	if got := len(check.Missing(*title, volume)); got != 2 {
		t.Fatalf("missing = %d, want 2", got)
	}
}
