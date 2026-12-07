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
	Format        string
	OutDir        string
	IncludeImages bool
	Progress      func(format string, args ...any)
	// OnVolume reports a finished file, so a progress view can show how far the title has got.
	OnVolume func(done, total int, result Result)
	// OnChapter reports the chapter being built inside the current volume.
	OnChapter func(done, total int)
}

// Result is one written file.
type Result struct {
	Label    string
	Number   int
	Chapters int
	Pages    int
	Path     string
	Size     int
	Warnings []string
	Duration time.Duration
}

// Units turns the selected volumes into the units that become files: the layout decides whether a
// volume, a chapter or the whole title is one file.
func Units(opts Options) []build.Volume {
	switch opts.Layout {
	case build.LayoutSingle:
		all := make([]source.Chapter, 0, 256)
		for _, volume := range opts.Volumes {
			all = append(all, volume.Chapters...)
		}
		return []build.Volume{{Label: "single", Display: opts.Title.Title, Chapters: all}}
	case build.LayoutChapters:
		units := make([]build.Volume, 0, 128)
		for _, volume := range opts.Volumes {
			for _, chapter := range volume.Chapters {
				units = append(units, build.Volume{
					Label:    chapter.DisplayTitle,
					Display:  chapter.DisplayTitle,
					Chapters: []source.Chapter{chapter},
				})
			}
		}
		return units
	default:
		return opts.Volumes
	}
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

	planned := Units(opts)
	results := make([]Result, 0, len(planned))
	for _, volume := range planned {
		if err := ctx.Err(); err != nil {
			return results, err
		}
		started := time.Now()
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
	planned := Units(opts)
	results := make([]Result, 0, len(planned))
	for _, volume := range planned {
		if err := ctx.Err(); err != nil {
			return results, err
		}
		started := time.Now()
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
		})
		if err != nil {
			return results, fmt.Errorf("%s: %w", label, err)
		}

		logx.Infof("%s: готово, глав %d, страниц %d, %s", label, built.Chapters, built.Pages, HumanSize(int(built.Size)))
		results = append(results, Result{
			Label:    volume.Label,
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

// targetPath decides where a file goes and creates the folders. A title owns one folder: the whole
// book, one file per volume or one file per chapter all live in it.
func targetPath(opts Options, volume build.Volume, format string) (string, error) {
	dir := TitleDir(opts)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	name := SafeName(opts.Title.Title) + "." + format
	if opts.Layout != build.LayoutSingle {
		name = VolumeDirName(volume) + "." + format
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

// VolumeDirName is the folder name of a volume in the output directory.
func VolumeDirName(volume build.Volume) string {
	if volume.Display != "" {
		return SafeName(volume.Display)
	}
	if volume.Number > 0 {
		return fmt.Sprintf("Том %02d", volume.Number)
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
