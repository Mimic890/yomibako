package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Mimic890/yomibako/internal/state"
)

// The state is the truth for the new-chapters check, but a volume whose file was moved to the
// server and deleted locally must be downloaded again: "already downloaded" cannot be decided by
// the record alone.
func TestBuiltNeedsTheFileOnDisk(t *testing.T) {
	dir := t.TempDir()
	if _, err := Init(dir); err != nil {
		t.Fatalf("init: %v", err)
	}
	a, err := Open(dir)
	if err != nil {
		t.Fatalf("open: %v", err)
	}

	title := a.State.Upsert(state.Title{Source: "ranobelib", Slug: "1--test", Name: "Тест", Kind: "novel"})
	title.SetVolume(state.Volume{Label: "1", Chapters: 10, File: "Том 01/Том 01.epub"})

	if a.Built(title, "1") {
		t.Fatal("a record without its file counts as built")
	}
	if a.Built(title, "2") {
		t.Fatal("a volume that was never recorded counts as built")
	}

	path := filepath.Join(a.Config.OutPath(), "Тест", "Том 01")
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "Том 01.epub"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !a.Built(title, "1") {
		t.Fatal("a record with its file on disk is not counted as built")
	}
}
