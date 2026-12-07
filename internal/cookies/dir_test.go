package cookies

import (
	"os"
	"path/filepath"
	"testing"
)

func writeFile(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// The folder is read whole: the file names do not decide whether a file is read.
func TestLoadDirAnyFileName(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "com-x.txt", "remixsid=abc; cf_clearance=xyz")
	writeFile(t, dir, "какие-то-куки", "a=1")

	found := LoadDir(dir)
	if len(found.Files()) != 2 {
		t.Fatalf("files = %v", found.Files())
	}
	if len(found.RawFiles()) != 2 {
		t.Fatalf("raw files = %+v", found.RawFiles())
	}
	if got := found.RawFiles()[0].Header; got == "" {
		t.Fatalf("header of %q is empty", found.RawFiles()[0].Name)
	}
}

// A browser export is matched by host, so one big export serves every source.
func TestLoadDirNetscapePerHost(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "export.txt", "# Netscape HTTP Cookie File\n"+
		".mangalib.me\tTRUE\t/\tTRUE\t0\tmangalib_session\t1\n"+
		".youtube.com\tTRUE\t/\tTRUE\t0\tyt\t2\n")

	found := LoadDir(dir)
	if got := found.HostHeader([]string{"mangalib.me", "api.cdnlibs.org"}); got != "mangalib_session=1" {
		t.Fatalf("header = %q", got)
	}
	if got := found.HostHeader([]string{"com-x.life"}); got != "" {
		t.Fatalf("unrelated host got cookies: %q", got)
	}
	if len(found.RawFiles()) != 0 {
		t.Fatalf("an export was taken for a plain header: %+v", found.RawFiles())
	}
}

func TestCombineLaterWins(t *testing.T) {
	if got := Combine("a=1; b=2", "b=3"); got != "a=1; b=3" {
		t.Fatalf("Combine = %q", got)
	}
	if got := Combine(); got != "" {
		t.Fatalf("Combine of nothing = %q", got)
	}
}

func TestLoadDirMissingIsEmpty(t *testing.T) {
	found := LoadDir(filepath.Join(t.TempDir(), "нет-такой"))
	if len(found.Files()) != 0 {
		t.Fatalf("files = %v", found.Files())
	}
	if got := found.HostHeader([]string{"com-x.life"}); got != "" {
		t.Fatalf("header = %q", got)
	}
}

func TestLoadDirSkipsEmptyAndTemporary(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "empty.txt", "   \n")
	writeFile(t, dir, ".swp", "junk")
	writeFile(t, dir, "real.txt", "a=1")

	found := LoadDir(dir)
	if len(found.Files()) != 1 || found.Files()[0] != "real.txt" {
		t.Fatalf("files = %v", found.Files())
	}
}
