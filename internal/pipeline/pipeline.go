// Package pipeline turns selected volumes into files: it builds each one and writes it into the
// title folder. What was built is reported back to the caller, which records it in the state file.
package pipeline

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Mimic890/yomibako/internal/build"
	"github.com/Mimic890/yomibako/internal/logx"
	"github.com/Mimic890/yomibako/internal/source"
)

// Options describes one run.
type Options struct {
	Source  source.Source
	Title   source.Title
	Volumes []build.Volume // volumes to build, both EPUB and CBZ
	Covers  map[string]string
	// Layout is how the title is split into files: single, volumes or chapters.
	Layout string
	// Format is the file format to write: epub or cbz.
	Format string
	// Items, when set, are exactly the files to write: the caller has already expanded the layout,
	// dropped what is on disk and decided which of them grow by a few chapters.
	Items         []Unit
	OutDir        string
	IncludeImages bool
	Progress      func(format string, args ...any)
	// OnVolume reports a finished file, so a progress view can show how far the title has got.
	OnVolume func(done, total int, result Result)
	// OnChapter reports the chapter being built inside the current volume.
	OnChapter func(done, total int)
	// OnUnit reports the file that is being built right now, before its first chapter is fetched.
	OnUnit func(index, total int, volume build.Volume)
	// OnBytes reports how much a chapter weighed, so a progress view can show a download rate.
	OnBytes func(bytes int)
}

// Unit is one file to write: a whole volume, a single chapter, or a file that already exists and
// has to grow by the chapters of Volume.
type Unit struct {
	Volume build.Volume
	// Path is where the file must end up. Empty means the layout decides.
	Path string
	// Merge says the file at Path already exists and only Volume.Chapters have to be added to it.
	Merge bool
}

// Result is one written file.
type Result struct {
	Label string
	// Parent is the volume label a chapter file belongs to, empty for volume files.
	Parent   string
	Number   int
	Chapters int
	// Added is how many chapters this run fetched: for a merge it is less than Chapters.
	Added int
	IDs   []string
	// Dates is the site's change time of each of those chapters, for the state file.
	Dates    map[string]string
	Pages    int
	Path     string
	Size     int
	Warnings []string
	Duration time.Duration
	// Merged says the file already existed and the chapters were added to it.
	Merged bool
}

// Expand turns the selected volumes into the units that become files: the layout decides whether a
// volume, a chapter or the whole title is one file, and where that file goes.
func Expand(opts Options) []build.Volume {
	switch opts.Layout {
	case build.LayoutSingle:
		all := make([]source.Chapter, 0, 256)
		for _, volume := range opts.Volumes {
			all = append(all, volume.Chapters...)
		}
		return []build.Volume{{Label: "single", Display: opts.Title.Title, Chapters: all}}
	case build.LayoutChapters, build.LayoutVolumeChapters:
		units := make([]build.Volume, 0, 128)
		for _, volume := range opts.Volumes {
			for _, chapter := range volume.Chapters {
				units = append(units, build.Volume{
					Label:    chapter.DisplayTitle,
					Display:  chapter.DisplayTitle,
					Parent:   volume.Label,
					Number:   volume.Number,
					Chapters: []source.Chapter{chapter},
				})
			}
		}
		return units
	default:
		return opts.Volumes
	}
}

// unitsOf is what is actually written: the caller's units when it planned them, or the layout
// expanded over the selected volumes.
func unitsOf(opts Options) []Unit {
	if opts.Items != nil {
		return opts.Items
	}
	volumes := Expand(opts)
	units := make([]Unit, 0, len(volumes))
	for _, volume := range volumes {
		units = append(units, Unit{Volume: volume})
	}
	return units
}

// Run builds everything selected, one file at a time.
func Run(ctx context.Context, opts Options) ([]Result, error) {
	if opts.Source.Kind() == source.KindManga {
		return runManga(ctx, opts)
	}
	return runNovel(ctx, opts)
}

func runNovel(ctx context.Context, opts Options) ([]Result, error) {
	novel, ok := opts.Source.(source.NovelSource)
	if !ok {
		return nil, fmt.Errorf("источник %s не умеет отдавать текст глав", opts.Source.Name())
	}
	progress := opts.Progress
	if progress == nil {
		progress = func(string, ...any) {}
	}

	planned := unitsOf(opts)
	results := make([]Result, 0, len(planned))
	for index, unit := range planned {
		if err := ctx.Err(); err != nil {
			return results, err
		}
		volume := unit.Volume
		started := time.Now()
		if opts.OnUnit != nil {
			opts.OnUnit(index+1, len(planned), volume)
		}

		coverURL := opts.Covers[volume.Label]
		if coverURL == "" {
			coverURL = opts.Title.CoverURL
		}
		buildOpts := build.Options{
			Source:        novel,
			Title:         opts.Title,
			Volume:        volume,
			CoverURL:      coverURL,
			IncludeImages: opts.IncludeImages,
			Progress:      progress,
			OnChapter:     opts.OnChapter,
			OnBytes:       opts.OnBytes,
		}

		result := Result{
			Label:  volume.Label,
			Parent: volume.Parent,
			Number: volume.Number,
			IDs:    build.ChapterKeys(volume.Chapters),
			Dates:  build.ChapterDates(volume.Chapters),
			Merged: unit.Merge,
		}
		if unit.Merge {
			logx.Infof("%s: дозапись, глав %d", build.Display(volume), len(volume.Chapters))
			update, err := build.AppendVolume(ctx, buildOpts, unit.Path)
			if err != nil {
				return results, fmt.Errorf("%s: %w", build.Display(volume), err)
			}
			logx.Infof("%s: дописано глав %d, %s", build.Display(volume), update.Added, time.Since(started).Round(time.Second))
			result.Path = unit.Path
			result.Added = update.Added
			result.Chapters = update.Added
			result.Warnings = update.Warnings
			result.Size = fileSize(unit.Path)
			result.Duration = time.Since(started)
			results = append(results, result)
			if opts.OnVolume != nil {
				opts.OnVolume(len(results), len(planned), result)
			}
			continue
		}

		logx.Infof("%s: сборка, глав %d", build.Display(volume), len(volume.Chapters))
		built, err := build.BuildVolume(ctx, buildOpts)
		if err != nil {
			return results, fmt.Errorf("%s: %w", build.Display(volume), err)
		}

		path, err := writeFile(opts, unit, "epub", built.Bytes)
		if err != nil {
			return results, err
		}

		logx.Infof("%s: готово, %s, %s", build.Display(volume), HumanSize(len(built.Bytes)), time.Since(started).Round(time.Second))
		result.Path = path
		result.Size = len(built.Bytes)
		result.Chapters = len(volume.Chapters)
		result.Added = len(volume.Chapters)
		result.Warnings = built.Warnings
		result.Duration = time.Since(started)
		results = append(results, result)
		if opts.OnVolume != nil {
			opts.OnVolume(len(results), len(planned), result)
		}
	}
	return results, nil
}

// fileSize is the size of a file that was updated in place, zero when it cannot be read.
func fileSize(path string) int {
	if info, err := os.Stat(path); err == nil {
		return int(info.Size())
	}
	return 0
}

func runManga(ctx context.Context, opts Options) ([]Result, error) {
	manga, ok := opts.Source.(source.MangaSource)
	if !ok {
		return nil, fmt.Errorf("источник %s не умеет отдавать страницы глав", opts.Source.Name())
	}
	progress := opts.Progress
	if progress == nil {
		progress = func(string, ...any) {}
	}

	format := opts.Format
	if format == "" {
		format = build.FormatCBZ
	}
	planned := unitsOf(opts)
	results := make([]Result, 0, len(planned))
	for index, unit := range planned {
		if err := ctx.Err(); err != nil {
			return results, err
		}
		volume := unit.Volume
		started := time.Now()
		if opts.OnUnit != nil {
			opts.OnUnit(index+1, len(planned), volume)
		}
		label := build.Display(volume)

		buildOpts := build.VolumeOptions{
			Source:    manga,
			Title:     opts.Title,
			Volume:    volume,
			CoverURL:  opts.Covers[volume.Label],
			Progress:  progress,
			Format:    format,
			OnChapter: opts.OnChapter,
			OnBytes:   opts.OnBytes,
		}
		result := Result{
			Label:  volume.Label,
			Parent: volume.Parent,
			Number: volume.Number,
			IDs:    build.ChapterKeys(volume.Chapters),
			Dates:  build.ChapterDates(volume.Chapters),
			Merged: unit.Merge,
		}

		if unit.Merge {
			logx.Infof("%s: дозапись, глав %d", label, len(volume.Chapters))
			update, err := build.AppendComicVolume(ctx, buildOpts, unit.Path)
			if err != nil {
				return results, fmt.Errorf("%s: %w", label, err)
			}
			logx.Infof("%s: дописано глав %d, страниц %d", label, update.Added, update.Pages)
			result.Path = unit.Path
			result.Added = update.Added
			result.Chapters = update.Added
			result.Pages = update.Pages
			result.Size = fileSize(unit.Path)
			result.Duration = time.Since(started)
			results = append(results, result)
			if opts.OnVolume != nil {
				opts.OnVolume(len(results), len(planned), result)
			}
			continue
		}

		logx.Infof("%s: сборка, глав %d", label, len(volume.Chapters))
		path, err := targetPath(opts, unit, format)
		if err != nil {
			return results, err
		}
		buildOpts.Path = path
		built, err := build.BuildComicVolume(ctx, buildOpts)
		if err != nil {
			return results, fmt.Errorf("%s: %w", label, err)
		}

		logx.Infof("%s: готово, глав %d, страниц %d, %s", label, built.Chapters, built.Pages, HumanSize(int(built.Size)))
		result.Path = path
		result.Chapters = built.Chapters
		result.Added = built.Chapters
		result.Pages = built.Pages
		result.Size = int(built.Size)
		result.Duration = time.Since(started)
		results = append(results, result)
		if opts.OnVolume != nil {
			opts.OnVolume(len(results), len(planned), result)
		}
	}
	return results, nil
}

// TitleDir is the folder a title is written into.
func TitleDir(opts Options) string {
	return filepath.Join(opts.OutDir, SafeName(opts.Title.Title))
}

// targetPath decides where a file goes and creates the folders. A title owns one folder; inside it
// the layout decides whether files sit flat, in volume folders, or one file per chapter.
func targetPath(opts Options, unit Unit, format string) (string, error) {
	if unit.Path != "" {
		if err := os.MkdirAll(filepath.Dir(unit.Path), 0o755); err != nil {
			return "", err
		}
		return unit.Path, nil
	}
	volume := unit.Volume
	dir := TitleDir(opts)
	name := ""
	switch opts.Layout {
	case build.LayoutSingle:
		name = SafeName(opts.Title.Title) + "." + format
	case build.LayoutVolumes:
		name = VolumeDirName(volume) + "." + format
	case build.LayoutVolumeFolder:
		dir = filepath.Join(dir, VolumeDirName(volume))
		name = VolumeDirName(volume) + "." + format
	case build.LayoutVolumeChapters:
		dir = filepath.Join(dir, VolumeDirName(volume))
		name = SafeName(volume.Display) + "." + format
	case build.LayoutChapters:
		name = SafeName(volume.Display) + "." + format
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	return filepath.Join(dir, name), nil
}

func writeFile(opts Options, unit Unit, format string, data []byte) (string, error) {
	path, err := targetPath(opts, unit, format)
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return "", err
	}
	return path, nil
}

// VolumeDirName is the folder name of a volume. The chapter title a unit may carry is not used
// here: a folder is named after the volume, a file after what it holds.
func VolumeDirName(volume build.Volume) string {
	if volume.Number > 0 {
		return fmt.Sprintf("Том %02d", volume.Number)
	}
	label := strings.TrimSpace(volume.Label)
	if label != "" && label != "0" && label != "single" {
		return "Том " + SafeName(label)
	}
	return "Без тома"
}

// SafeName makes a string usable as a file or folder name.
func SafeName(value string) string {
	replacer := strings.NewReplacer("/", "-", "\\", "-", ":", "-", "*", "-", "?", "-", `"`, "-", "<", "-", ">", "-", "|", "-")
	name := strings.TrimSpace(replacer.Replace(value))
	name = strings.Join(strings.Fields(name), " ")
	if name == "" {
		return "book"
	}
	if len([]rune(name)) > 120 {
		name = string([]rune(name)[:120])
	}
	return strings.TrimRight(name, ". ")
}

// HumanSize renders a byte count for messages.
func HumanSize(bytes int) string {
	const unit = 1024
	if bytes < unit {
		return fmt.Sprintf("%d Б", bytes)
	}
	div, exp := int64(unit), 0
	for n := int64(bytes) / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %s", float64(bytes)/float64(div), []string{"КБ", "МБ", "ГБ"}[exp])
}
