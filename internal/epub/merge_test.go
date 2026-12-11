package epub

import (
	"archive/zip"
	"encoding/xml"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeBook builds the sample book into a file and returns its path.
func writeBook(t *testing.T) string {
	t.Helper()
	data, err := Build(sampleBook())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "Том 03.epub")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func openBook(t *testing.T, path string) *zip.Reader {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return readZip(t, data)
}

func hasEntry(reader *zip.Reader, name string) bool {
	for _, file := range reader.File {
		if file.Name == name {
			return true
		}
	}
	return false
}

func entryNames(reader *zip.Reader) []string {
	out := make([]string, 0, len(reader.File))
	for _, file := range reader.File {
		out = append(out, file.Name)
	}
	return out
}

// Merge must add the chapters without touching what is already inside: the old chapters, the cover
// and the metadata are copied byte for byte, and only the package, nav and ncx name the new ones.
func TestMergeAppendsChapters(t *testing.T) {
	path := writeBook(t)
	before := openBook(t, path)
	oldChapter := readFile(t, before, "OEBPS/text/chapter-001.xhtml")
	oldCover := readFile(t, before, "OEBPS/images/cover.jpg")

	total, err := Merge(path, []Chapter{{Title: "Глава 3", HTML: "<p>Третий</p>"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if total != 3 {
		t.Fatalf("total chapters = %d, want 3", total)
	}

	after := openBook(t, path)
	if got := readFile(t, after, "OEBPS/text/chapter-001.xhtml"); got != oldChapter {
		t.Fatal("a chapter that was already in the book changed")
	}
	if got := readFile(t, after, "OEBPS/images/cover.jpg"); got != oldCover {
		t.Fatal("the cover changed")
	}
	if !hasEntry(after, "OEBPS/text/chapter-003.xhtml") {
		t.Fatalf("new chapter is missing: %v", entryNames(after))
	}

	opf := readFile(t, after, "OEBPS/content.opf")
	for _, want := range []string{
		`<dc:title>Повелитель тайн</dc:title>`,
		`<meta name="calibre:series_index" content="3"/>`,
		`id="chapter-3" href="text/chapter-003.xhtml"`,
	} {
		if !strings.Contains(opf, want) {
			t.Errorf("OPF does not contain %q", want)
		}
	}
	if strings.Index(opf, `idref="chapter-2"`) > strings.Index(opf, `idref="chapter-3"`) {
		t.Error("spine puts the new chapter before an older one")
	}

	nav := readFile(t, after, "OEBPS/nav.xhtml")
	first := strings.Index(nav, "Глава 1")
	second := strings.Index(nav, "Глава 2")
	third := strings.Index(nav, "Глава 3")
	if first < 0 || second < 0 || third < 0 || !(first < second && second < third) {
		t.Fatalf("nav does not list the chapters in order:\n%s", nav)
	}
	if count := strings.Count(readFile(t, after, "OEBPS/toc.ncx"), "<navPoint"); count != 3 {
		t.Fatalf("toc has %d nav points, want 3", count)
	}
	if after.File[0].Name != "mimetype" || after.File[0].Method != zip.Store {
		t.Fatalf("mimetype is not the first stored entry: %v", entryNames(after))
	}
	assertWellFormed(t, after)
}

// An image name that already exists inside the book is renamed, and the chapter HTML is rewritten
// to point at the new file: two chapters called 001.jpg would otherwise collide.
func TestMergeRenamesCollidingImages(t *testing.T) {
	book := sampleBook()
	book.Images = []Image{{FileName: "001.jpg", MediaType: "image/jpeg", Bytes: []byte{0xff, 0xd8, 0xff, 0x11}}}
	data, err := Build(book)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "Том 03.epub")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}

	chapters := []Chapter{{Title: "Глава 3", HTML: `<p><img src="../images/001.jpg"/></p>`}}
	images := []Image{{FileName: "001.jpg", MediaType: "image/jpeg", Bytes: []byte{0xff, 0xd8, 0xff, 0x99}}}

	if _, err := Merge(path, chapters, images); err != nil {
		t.Fatal(err)
	}
	merged := openBook(t, path)
	chapter := readFile(t, merged, "OEBPS/text/chapter-003.xhtml")
	if strings.Contains(chapter, `src="../images/001.jpg"`) {
		t.Fatalf("the new chapter still points at the old image:\n%s", chapter)
	}
	if !strings.Contains(chapter, `src="../images/001-2.jpg"`) {
		t.Fatalf("the renamed image is not referenced:\n%s", chapter)
	}
	if !hasEntry(merged, "OEBPS/images/001-2.jpg") {
		t.Fatalf("the image was not written: %v", entryNames(merged))
	}
	if got := readFile(t, merged, "OEBPS/images/001.jpg"); got != string([]byte{0xff, 0xd8, 0xff, 0x11}) {
		t.Fatal("the image of the old chapter changed")
	}
}

// A second merge has to keep working on a file that was already merged once.
func TestMergeTwiceKeepsOrder(t *testing.T) {
	path := writeBook(t)
	if _, err := Merge(path, []Chapter{{Title: "Глава 3", HTML: "<p>3</p>"}}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := Merge(path, []Chapter{{Title: "Глава 4", HTML: "<p>4</p>"}}, nil); err != nil {
		t.Fatal(err)
	}
	book := openBook(t, path)
	spine := readFile(t, book, "OEBPS/content.opf")
	positions := []int{
		strings.Index(spine, `idref="chapter-1"`),
		strings.Index(spine, `idref="chapter-2"`),
		strings.Index(spine, `idref="chapter-3"`),
		strings.Index(spine, `idref="chapter-4"`),
	}
	for i := 1; i < len(positions); i++ {
		if positions[i-1] < 0 || positions[i] < 0 || positions[i-1] > positions[i] {
			t.Fatalf("spine order is wrong after two merges: %v", positions)
		}
	}
}

func assertWellFormed(t *testing.T, reader *zip.Reader) {
	t.Helper()
	for _, file := range reader.File {
		if !strings.HasSuffix(file.Name, ".xml") && !strings.HasSuffix(file.Name, ".opf") &&
			!strings.HasSuffix(file.Name, ".xhtml") && !strings.HasSuffix(file.Name, ".ncx") {
			continue
		}
		content := readFile(t, reader, file.Name)
		decoder := xml.NewDecoder(strings.NewReader(content))
		for {
			if _, err := decoder.Token(); err != nil {
				if err == io.EOF {
					break
				}
				t.Fatalf("%s is not well-formed XML: %v", file.Name, err)
			}
		}
	}
}
