package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Mimic890/yomibako/internal/pipeline"
	"github.com/Mimic890/yomibako/internal/state"
)

// deleteFixture builds a project with one title that has a folder on the disk and a record in
// state.json.
func deleteFixture(t *testing.T) (*App, state.Title, string) {
	t.Helper()
	dir := t.TempDir()
	if _, err := Init(dir); err != nil {
		t.Fatal(err)
	}
	a, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	title := state.Title{
		Source:  "ranobelib",
		Slug:    "14841--beginning-after-the-end-novel",
		Name:    "Начало после конца",
		Kind:    "novel",
		Volumes: []state.Volume{{Label: "1", Chapters: 4, File: "Том 01.epub"}},
	}
	a.State.Upsert(title)
	if err := a.Save(); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(a.Config.OutPath(), pipeline.SafeName(title.Name))
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "Том 01.epub"), []byte("epub"), 0o644); err != nil {
		t.Fatal(err)
	}
	return a, title, folder
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func TestDeleteFilesKeepsTheRecord(t *testing.T) {
	a, title, folder := deleteFixture(t)

	result, err := a.Delete(title, DeleteFiles)
	if err != nil {
		t.Fatal(err)
	}
	if !result.FolderGone || result.FolderPath != folder {
		t.Fatalf("result = %+v, want the folder %s gone", result, folder)
	}
	if exists(folder) {
		t.Fatalf("folder %s is still there", folder)
	}
	if a.State.Find(title.Source, title.Slug) == nil {
		t.Fatal("the record is gone, want it kept when only files were deleted")
	}
}

func TestDeleteRecordKeepsTheFiles(t *testing.T) {
	a, title, folder := deleteFixture(t)

	result, err := a.Delete(title, DeleteRecord)
	if err != nil {
		t.Fatal(err)
	}
	if !result.RecordGone || result.FolderGone {
		t.Fatalf("result = %+v, want only the record gone", result)
	}
	if !exists(filepath.Join(folder, "Том 01.epub")) {
		t.Fatal("the file is gone, want it kept when only the record was deleted")
	}
	if a.State.Find(title.Source, title.Slug) != nil {
		t.Fatal("the record is still in the state")
	}
	// The removal has to be on the disk too: a restart reloads state.json.
	reloaded, err := state.Load(a.Config.StatePath())
	if err != nil {
		t.Fatal(err)
	}
	if len(reloaded.Titles) != 0 {
		t.Fatalf("state.json still holds %d titles", len(reloaded.Titles))
	}
}

func TestDeleteBothRemovesFolderAndRecord(t *testing.T) {
	a, title, folder := deleteFixture(t)

	result, err := a.Delete(title, DeleteBoth)
	if err != nil {
		t.Fatal(err)
	}
	if !result.FolderGone || !result.RecordGone {
		t.Fatalf("result = %+v, want both gone", result)
	}
	if exists(folder) || a.State.Find(title.Source, title.Slug) != nil {
		t.Fatal("something survived a delete of both")
	}
}

// A title the user already moved to the server has no folder locally: deleting its files is not an
// error, it just reports that there was nothing to remove.
func TestDeleteFilesWithoutFolderIsNotAnError(t *testing.T) {
	a, title, folder := deleteFixture(t)
	if err := os.RemoveAll(folder); err != nil {
		t.Fatal(err)
	}

	result, err := a.Delete(title, DeleteFiles)
	if err != nil {
		t.Fatal(err)
	}
	if result.FolderGone {
		t.Fatalf("result = %+v, want nothing removed", result)
	}
	if a.State.Find(title.Source, title.Slug) == nil {
		t.Fatal("the record is gone, want it kept")
	}
}

// The folder named in the record wins over output_dir/<name>: that is where the download wrote the
// files.
func TestDeleteUsesTheFolderFromTheRecord(t *testing.T) {
	a, title, _ := deleteFixture(t)
	custom := filepath.Join(a.Config.OutPath(), "своя-папка")
	if err := os.MkdirAll(custom, 0o755); err != nil {
		t.Fatal(err)
	}
	title.Dir = custom

	result, err := a.Delete(title, DeleteFiles)
	if err != nil {
		t.Fatal(err)
	}
	if !result.FolderGone || result.FolderPath != custom || exists(custom) {
		t.Fatalf("result = %+v, want %s removed", result, custom)
	}
}

// Refusing to delete the output folder itself protects the whole library from a record whose dir
// points at the library root.
func TestDeleteRefusesTheOutputFolder(t *testing.T) {
	a, title, _ := deleteFixture(t)
	title.Dir = a.Config.OutPath()
	if _, err := a.Delete(title, DeleteFiles); err == nil {
		t.Fatalf("deleting %s was allowed", title.Dir)
	}
	if !exists(a.Config.OutPath()) {
		t.Fatal("the output folder is gone")
	}
	if err := deletable(filepath.Dir(a.Config.OutPath()), a.Config.OutPath()); err == nil {
		t.Fatal("deleting a parent of the output folder was allowed")
	}
	if err := deletable("", a.Config.OutPath()); err == nil {
		t.Fatal("deleting an empty path was allowed")
	}
}
