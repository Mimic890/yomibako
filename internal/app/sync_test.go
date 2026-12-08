package app

import (
	"testing"

	"github.com/Mimic890/yomibako/internal/build"
	"github.com/Mimic890/yomibako/internal/check"
	"github.com/Mimic890/yomibako/internal/state"
)

func TestVolumeLabelFromFile(t *testing.T) {
	cases := map[string]string{
		"/b/Тайтл/Том 03.epub":         "3",
		"/b/Тайтл/Том 03/Том 03.cbz":   "3",
		"/b/Тайтл/Том 12.epub":         "12",
		"/b/Тайтл/том 7.cbz":           "7",
		"/b/Тайтл/Глава 5.epub":        "",
		"/b/Тайтл/Тайтл.epub":          "",
		"/b/Тайтл/Том без номера.epub": "",
	}
	for path, want := range cases {
		if got := volumeLabelFromFile(path); got != want {
			t.Errorf("volumeLabelFromFile(%q) = %q, want %q", path, got, want)
		}
	}
}

func TestSyncTitleClean(t *testing.T) {
	clean := SyncTitle{Recorded: 1, OnDisk: 1}
	if !clean.Clean() {
		t.Fatal("an agreeing title is reported as broken")
	}
	broken := SyncTitle{
		Missing: []state.Volume{{Label: "2"}},
	}
	if broken.Clean() || !broken.HasWork() {
		t.Fatal("a missing file is not reported")
	}
	siteOnly := SyncTitle{
		New: []build.Volume{{Label: "3"}},
	}
	if siteOnly.Clean() {
		t.Fatal("a new volume on the site is ignored")
	}
	if siteOnly.HasWork() {
		t.Fatal("a new volume on the site is not something sync can fix")
	}
	grown := SyncTitle{Title: state.Title{}, Grown: []check.Update{{Label: "1", Have: 5, Site: 8}}}
	if grown.Clean() {
		t.Fatal("a grown volume is ignored")
	}
}
