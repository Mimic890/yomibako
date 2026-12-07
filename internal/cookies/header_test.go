package cookies

import "testing"

func TestNormalizeHeader(t *testing.T) {
	header, err := Normalize([]byte("Cookie: a=1; b=2;"), nil)
	if err != nil {
		t.Fatalf("Normalize: %v", err)
	}
	if header != "a=1; b=2" {
		t.Fatalf("header = %q", header)
	}
}

func TestNormalizeValue(t *testing.T) {
	header, err := Normalize([]byte("remixsid=abc; cf_clearance=xyz"), nil)
	if err != nil {
		t.Fatalf("Normalize: %v", err)
	}
	if header != "remixsid=abc; cf_clearance=xyz" {
		t.Fatalf("header = %q", header)
	}
}

func TestNormalizeDropsJunk(t *testing.T) {
	header, err := Normalize([]byte("a=1; ;garbage;b=2"), nil)
	if err != nil {
		t.Fatalf("Normalize: %v", err)
	}
	if header != "a=1; b=2" {
		t.Fatalf("header = %q", header)
	}
}

func TestNormalizeEmpty(t *testing.T) {
	if _, err := Normalize([]byte("   \n"), nil); err == nil {
		t.Fatal("empty paste was accepted")
	}
}

// An export of the whole browser must not hand unrelated sites to one source.
func TestNormalizeNetscapeKeepsOnlySourceHosts(t *testing.T) {
	body := []byte("# Netscape HTTP Cookie File\n" +
		".ranobelib.me\tTRUE\t/\tTRUE\t0\ta\t1\n" +
		".youtube.com\tTRUE\t/\tTRUE\t0\tb\t2\n")
	header, err := Normalize(body, []string{"ranobelib.me", "api.cdnlibs.org"})
	if err != nil {
		t.Fatalf("Normalize: %v", err)
	}
	if header != "a=1" {
		t.Fatalf("header = %q", header)
	}
}

func TestSummary(t *testing.T) {
	count, names := Summary("a=1; b=2")
	if count != 2 || names[0] != "a" || names[1] != "b" {
		t.Fatalf("summary = %d %v", count, names)
	}
	if count, _ := Summary(""); count != 0 {
		t.Fatalf("empty header counted as %d", count)
	}
}
