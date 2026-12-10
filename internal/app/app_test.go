package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Mimic890/yomibako/internal/build"
	"github.com/Mimic890/yomibako/internal/source"
)

func volume(label string, chapters int) build.Volume {
	list := make([]source.Chapter, chapters)
	return build.Volume{Label: label, Chapters: list}
}

func TestSelectAll(t *testing.T) {
	volumes := []build.Volume{volume("1", 3), volume("2", 4)}
	selected, err := Select(volumes, nil, true)
	if err != nil || len(selected) != 2 {
		t.Fatalf("Select(all) = %v, %v", selected, err)
	}
}

func TestSelectListAndRange(t *testing.T) {
	volumes := []build.Volume{volume("1", 1), volume("2", 1), volume("3", 1), volume("4", 1)}
	selected, err := Select(volumes, []string{"2", "3-4"}, false)
	if err != nil {
		t.Fatalf("Select: %v", err)
	}
	if len(selected) != 3 {
		t.Fatalf("selected = %+v", selected)
	}
	for i, want := range []string{"2", "3", "4"} {
		if selected[i].Label != want {
			t.Fatalf("selected[%d] = %q, want %q", i, selected[i].Label, want)
		}
	}
}

func TestSelectUnknownLabel(t *testing.T) {
	volumes := []build.Volume{volume("1", 1)}
	if _, err := Select(volumes, []string{"9"}, false); err == nil {
		t.Fatal("unknown label was accepted")
	}
}

// Cookies read once at Open went stale in memory: the user fixed the file in another terminal, the
// retry failed in a blink with the old header. Every request now re-reads the folder.
func TestReloadCookiesPicksUpAnEditedFile(t *testing.T) {
	dir := t.TempDir()
	if _, err := Init(dir); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "cookies", "com-x.txt")
	if err := os.WriteFile(path, []byte("cf_clearance=old; session=keep\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	a, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := a.Registry.Applied("comx"); got != "cf_clearance=old; session=keep" {
		t.Fatalf("opened with %q", got)
	}

	if err := os.WriteFile(path, []byte("cf_clearance=fresh; session=keep\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	a.ReloadCookies()
	if got := a.Registry.Applied("comx"); got != "cf_clearance=fresh; session=keep" {
		t.Fatalf("after reload the source carries %q, want the edited file", got)
	}
}
