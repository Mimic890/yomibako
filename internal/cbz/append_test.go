package cbz

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Mimic890/yomibako/internal/source"
)

// buildArchive writes a cbz of the given pages and returns its path.
func buildArchive(t *testing.T, pages []source.Image) string {
	t.Helper()
	var buf bytes.Buffer
	if err := Write(&buf, pages, Meta{Series: "Тайтл", Number: 5, Volume: 5, Language: "ru", Manga: true}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "Том 05.cbz")
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func page(name string) source.Image {
	return source.Image{FileName: name, MediaType: "image/jpeg", Bytes: []byte{0xff, 0xd8, 0xff, 'p', 'g'}}
}

// Appending must keep every page already in the file byte for byte and continue the numbering: a
// page appended at the front or renumbered would silently corrupt the volume.
func TestAppendKeepsPagesAndContinuesNumbering(t *testing.T) {
	path := buildArchive(t, []source.Image{page("a.jpg"), page("b.jpg")})
	before := readArchiveFile(t, path)

	total, err := Append(path, []source.Image{page("c.jpg")}, Meta{Series: "Тайтл", Number: 5})
	if err != nil {
		t.Fatal(err)
	}
	if total != 3 {
		t.Fatalf("total pages = %d, want 3", total)
	}

	after := readArchiveFile(t, path)
	if after["001.jpg"] != before["001.jpg"] || after["002.jpg"] != before["002.jpg"] {
		t.Fatal("pages that were already in the file changed")
	}
	if _, ok := after["003.jpg"]; !ok {
		t.Fatalf("new page is not numbered 003: %v", names(after))
	}
	if !strings.Contains(after["ComicInfo.xml"], "<PageCount>3</PageCount>") {
		t.Fatalf("ComicInfo still says the old page count:\n%s", after["ComicInfo.xml"])
	}
}

// A merge that cannot work must leave the file exactly as it was.
func TestAppendRejectsFileWithoutPages(t *testing.T) {
	path := filepath.Join(t.TempDir(), "Том 05.cbz")
	var buf bytes.Buffer
	writer := zip.NewWriter(&buf)
	entry, err := writer.Create("ComicInfo.xml")
	if err != nil {
		t.Fatal(err)
	}
	entry.Write([]byte("<ComicInfo></ComicInfo>"))
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := Append(path, []source.Image{page("c.jpg")}, Meta{}); err == nil {
		t.Fatal("appending to a file without pages was accepted")
	}
	if _, statErr := os.Stat(path + ".tmp"); !os.IsNotExist(statErr) {
		t.Fatal("a temporary file was left behind")
	}
	if got := readArchiveFile(t, path); len(got) != 1 {
		t.Fatalf("file was changed: %v", names(got))
	}
}

func readArchiveFile(t *testing.T, path string) map[string]string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return readArchive(t, data)
}

func names(files map[string]string) []string {
	out := make([]string, 0, len(files))
	for name := range files {
		out = append(out, name)
	}
	return out
}
