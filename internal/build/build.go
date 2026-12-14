// Package build turns a source's chapters into EPUB files, one volume at a time.
package build

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Mimic890/yomibako/internal/epub"
	"github.com/Mimic890/yomibako/internal/source"
)

// Volume is a group of chapters that becomes one EPUB.
type Volume struct {
	Label    string
	Number   int
	Chapters []source.Chapter
	// Display overrides the file and heading name when a unit is not a plain volume: a whole title
	// in one file, or a single chapter.
	Display string
	// Parent is the volume a single-chapter unit belongs to, used for the folder name.
	Parent string
}

// GroupVolumes splits chapters by the source's own volume label. Chapters without a volume go into
// a group labelled "0", which is rendered as "Без тома".
func GroupVolumes(chapters []source.Chapter) []Volume {
	byLabel := make(map[string]*Volume)
	order := make([]string, 0, 4)

	for _, chapter := range chapters {
		label := strings.TrimSpace(chapter.Volume)
		if label == "" {
			label = "0"
		}
		group, ok := byLabel[label]
		if !ok {
			group = &Volume{Label: label, Number: volumeNumber(label)}
			byLabel[label] = group
			order = append(order, label)
		}
		group.Chapters = append(group.Chapters, chapter)
	}

	out := make([]Volume, 0, len(order))
	for _, label := range order {
		out = append(out, *byLabel[label])
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Number < out[j].Number })
	// A source is supposed to hand chapters over in reading order, but not all of them do: com-x
	// lists them newest first. Sorting inside the group keeps a volume readable either way.
	for i := range out {
		chapters := out[i].Chapters
		sort.SliceStable(chapters, func(a, b int) bool { return chapters[a].Index < chapters[b].Index })
	}
	return out
}

func volumeNumber(label string) int {
	if n, err := strconv.Atoi(strings.TrimSpace(label)); err == nil {
		return n
	}
	return 0
}

// ErrNoVolumes is returned for a title whose source does not split chapters into volumes. The
// service will not guess where a volume ends: such a title has to wait for an explicit rule.
var ErrNoVolumes = errors.New("у этого источника нет деления на тома, так собирать пока нельзя")

// RequireVolumes rejects a single unnamed group, which is what a source without volumes produces.
func RequireVolumes(volumes []Volume) error {
	if len(volumes) == 0 {
		return errors.New("у тайтла нет глав")
	}
	if len(volumes) == 1 && volumes[0].Label == "0" {
		return ErrNoVolumes
	}
	return nil
}

// ChunkVolumes splits chapters into groups of size when a source keeps no volumes of its own, which
// is the normal case for comics sites. Ten chapters is a rough manga volume.
func ChunkVolumes(chapters []source.Chapter, size int) []Volume {
	if size <= 0 {
		size = 10
	}
	volumes := make([]Volume, 0, len(chapters)/size+1)
	for start := 0; start < len(chapters); start += size {
		end := start + size
		if end > len(chapters) {
			end = len(chapters)
		}
		number := len(volumes) + 1
		volumes = append(volumes, Volume{
			Label:    strconv.Itoa(number),
			Number:   number,
			Chapters: chapters[start:end],
		})
	}
	return volumes
}

// PlanVolumes groups chapters into volumes, falling back to fixed-size chunks for a comic source
// that has no volume data. Novels stay strict: an EPUB without volumes is refused, not guessed.
func PlanVolumes(kind source.Kind, chapters []source.Chapter) ([]Volume, error) {
	volumes := GroupVolumes(chapters)
	if err := RequireVolumes(volumes); err == nil {
		return volumes, nil
	}
	if kind != source.KindManga {
		return nil, ErrNoVolumes
	}
	return ChunkVolumes(chapters, 10), nil
}

// Storage layouts: how a title is split into files.
const (
	// LayoutSingle puts the whole title into one file.
	LayoutSingle = "single"
	// LayoutVolumes writes one file per volume into the title folder.
	LayoutVolumes = "volumes"
	// LayoutVolumeFolder writes one file per volume, each in a folder of its own.
	LayoutVolumeFolder = "volume-folder"
	// LayoutChapters writes one file per chapter into the title folder.
	LayoutChapters = "chapters"
	// LayoutVolumeChapters writes one file per chapter, chapters grouped into volume folders.
	LayoutVolumeChapters = "volume-chapters"
)

// File formats a title can be stored in.
const (
	FormatCBZ  = "cbz"
	FormatEPUB = "epub"
)

// Layouts lists every storage layout in the order the utility offers them.
var Layouts = []string{LayoutVolumes, LayoutVolumeFolder, LayoutChapters, LayoutVolumeChapters, LayoutSingle}

// VolumeLayouts are the layouts that keep a volume whole. They are the only ones a novel can use,
// because a chapter file of a novel would carry a book's worth of front matter per file.
var VolumeLayouts = []string{LayoutVolumes, LayoutVolumeFolder, LayoutSingle}

// LayoutTitle is the human-readable name of a layout.
func LayoutTitle(layout string) string {
	switch layout {
	case LayoutSingle:
		return "весь тайтл одним файлом"
	case LayoutChapters:
		return "по главам"
	case LayoutVolumeFolder:
		return "по томам, каждый том в своей папке"
	case LayoutVolumeChapters:
		return "по главам в папках томов"
	default:
		return "по томам"
	}
}

// FormatTitle is the file extension shown to the user.
func FormatTitle(format string) string {
	switch format {
	case FormatCBZ:
		return "CBZ"
	default:
		return "EPUB"
	}
}

// Formats lists the formats a source kind can be stored in. A novel needs a text container, so it
// has only EPUB; a comic reads fine as either.
func Formats(kind source.Kind) []string {
	if kind == source.KindManga {
		return []string{FormatCBZ, FormatEPUB}
	}
	return []string{FormatEPUB}
}

// ChapterKey is how a chapter is recognised later: the source's index plus its own reference. A
// bare count of chapters cannot tell which ones a file already holds, and a ref alone moves when a
// translation is re-uploaded.
func ChapterKey(chapter source.Chapter) string {
	return strconv.FormatFloat(chapter.Index, 'f', -1, 64) + "|" + chapter.Ref
}

// ChapterKeys maps chapters to the identities stored in the state file.
func ChapterKeys(chapters []source.Chapter) []string {
	keys := make([]string, 0, len(chapters))
	for _, chapter := range chapters {
		keys = append(keys, ChapterKey(chapter))
	}
	return keys
}

// ChapterDates maps the identities stored in the state file to the moment the source last changed
// the chapter, so a chapter whose translation was re-released is noticed later.
func ChapterDates(chapters []source.Chapter) map[string]string {
	dates := make(map[string]string, len(chapters))
	for _, chapter := range chapters {
		if chapter.Updated.IsZero() {
			continue
		}
		dates[ChapterKey(chapter)] = chapter.Updated.UTC().Format(time.RFC3339)
	}
	return dates
}

// Variants counts every translation variant of every chapter, which is the number a reader that
// lists each variant shows.
func Variants(chapters []source.Chapter) int {
	total := 0
	for _, chapter := range chapters {
		if chapter.Branches > 1 {
			total += chapter.Branches
		} else {
			total++
		}
	}
	return total
}

// VolumeTitle is the human-readable name of a volume.
func VolumeTitle(label string) string {
	if label == "" || label == "0" {
		return "Без тома"
	}
	return "Том " + label
}

// Display is the name a unit is written and titled with.
func Display(volume Volume) string {
	if volume.Display != "" {
		return volume.Display
	}
	return VolumeTitle(volume.Label)
}

// Options controls one volume build.
type Options struct {
	Source        source.NovelSource
	Title         source.Title
	Volume        Volume
	CoverURL      string
	IncludeImages bool
	Progress      func(format string, args ...any)
	// OnChapter reports the chapter being built, so a queue can show progress inside a volume.
	OnChapter func(done, total int)
	// OnBytes reports how much a chapter weighed, so the screen can show a download rate.
	OnBytes func(bytes int)
}

// volumeName is what the site calls this volume ("Том 1. Детство"), if the source says so.
func volumeName(ctx context.Context, opts Options) string {
	titler, ok := opts.Source.(source.VolumeTitler)
	if !ok {
		return ""
	}
	titles, err := titler.VolumeTitles(ctx, opts.Title.Slug)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(titles[opts.Volume.Label])
}

// Result is a built volume.
type Result struct {
	Bytes    []byte
	Warnings []string
}

// BuildVolume downloads every chapter of a volume and renders it as an EPUB.
func BuildVolume(ctx context.Context, opts Options) (Result, error) {
	chapters, images, warnings, err := collectChapters(ctx, opts)
	if err != nil {
		return Result{}, err
	}
	if len(chapters) == 0 {
		return Result{}, fmt.Errorf("volume %s: no chapters could be downloaded", Display(opts.Volume))
	}

	var cover *epub.Image
	if opts.CoverURL != "" {
		image, err := opts.Source.FetchImage(ctx, opts.CoverURL)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("обложка: %v", err))
		} else {
			cover = &epub.Image{MediaType: image.MediaType, Bytes: image.Bytes}
		}
	}

	book := epub.Book{
		PartTitle: volumeName(ctx, opts),
		Metadata: epub.Metadata{
			Title:       opts.Title.Title,
			Series:      opts.Title.Title,
			SeriesIndex: opts.Volume.Number,
			Authors:     opts.Title.Authors,
			Description: opts.Title.Description,
			Genres:      opts.Title.Genres,
			Tags:        opts.Title.Tags,
			SourceURL:   opts.Title.SourceURL,
			Identifier:  fmt.Sprintf("urn:%s:%s:%s", opts.Source.Name(), opts.Title.Slug, opts.Volume.Label),
			Language:    "ru",
			ReleaseDate: opts.Title.ReleaseDate,
		},
		Chapters: chapters,
		Cover:    cover,
		Images:   images,
	}

	data, err := epub.Build(book)
	if err != nil {
		return Result{}, err
	}
	return Result{Bytes: data, Warnings: warnings}, nil
}

// collectChapters fetches the text of every chapter of a volume, skipping the ones that failed and
// saying so in the warnings.
func collectChapters(ctx context.Context, opts Options) ([]epub.Chapter, []epub.Image, []string, error) {
	progress := opts.Progress
	if progress == nil {
		progress = func(string, ...any) {}
	}

	chapters := make([]epub.Chapter, 0, len(opts.Volume.Chapters))
	images := make([]epub.Image, 0, 16)
	seenImages := make(map[string]struct{})
	var warnings []string

	for i, chapter := range opts.Volume.Chapters {
		if err := ctx.Err(); err != nil {
			return nil, nil, nil, err
		}
		progress("[%d/%d] %s", i+1, len(opts.Volume.Chapters), chapter.DisplayTitle)
		if opts.OnChapter != nil {
			opts.OnChapter(i+1, len(opts.Volume.Chapters))
		}

		content, err := opts.Source.Chapter(ctx, opts.Title.Slug, chapter)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("%s: %v", chapter.DisplayTitle, err))
			continue
		}
		if strings.TrimSpace(content.HTML) == "" {
			warnings = append(warnings, fmt.Sprintf("%s: пустая глава", chapter.DisplayTitle))
			continue
		}

		chapters = append(chapters, epub.Chapter{Title: content.Title, HTML: content.HTML})

		weighed := len(content.HTML)
		for _, image := range content.Images {
			weighed += len(image.Bytes)
		}
		if opts.OnBytes != nil {
			opts.OnBytes(weighed)
		}

		if !opts.IncludeImages {
			continue
		}
		for _, image := range content.Images {
			if _, ok := seenImages[image.FileName]; ok {
				continue
			}
			seenImages[image.FileName] = struct{}{}
			images = append(images, epub.Image{FileName: image.FileName, MediaType: image.MediaType, Bytes: image.Bytes})
		}
	}
	return chapters, images, warnings, nil
}
