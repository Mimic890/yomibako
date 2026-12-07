package cookies

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// RawFile is a file that holds a plain Cookie header instead of a browser export.
type RawFile struct {
	Name   string
	Header string
}

// Dir is the cookies folder: any number of files, named however the user likes.
//
// A browser export carries domains, so it is matched to a source by host and one big export works
// for every site at once. A plain header has no domains - that is what "document.cookie" or the
// Cookie value in dev tools looks like - and the caller decides which source it belongs to, usually
// by the file name.
type Dir struct {
	jar   Jar
	raw   []RawFile
	files []string
}

// LoadDir reads every file of the folder. A missing folder is an empty one, not an error.
func LoadDir(path string) Dir {
	dir := Dir{jar: Jar{}}
	entries, err := os.ReadDir(path)
	if err != nil {
		return dir
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if strings.HasPrefix(name, ".") || strings.HasSuffix(name, "~") {
			continue
		}
		body, err := os.ReadFile(filepath.Join(path, name))
		if err != nil {
			continue
		}
		if strings.TrimSpace(string(body)) == "" {
			continue
		}
		if looksNetscape(string(body)) {
			if jar, err := Parse(body); err == nil {
				for domain, header := range jar {
					dir.jar[domain] = mergeHeaders(dir.jar[domain], header)
				}
				dir.files = append(dir.files, name)
				continue
			}
		}
		if header, err := Normalize(body, nil); err == nil {
			dir.raw = append(dir.raw, RawFile{Name: name, Header: header})
			dir.files = append(dir.files, name)
		}
	}
	sort.Strings(dir.files)
	return dir
}

// Files lists the files the folder holds.
func (d Dir) Files() []string { return d.files }

// HostHeader is what the folder gives a set of hosts by domain alone: the cookies of a browser
// export.
func (d Dir) HostHeader(hosts []string) string {
	pairs := make(map[string]string)
	for _, host := range hosts {
		collect(pairs, d.jar.For(host))
	}
	return joinPairs(pairs)
}

// RawFiles are the files without domains, in name order.
func (d Dir) RawFiles() []RawFile { return d.raw }

// Combine folds several headers into one, a later one winning on a name clash.
func Combine(headers ...string) string {
	pairs := make(map[string]string)
	for _, header := range headers {
		collect(pairs, header)
	}
	return joinPairs(pairs)
}

// collect adds the pairs of a header to a set, a later pair replacing an earlier one.
func collect(pairs map[string]string, header string) {
	for _, part := range strings.Split(header, "; ") {
		name, value, ok := strings.Cut(part, "=")
		if !ok || strings.TrimSpace(name) == "" {
			continue
		}
		pairs[strings.TrimSpace(name)] = value
	}
}

// joinPairs builds a stable header out of a set: the same cookies always come out in the same order.
func joinPairs(pairs map[string]string) string {
	if len(pairs) == 0 {
		return ""
	}
	names := make([]string, 0, len(pairs))
	for name := range pairs {
		names = append(names, name)
	}
	sort.Strings(names)
	parts := make([]string, 0, len(names))
	for _, name := range names {
		parts = append(parts, name+"="+pairs[name])
	}
	return strings.Join(parts, "; ")
}

// mergeHeaders folds two headers into one.
func mergeHeaders(left, right string) string {
	pairs := make(map[string]string)
	collect(pairs, left)
	collect(pairs, right)
	return joinPairs(pairs)
}
