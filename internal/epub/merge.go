package epub

import (
	"archive/zip"
	"fmt"
	"html"
	"io"
	"os"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

var (
	rootfileRe  = regexp.MustCompile(`full-path="([^"]+)"`)
	itemRe      = regexp.MustCompile(`<item\s+([^>]*?)/>`)
	attributeRe = regexp.MustCompile(`([\w:-]+)="([^"]*)"`)
	chapterIDRe = regexp.MustCompile(`^chapter-(\d+)$`)
	imageIDRe   = regexp.MustCompile(`^image-(\d+)$`)
	titleTagRe  = regexp.MustCompile(`(?s)<title>(.*?)</title>`)
	dcTitleRe   = regexp.MustCompile(`(?s)<dc:title>(.*?)</dc:title>`)
	dcIDRe      = regexp.MustCompile(`(?s)<dc:identifier[^>]*>(.*?)</dc:identifier>`)
	modifiedRe  = regexp.MustCompile(`<meta property="dcterms:modified">[^<]*</meta>`)
)

type manifestItem struct {
	id, href, media, properties string
}

// Merge adds chapters and their images to an existing EPUB and returns the total chapter count.
//
// Everything already in the archive is copied without being rewritten or decompressed: the old
// chapters, the cover, the metadata and the front matter stay exactly as they were. Only the
// package document, the table of contents and the navigation page are regenerated, because those
// are the three files that name the chapters.
//
// The new archive is written next to the old one and only then renamed over it: an interrupted run
// leaves the book exactly as it was.
func Merge(file string, chapters []Chapter, images []Image) (int, error) {
	if len(chapters) == 0 {
		return 0, fmt.Errorf("epub: нечего добавлять")
	}
	reader, err := zip.OpenReader(file)
	if err != nil {
		return 0, fmt.Errorf("epub: %s: %w", path.Base(file), err)
	}
	defer reader.Close()

	container, ok := entryBytes(reader.File, "META-INF/container.xml")
	if !ok {
		return 0, fmt.Errorf("epub: %s: нет META-INF/container.xml", path.Base(file))
	}
	match := rootfileRe.FindSubmatch(container)
	if match == nil {
		return 0, fmt.Errorf("epub: %s: не разобрать container.xml", path.Base(file))
	}
	opfPath := string(match[1])
	opfBytes, ok := entryBytes(reader.File, opfPath)
	if !ok {
		return 0, fmt.Errorf("epub: %s: нет %s", path.Base(file), opfPath)
	}
	opf := string(opfBytes)
	rootDir := path.Dir(opfPath)

	items := parseItems(opf)
	existing := chaptersIn(items)
	if len(existing) == 0 {
		return 0, fmt.Errorf("epub: %s: в файле нет глав этого вида, пересобери том целиком", path.Base(file))
	}
	maxChapter := 0
	for _, item := range existing {
		if number := chapterNumber(item.id); number > maxChapter {
			maxChapter = number
		}
	}
	chapterDir := path.Dir(existing[0].href)
	if chapterDir == "." {
		chapterDir = "text"
	}

	// The table of contents is rebuilt from the chapter documents themselves: their titles are the
	// only copy of the labels, and reading them costs nothing next to the pages.
	entries := make([]navEntry, 0, len(items))
	taken := make(map[string]bool, len(items))
	for _, item := range items {
		taken[item.href] = true
	}
	for _, item := range existing {
		body, ok := entryBytes(reader.File, path.Join(rootDir, item.href))
		if !ok {
			return 0, fmt.Errorf("epub: %s: нет %s", path.Base(file), item.href)
		}
		label := item.href
		if found := titleTagRe.FindSubmatch(body); found != nil {
			label = strings.TrimSpace(html.UnescapeString(string(found[1])))
		}
		entries = append(entries, navEntry{href: item.href, label: label})
	}

	title := ""
	if found := dcTitleRe.FindSubmatch(opfBytes); found != nil {
		title = strings.TrimSpace(html.UnescapeString(string(found[1])))
	}
	identifier := ""
	if found := dcIDRe.FindSubmatch(opfBytes); found != nil {
		identifier = strings.TrimSpace(html.UnescapeString(string(found[1])))
	}

	maxImage := 0
	for _, item := range items {
		if found := imageIDRe.FindStringSubmatch(item.id); found != nil {
			if number, err := strconv.Atoi(found[1]); err == nil && number > maxImage {
				maxImage = number
			}
		}
	}

	// New image names must not collide with the ones already inside: several chapters can bring a
	// file called 001.jpg, and the chapter HTML has to point at the renamed file.
	renamed := make(map[string]string, len(images))
	imageNames := make([]string, len(images))
	for i, image := range images {
		name := path.Base(image.FileName)
		unique := name
		for suffix := 2; taken[path.Join("images", unique)]; suffix++ {
			unique = fmt.Sprintf("%s-%d%s", strings.TrimSuffix(name, path.Ext(name)), suffix, path.Ext(name))
		}
		taken[path.Join("images", unique)] = true
		renamed[name] = unique
		imageNames[i] = unique
	}

	manifestLines := make([]string, 0, len(chapters)+len(images))
	spineLines := make([]string, 0, len(chapters))
	newDocs := make([]entry, 0, len(chapters))
	for i, chapter := range chapters {
		number := maxChapter + i + 1
		name := fmt.Sprintf("chapter-%03d.xhtml", number)
		href := path.Join(chapterDir, name)
		if taken[href] {
			return 0, fmt.Errorf("epub: %s: файл %s уже занят", path.Base(file), href)
		}
		taken[href] = true
		body := chapter.HTML
		for old, fresh := range renamed {
			if old != fresh {
				body = strings.ReplaceAll(body, "../images/"+old, "../images/"+fresh)
			}
		}
		newDocs = append(newDocs, entry{path: path.Join(rootDir, href), data: []byte(chapterXHTML(chapter.Title, body, number-1))})
		manifestLines = append(manifestLines, fmt.Sprintf(`<item id="chapter-%d" href="%s" media-type="application/xhtml+xml"/>`, number, href))
		spineLines = append(spineLines, fmt.Sprintf(`<itemref idref="chapter-%d"/>`, number))
		entries = append(entries, navEntry{href: href, label: chapter.Title})
	}
	for i, image := range images {
		manifestLines = append(manifestLines, fmt.Sprintf(`<item id="image-%d" href="images/%s" media-type="%s"/>`, maxImage+i+1, imageNames[i], image.MediaType))
	}

	opf, err = insertInto(opf, "  </manifest>", strings.Join(manifestLines, "\n    ")+"\n    ")
	if err != nil {
		return 0, fmt.Errorf("epub: %s: %w", path.Base(file), err)
	}
	opf, err = insertInto(opf, "  </spine>", strings.Join(spineLines, "\n    ")+"\n    ")
	if err != nil {
		return 0, fmt.Errorf("epub: %s: %w", path.Base(file), err)
	}
	opf = modifiedRe.ReplaceAllString(opf, `<meta property="dcterms:modified">`+time.Now().UTC().Format("2006-01-02T15:04:05Z")+`</meta>`)

	navPath, ok := itemHref(items, "nav")
	if !ok {
		navPath = "nav.xhtml"
	}
	ncxPath, ok := itemHref(items, "ncx")
	if !ok {
		ncxPath = "toc.ncx"
	}
	navFull := path.Join(rootDir, navPath)
	ncxFull := path.Join(rootDir, ncxPath)

	replaced := map[string][]byte{
		opfPath: []byte(opf),
		navFull: []byte(navXHTML(title, entries)),
		ncxFull: []byte(ncx(identifier, title, entries)),
	}

	temp := file + ".tmp"
	out, err := os.Create(temp)
	if err != nil {
		return 0, err
	}
	defer func() {
		out.Close()
		os.Remove(temp)
	}()

	archive := zip.NewWriter(out)
	written := make(map[string]bool, len(replaced))
	for _, file := range reader.File {
		if data, ok := replaced[file.Name]; ok {
			header := file.FileHeader
			header.Method = zip.Deflate
			target, err := archive.CreateHeader(&header)
			if err != nil {
				return 0, err
			}
			if _, err := target.Write(data); err != nil {
				return 0, err
			}
			written[file.Name] = true
			continue
		}
		if err := archive.Copy(file); err != nil {
			return 0, fmt.Errorf("epub: перенос %s: %w", file.Name, err)
		}
	}
	for name := range replaced {
		if written[name] {
			continue
		}
		return 0, fmt.Errorf("epub: %s: нет %s, файл собран не этой версией", path.Base(file), name)
	}
	modified := time.Now()
	for _, doc := range newDocs {
		if err := writeEntry(archive, doc.path, doc.data, modified); err != nil {
			return 0, err
		}
	}
	for i, image := range images {
		if err := writeEntry(archive, path.Join(rootDir, "images", imageNames[i]), image.Bytes, modified); err != nil {
			return 0, err
		}
	}
	if err := archive.Close(); err != nil {
		return 0, err
	}
	if err := out.Sync(); err != nil {
		return 0, err
	}
	if err := out.Close(); err != nil {
		return 0, err
	}
	if err := os.Rename(temp, file); err != nil {
		return 0, err
	}
	return maxChapter + len(chapters), nil
}

func writeEntry(archive *zip.Writer, name string, data []byte, modified time.Time) error {
	header := &zip.FileHeader{Name: name, Method: zip.Deflate, Modified: modified}
	target, err := archive.CreateHeader(header)
	if err != nil {
		return err
	}
	_, err = target.Write(data)
	return err
}

// insertInto puts a block right before the closing tag, keeping the indentation of the file.
func insertInto(document, closing, block string) (string, error) {
	index := strings.Index(document, closing)
	if index < 0 {
		return "", fmt.Errorf("нет %q", strings.TrimSpace(closing))
	}
	return document[:index] + block + document[index:], nil
}

func entryBytes(files []*zip.File, name string) ([]byte, bool) {
	for _, file := range files {
		if file.Name != name {
			continue
		}
		opened, err := file.Open()
		if err != nil {
			return nil, false
		}
		defer opened.Close()
		body, err := io.ReadAll(opened)
		if err != nil {
			return nil, false
		}
		return body, true
	}
	return nil, false
}

func parseItems(opf string) []manifestItem {
	out := make([]manifestItem, 0, 16)
	for _, match := range itemRe.FindAllStringSubmatch(opf, -1) {
		item := manifestItem{}
		for _, attribute := range attributeRe.FindAllStringSubmatch(match[1], -1) {
			switch attribute[1] {
			case "id":
				item.id = attribute[2]
			case "href":
				item.href = attribute[2]
			case "media-type":
				item.media = attribute[2]
			case "properties":
				item.properties = attribute[2]
			}
		}
		if item.href != "" {
			out = append(out, item)
		}
	}
	return out
}

// chaptersIn keeps the chapter documents in reading order: the manifest lists them as they were
// written, but sorting by number is what defines the order inside a file.
func chaptersIn(items []manifestItem) []manifestItem {
	out := make([]manifestItem, 0, len(items))
	for _, item := range items {
		if chapterIDRe.MatchString(item.id) {
			out = append(out, item)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return chapterNumber(out[i].id) < chapterNumber(out[j].id) })
	return out
}

func chapterNumber(id string) int {
	found := chapterIDRe.FindStringSubmatch(id)
	if found == nil {
		return 0
	}
	number, _ := strconv.Atoi(found[1])
	return number
}

func itemHref(items []manifestItem, id string) (string, bool) {
	for _, item := range items {
		if item.id == id {
			return item.href, true
		}
	}
	return "", false
}
