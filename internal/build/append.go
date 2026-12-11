package build

import (
	"context"
	"fmt"

	"github.com/Mimic890/yomibako/internal/cbz"
	"github.com/Mimic890/yomibako/internal/epub"
	"github.com/Mimic890/yomibako/internal/source"
)

// UpdateResult is a file that grew.
type UpdateResult struct {
	// Added is how many chapters this run fetched.
	Added int
	// Pages is how many page images the file holds now, for comics.
	Pages int
	// Warnings are chapters that could not be fetched; the file is still written without them.
	Warnings []string
}

// AppendVolume adds the chapters of opts.Volume to an existing EPUB. Only those chapters are
// fetched: everything already inside the file is copied as it is.
func AppendVolume(ctx context.Context, opts Options, file string) (UpdateResult, error) {
	chapters, images, warnings, err := collectChapters(ctx, opts)
	if err != nil {
		return UpdateResult{}, err
	}
	if len(chapters) == 0 {
		return UpdateResult{}, fmt.Errorf("%s: ни одна глава не скачалась", Display(opts.Volume))
	}
	if _, err := epub.Merge(file, chapters, images); err != nil {
		return UpdateResult{}, err
	}
	return UpdateResult{Added: len(chapters), Warnings: warnings}, nil
}

// AppendComicVolume adds the pages of new chapters to an existing comic file, either a CBZ or an
// EPUB made of pictures.
func AppendComicVolume(ctx context.Context, opts VolumeOptions, file string) (UpdateResult, error) {
	sections, err := comicSections(ctx, opts)
	if err != nil {
		return UpdateResult{}, err
	}
	if len(sections) == 0 {
		return UpdateResult{}, fmt.Errorf("%s: нет страниц", Display(opts.Volume))
	}

	switch opts.Format {
	case FormatEPUB:
		chapters, images, pages := comicDocs(sections)
		if len(chapters) == 0 {
			return UpdateResult{}, fmt.Errorf("%s: нет страниц", Display(opts.Volume))
		}
		if _, err := epub.Merge(file, chapters, images); err != nil {
			return UpdateResult{}, err
		}
		return UpdateResult{Added: len(chapters), Pages: pages}, nil
	default:
		pages, err := cbz.Append(file, comicPages(sections), comicMeta(opts))
		if err != nil {
			return UpdateResult{}, err
		}
		return UpdateResult{Added: len(sections), Pages: pages}, nil
	}
}

// comicPages flattens the fetched sections into one list of pages, in reading order.
func comicPages(sections []comicSection) []source.Image {
	total := 0
	for _, section := range sections {
		total += len(section.Pages)
	}
	pages := make([]source.Image, 0, total)
	for _, section := range sections {
		pages = append(pages, section.Pages...)
	}
	return pages
}
