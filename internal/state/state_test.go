package state

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSaveAndLoad(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	st := &State{}
	title := st.Upsert(Title{Source: "ranobelib", Slug: "1--x", Name: "Икс", Kind: "novel", Layout: "volumes", Format: "epub"})
	title.SetVolume(Volume{Label: "2", Number: 2, Chapters: 10})
	title.SetVolume(Volume{Label: "1", Number: 1, Chapters: 7})
	if err := st.Save(path); err != nil {
		t.Fatalf("Save: %v", err)
	}

	loaded, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	found := loaded.Find("ranobelib", "1--x")
	if found == nil {
		t.Fatal("title not found after reload")
	}
	if len(found.Volumes) != 2 {
		t.Fatalf("volumes = %d", len(found.Volumes))
	}
	if found.Volumes[0].Label != "1" {
		t.Fatalf("volumes are not in reading order: %+v", found.Volumes)
	}
}

func TestUpsertKeepsVolumes(t *testing.T) {
	st := &State{}
	title := st.Upsert(Title{Source: "comx", Slug: "1--x", Name: "Икс", Kind: "manga"})
	title.SetVolume(Volume{Label: "1", Number: 1, Chapters: 8})

	again := st.Upsert(Title{Source: "comx", Slug: "1--x", Name: "Икс (новое)", Kind: "manga", Layout: "chapters"})
	if again.Name != "Икс (новое)" || again.Layout != "chapters" {
		t.Fatalf("metadata not refreshed: %+v", again)
	}
	if len(again.Volumes) != 1 {
		t.Fatalf("volumes lost: %+v", again.Volumes)
	}
	if len(st.Titles) != 1 {
		t.Fatalf("duplicated title: %d", len(st.Titles))
	}
}

func TestSetVolumeReplacesByLabel(t *testing.T) {
	st := &State{}
	title := st.Upsert(Title{Source: "comx", Slug: "1--x", Name: "Икс"})
	title.SetVolume(Volume{Label: "1", Chapters: 8})
	title.SetVolume(Volume{Label: "1", Chapters: 9})
	if len(title.Volumes) != 1 || title.Volumes[0].Chapters != 9 {
		t.Fatalf("volume not replaced: %+v", title.Volumes)
	}
}

func TestRemove(t *testing.T) {
	st := &State{}
	st.Upsert(Title{Source: "comx", Slug: "1--x", Name: "Икс"})
	if !st.Remove("comx", "1--x") {
		t.Fatal("Remove returned false for a tracked title")
	}
	if len(st.Titles) != 0 {
		t.Fatalf("titles left: %d", len(st.Titles))
	}
}

func TestLoadMissingIsEmpty(t *testing.T) {
	st, err := Load(filepath.Join(t.TempDir(), "nope.json"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(st.Titles) != 0 {
		t.Fatalf("unexpected titles: %d", len(st.Titles))
	}
}

func TestLoadBrokenFileIsAnError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("broken state file was accepted")
	}
}
