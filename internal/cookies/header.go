package cookies

import (
	"fmt"
	"os"
	"sort"
	"strings"
)

// Normalize turns whatever was pasted into one Cookie header.
//
// Three shapes are understood, because a browser gives cookies three ways: the header a developer
// tools request shows ("a=b; c=d"), the value of document.cookie (the same, without the name), and
// an exported cookies.txt (tab separated lines). A Netscape export is reduced to the cookies that
// belong to the hosts given, so an export of the whole browser does not send unrelated sites to a
// source.
func Normalize(body []byte, hosts []string) (string, error) {
	raw := strings.TrimSpace(string(body))
	if raw == "" {
		return "", fmt.Errorf("cookies: пусто")
	}

	if looksNetscape(raw) {
		jar, err := Parse([]byte(raw))
		if err != nil {
			return "", err
		}
		return headerFor(jar, hosts...), nil
	}

	line := raw
	if index := strings.Index(line, "\n"); index >= 0 {
		line = line[:index]
	}
	line = strings.TrimSpace(line)
	if cut, ok := cutPrefixFold(line, "cookie:"); ok {
		line = strings.TrimSpace(cut)
	}
	pairs := make([]string, 0, 16)
	for _, part := range strings.Split(line, ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if !strings.Contains(part, "=") {
			continue
		}
		pairs = append(pairs, part)
	}
	if len(pairs) == 0 {
		return "", fmt.Errorf("cookies: в строке нет ни одной пары name=value")
	}
	return strings.Join(pairs, "; "), nil
}

// looksNetscape reports whether the text is an exported cookies.txt instead of a header.
func looksNetscape(raw string) bool {
	if !strings.HasPrefix(raw, "# Netscape") && !strings.Contains(raw, "\t") {
		return false
	}
	for _, line := range strings.Split(raw, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") && !strings.HasPrefix(trimmed, "#HttpOnly_") {
			continue
		}
		if len(strings.Split(trimmed, "\t")) >= 7 {
			return true
		}
	}
	return false
}

func cutPrefixFold(value, prefix string) (string, bool) {
	if len(value) < len(prefix) {
		return value, false
	}
	if strings.EqualFold(value[:len(prefix)], prefix) {
		return value[len(prefix):], true
	}
	return value, false
}

// headerFor collects the cookies of the given hosts into one header, sorted by name so the file is
// stable between updates.
func headerFor(jar Jar, hosts ...string) string {
	pairs := make(map[string]string)
	for _, host := range hosts {
		header := jar.For(host)
		if header == "" {
			continue
		}
		for _, part := range strings.Split(header, "; ") {
			name, value, ok := strings.Cut(part, "=")
			if !ok || strings.TrimSpace(name) == "" {
				continue
			}
			pairs[strings.TrimSpace(name)] = value
		}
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

// SaveHeader normalizes a pasted header and writes it to the source's cookie file. The file holds
// one line, so it can be edited by hand later.
func SaveHeader(path string, body []byte, hosts []string) (string, error) {
	header, err := Normalize(body, hosts)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir(path), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(path, []byte(header+"\n"), 0o600); err != nil {
		return "", fmt.Errorf("cookies: не смог записать %s: %w", path, err)
	}
	return header, nil
}

// LoadHeader reads a source's cookie file. A missing file is no cookies, not an error.
func LoadHeader(path string) string {
	body, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	header, err := Normalize(body, nil)
	if err != nil {
		return ""
	}
	return header
}

// Summary describes a header without printing its values: how many cookies and their names.
func Summary(header string) (int, []string) {
	if strings.TrimSpace(header) == "" {
		return 0, nil
	}
	names := make([]string, 0, 8)
	for _, part := range strings.Split(header, "; ") {
		name, _, ok := strings.Cut(part, "=")
		if ok {
			names = append(names, strings.TrimSpace(name))
		}
	}
	return len(names), names
}

func dir(path string) string {
	if index := strings.LastIndex(path, "/"); index > 0 {
		return path[:index]
	}
	return "."
}
