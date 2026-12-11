package pipeline

import (
	"archive/zip"
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/Mimic890/yomibako/internal/build"
	"github.com/Mimic890/yomibako/internal/source"
)

// fakeNovel answers with a paragraph per chapter and remembers what was asked for, so a test can
// tell a merge (one chapter fetched) from a rebuild (every chapter fetched).
type fakeNovel struct {
	fetched []string
}

func (f *fakeNovel) Name() string      { return "fake" }
func (f *fakeNovel) Kind() source.Kind { return source.KindNovel }
func (f *fakeNovel) Search(context.Context, string, int) (source.SearchResult, error) {
	return source.SearchResult{}, nil
}
func (f *fakeNovel) Title(context.Context, string) (source.Title, error) {
	return source.Title{Title: "Тест"}, nil
}
func (f *fakeNovel) Chapters(context.Context, string) ([]source.Chapter, error) { return nil, nil }
func (f *fakeNovel) FetchImage(context.Context, string) (source.Image, error) {
	return source.Image{}, errors.New("нет картинок")
}
func (f *fakeNovel) VolumeCovers(context.Context, string) (map[string]string, error) { return nil, nil }
func (f *fakeNovel) Chapter(_ context.Context, _ string, chapter source.Chapter) (source.ChapterContent, error) {
	f.fetched = append(f.fetched, chapter.Ref)
	return source.ChapterContent{Title: chapter.DisplayTitle, HTML: "<p>" + chapter.Ref + "</p>"}, nil
}

func chapter(number int) source.Chapter {
	return source.Chapter{
		Index:        float64(number),
		Ref:          string(rune('a' + number)),
		DisplayTitle: "Глава " + string(rune('a'+number)),
	}
}

func chapterVolume(list ...source.Chapter) build.Volume {
	return build.Volume{Label: "1", Number: 1, Chapters: list}
}

// countChapters reads an EPUB from disk and says how many chapter documents it holds.
func countChapters(t *testing.T, path string) int {
	t.Helper()
	reader, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	count, listed := 0, -1
	for _, file := range reader.File {
		switch {
		case strings.HasPrefix(file.Name, "OEBPS/text/chapter-"):
			count++
		case file.Name == "OEBPS/nav.xhtml":
			handle, err := file.Open()
			if err != nil {
				t.Fatal(err)
			}
			body, _ := io.ReadAll(handle)
			handle.Close()
			listed = strings.Count(string(body), "<li>")
		}
	}
	if listed != count {
		t.Fatalf("nav lists %d chapters, %d documents", listed, count)
	}
	return count
}

// A merge fetches only the chapters that are missing and leaves the file a valid three-chapter
// book, instead of rebuilding it from scratch or refusing the volume as already downloaded.
func TestRunMergesANewChapter(t *testing.T) {
	fake := &fakeNovel{}
	opts := Options{
		Source:  fake,
		Title:   source.Title{Title: "Тест"},
		OutDir:  t.TempDir(),
		Layout:  build.LayoutVolumes,
		Format:  build.FormatEPUB,
		Volumes: []build.Volume{chapterVolume(chapter(1), chapter(2))},
		Items:   []Unit{{Volume: chapterVolume(chapter(1), chapter(2))}},
	}
	results, err := Run(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].Added != 2 {
		t.Fatalf("first build = %+v", results)
	}
	path := results[0].Path
	if got := countChapters(t, path); got != 2 {
		t.Fatalf("chapters in the file = %d, want 2", got)
	}

	fake.fetched = nil
	opts.Volumes = []build.Volume{chapterVolume(chapter(1), chapter(2), chapter(3))}
	opts.Items = []Unit{{Volume: chapterVolume(chapter(3)), Path: path, Merge: true}}
	results, err = Run(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(fake.fetched) != 1 || fake.fetched[0] != chapter(3).Ref {
		t.Fatalf("a merge fetched %v, want only the new chapter", fake.fetched)
	}
	if !results[0].Merged || results[0].Added != 1 {
		t.Fatalf("merge result = %+v", results[0])
	}
	if got := countChapters(t, path); got != 3 {
		t.Fatalf("chapters in the file = %d, want 3", got)
	}
	if _, err := os.Stat(path + ".tmp"); !os.IsNotExist(err) {
		t.Fatal("a temporary file was left behind")
	}
}
