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
	// Units, when set, are exactly the files to build: the caller has already expanded the layout
	// and dropped what is on disk.
	Units         []build.Volume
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

// Result is one written file.
type Result struct {
	Label string
	// Parent is the volume label a chapter file belongs to, empty for volume files.
	Parent   string
	Number   int
	Chapters int
	Pages    int
	Path     string
	Size     int
	Warnings []string
	Duration time.Duration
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

// unitsOf is what is actually built: the caller's units when it filtered them, or the layout
// expanded over the selected volumes.
func unitsOf(opts Options) []build.Volume {
	if opts.Units != nil {
		return opts.Units
	}
	return Expand(opts)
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
	for index, volume := range planned {
		if err := ctx.Err(); err != nil {
			return results, err
		}
		started := time.Now()
		if opts.OnUnit != nil {
			opts.OnUnit(index+1, len(planned), volume)
		}
		logx.Infof("%s: сборка, глав %d", build.Display(volume), len(volume.Chapters))

		coverURL := opts.Covers[volume.Label]
		if coverURL == "" {
			coverURL = opts.Title.CoverURL
		}
		built, err := build.BuildVolume(ctx, build.Options{
			Source:        novel,
			Title:         opts.Title,
			Volume:        volume,
			CoverURL:      coverURL,
			IncludeImages: opts.IncludeImages,
			Progress:      progress,
			OnChapter:     opts.OnChapter,
			OnBytes:       opts.OnBytes,
		})
		if err != nil {
			return results, fmt.Errorf("%s: %w", build.Display(volume), err)
		}

		path, err := writeFile(opts, volume, "epub", built.Bytes)
		if err != nil {
			return results, err
		}

		logx.Infof("%s: готово, %s, %s", build.Display(volume), HumanSize(len(built.Bytes)), time.Since(started).Round(time.Second))
		results = append(results, Result{
			Label:    volume.Label,
			Parent:   volume.Parent,
			Number:   volume.Number,
			Chapters: len(volume.Chapters),
			Path:     path,
			Size:     len(built.Bytes),
			Warnings: built.Warnings,
			Duration: time.Since(started),
		})
		if opts.OnVolume != nil {
			opts.OnVolume(len(results), len(planned), results[len(results)-1])
		}
	}
	return results, nil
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
	for index, volume := range planned {
		if err := ctx.Err(); err != nil {
			return results, err
		}
		started := time.Now()
		if opts.OnUnit != nil {
			opts.OnUnit(index+1, len(planned), volume)
		}
		label := build.Display(volume)
		logx.Infof("%s: сборка, глав %d", label, len(volume.Chapters))

		path, err := targetPath(opts, volume, format)
		if err != nil {
			return results, err
		}
		built, err := build.BuildComicVolume(ctx, build.VolumeOptions{
			Source:    manga,
			Title:     opts.Title,
			Volume:    volume,
			CoverURL:  opts.Covers[volume.Label],
			Path:      path,
			Progress:  progress,
			Format:    format,
			OnChapter: opts.OnChapter,
			OnBytes:   opts.OnBytes,
		})
		if err != nil {
			return results, fmt.Errorf("%s: %w", label, err)
		}

		logx.Infof("%s: готово, глав %d, страниц %d, %s", label, built.Chapters, built.Pages, HumanSize(int(built.Size)))
		results = append(results, Result{
			Label:    volume.Label,
			Parent:   volume.Parent,
			Number:   volume.Number,
			Chapters: built.Chapters,
			Pages:    built.Pages,
			Path:     path,
			Size:     int(built.Size),
			Duration: time.Since(started),
		})
		if opts.OnVolume != nil {
			opts.OnVolume(len(results), len(planned), results[len(results)-1])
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
func targetPath(opts Options, volume build.Volume, format string) (string, error) {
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

func writeFile(opts Options, volume build.Volume, format string, data []byte) (string, error) {
	path, err := targetPath(opts, volume, format)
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
