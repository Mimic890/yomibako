package cbz

import (
	"archive/zip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/Mimic890/yomibako/internal/source"
)

// pageName matches the pages this package writes: 001.jpg, 002.png and so on.
var pageName = regexp.MustCompile(`^(\d{3,})\.(jpg|jpeg|png|gif|webp)$`)

// Append adds pages to an existing archive and returns the total page count of the finished file.
// Every page already in the archive is copied without being decompressed, so a merge costs one
// copy instead of a download, and the file keeps its cover and its page order.
//
// The new archive is written next to the old one and only then renamed over it: an interrupted run
// leaves the volume exactly as it was.
func Append(path string, pages []source.Image, meta Meta) (int, error) {
	if len(pages) == 0 {
		return 0, fmt.Errorf("cbz: нечего добавлять")
	}
	reader, err := zip.OpenReader(path)
	if err != nil {
		return 0, fmt.Errorf("cbz: %s: %w", filepath.Base(path), err)
	}
	defer reader.Close()

	total, highest := 0, 0
	for _, file := range reader.File {
		match := pageName.FindStringSubmatch(file.Name)
		if match == nil {
			continue
		}
		total++
		if number, err := strconv.Atoi(match[1]); err == nil && number > highest {
			highest = number
		}
	}
	if total == 0 {
		return 0, fmt.Errorf("cbz: в %s нет страниц, дописывать некуда", filepath.Base(path))
	}

	temp := path + ".tmp"
	out, err := os.Create(temp)
	if err != nil {
		return 0, err
	}
	// A failed merge must not replace the file the user already has.
	defer func() {
		out.Close()
		os.Remove(temp)
	}()

	archive := zip.NewWriter(out)
	for _, file := range reader.File {
		if strings.EqualFold(file.Name, "ComicInfo.xml") {
			continue
		}
		if err := archive.Copy(file); err != nil {
			return 0, fmt.Errorf("cbz: перенос страниц: %w", err)
		}
	}
	for i, page := range pages {
		ext := extensionFor(page.MediaType)
		if ext == "" {
			return 0, fmt.Errorf("cbz: unsupported page media type %q", page.MediaType)
		}
		header := &zip.FileHeader{Name: fmt.Sprintf("%03d.%s", highest+1+i, ext), Method: zip.Deflate}
		file, err := archive.CreateHeader(header)
		if err != nil {
			return 0, err
		}
		if _, err := file.Write(page.Bytes); err != nil {
			return 0, err
		}
	}

	info, err := archive.Create("ComicInfo.xml")
	if err != nil {
		return 0, err
	}
	if _, err := io.WriteString(info, comicInfo(meta, total+len(pages))); err != nil {
		return 0, err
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
	if err := os.Rename(temp, path); err != nil {
		return 0, err
	}
	return total + len(pages), nil
}
