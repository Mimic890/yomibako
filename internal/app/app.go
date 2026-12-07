// Package app wires the pieces together: configuration, sources, state and the build pipeline.
// Both the command line and the interactive menu talk to this package, so the two stay in step.
package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Mimic890/yomibako/internal/build"
	"github.com/Mimic890/yomibako/internal/check"
	"github.com/Mimic890/yomibako/internal/config"
	"github.com/Mimic890/yomibako/internal/cookies"
	"github.com/Mimic890/yomibako/internal/pipeline"
	"github.com/Mimic890/yomibako/internal/source"
	"github.com/Mimic890/yomibako/internal/sources"
	"github.com/Mimic890/yomibako/internal/state"
)

// App is an opened project directory.
type App struct {
	Config   config.Config
	Registry *sources.Registry
	State    *state.State
}

// Open loads the config, the cookies and the state of a project directory.
func Open(dir string) (*App, error) {
	home, err := config.Home(dir)
	if err != nil {
		return nil, err
	}
	cfg, err := config.Load(home)
	if err != nil {
		return nil, err
	}
	st, err := state.Load(cfg.StatePath())
	if err != nil {
		return nil, err
	}

	registry := sources.New(cfg)
	for _, src := range registry.All() {
		header := cookies.LoadHeader(cfg.CookieFile(src.Name()))
		registry.SetSourceCookies(src.Name(), header)
	}
	return &App{Config: cfg, Registry: registry, State: st}, nil
}

// Save writes the state file.
func (a *App) Save() error { return a.State.Save(a.Config.StatePath()) }

// Init creates the project directory with an example config, a cookies folder and an empty state.
func Init(dir string) (string, error) {
	home, err := config.Home(dir)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Join(home, config.CookiesDir), 0o755); err != nil {
		return "", err
	}
	path := filepath.Join(home, config.ConfigFile)
	if _, err := os.Stat(path); os.IsNotExist(err) {
		if err := os.WriteFile(path, []byte(config.Example()), 0o644); err != nil {
			return "", err
		}
	}
	cfg, err := config.Load(home)
	if err != nil {
		return "", err
	}
	st, err := state.Load(cfg.StatePath())
	if err != nil {
		return "", err
	}
	if err := st.Save(cfg.StatePath()); err != nil {
		return "", err
	}
	return home, nil
}

// Source resolves a source by its name.
func (a *App) Source(name string) (source.Source, bool) { return a.Registry.ByName(name) }

// Plan reads a link and returns the title with its volumes in reading order.
func (a *App) Plan(ctx context.Context, link string) (source.Source, source.Title, []build.Volume, error) {
	src, title, err := a.Title(ctx, link)
	if err != nil {
		return nil, source.Title{}, nil, err
	}
	chapters, err := src.Chapters(ctx, title.Slug)
	if err != nil {
		return nil, source.Title{}, nil, err
	}
	volumes, err := build.PlanVolumes(src.Kind(), chapters)
	if err != nil {
		return nil, source.Title{}, nil, err
	}
	return src, title, volumes, nil
}

// Title resolves a link to the source serving it and its title card.
func (a *App) Title(ctx context.Context, link string) (source.Source, source.Title, error) {
	src, slug, err := a.Registry.Resolve(link)
	if err != nil {
		return nil, source.Title{}, err
	}
	title, err := src.Title(ctx, slug)
	if err != nil {
		return nil, source.Title{}, err
	}
	return src, title, nil
}

// DefaultLayout is how a title of this kind is stored unless asked otherwise.
func DefaultLayout(kind source.Kind) string { return build.LayoutVolumes }

// DefaultFormat is the file a source of this kind produces.
func DefaultFormat(kind source.Kind) string {
	if kind == source.KindManga {
		return build.FormatCBZ
	}
	return "epub"
}

// validLayout reports whether a layout name is one the builder knows.
func validLayout(layout string) bool {
	for _, known := range build.Layouts {
		if layout == known {
			return true
		}
	}
	return false
}

// validFormat reports whether a source kind can be written in a format: a novel needs a text
// container, a comic can be either an archive of pages or the same pages as XHTML.
func validFormat(kind source.Kind, format string) bool {
	for _, known := range build.Formats(kind) {
		if format == known {
			return true
		}
	}
	return false
}

// Select keeps the volumes the user asked for: every one, a list of labels, or a range like 1-5.
func Select(volumes []build.Volume, labels []string, all bool) ([]build.Volume, error) {
	if all || len(labels) == 0 {
		return volumes, nil
	}
	wanted := map[string]bool{}
	for _, value := range labels {
		for _, part := range strings.Split(value, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			if from, to, ok := cutDash(part); ok {
				for number := from; number <= to; number++ {
					wanted[strconv.Itoa(number)] = true
				}
				continue
			}
			wanted[part] = true
		}
	}

	selected := make([]build.Volume, 0, len(wanted))
	found := map[string]bool{}
	for _, volume := range volumes {
		if wanted[volume.Label] {
			selected = append(selected, volume)
			found[volume.Label] = true
		}
	}
	var missing []string
	for label := range wanted {
		if !found[label] {
			missing = append(missing, label)
		}
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("нет таких томов: %s", strings.Join(missing, ", "))
	}
	if len(selected) == 0 {
		return nil, fmt.Errorf("не выбрано ни одного тома")
	}
	return selected, nil
}

// cutDash reads a "1-5" range.
func cutDash(value string) (int, int, bool) {
	left, right, ok := strings.Cut(value, "-")
	if !ok {
		return 0, 0, false
	}
	from, err := strconv.Atoi(strings.TrimSpace(left))
	if err != nil {
		return 0, 0, false
	}
	to, err := strconv.Atoi(strings.TrimSpace(right))
	if err != nil || to < from {
		return 0, 0, false
	}
	return from, to, true
}

// DownloadOptions describes one download.
type DownloadOptions struct {
	Link    string
	Volumes []string
	All     bool
	Layout  string
	Format  string
	// Force rebuilds volumes that are already recorded.
	Force    bool
	NoImages bool

	Progress  func(format string, args ...any)
	OnChapter func(done, total int)
	OnVolume  func(done, total int, result pipeline.Result)
}

// Download builds the selected volumes and records them in the state file.
func (a *App) Download(ctx context.Context, opts DownloadOptions) ([]pipeline.Result, error) {
	src, title, volumes, err := a.Plan(ctx, opts.Link)
	if err != nil {
		return nil, err
	}

	selected, err := Select(volumes, opts.Volumes, opts.All)
	if err != nil {
		return nil, err
	}

	layout := opts.Layout
	if layout == "" {
		layout = DefaultLayout(src.Kind())
	}
	if !validLayout(layout) {
		return nil, fmt.Errorf("раскладка %q не поддерживается: volumes, chapters, single", layout)
	}
	format := opts.Format
	if format == "" {
		format = DefaultFormat(src.Kind())
	}
	if !validFormat(src.Kind(), format) {
		return nil, fmt.Errorf("формат %q не подходит для %s: %s", format, src.Kind(), strings.Join(build.Formats(src.Kind()), ", "))
	}

	recorded := a.State.Find(src.Name(), title.Slug)
	if recorded != nil && !opts.Force {
		skip := make(map[string]bool, len(recorded.Volumes))
		for _, volume := range recorded.Volumes {
			skip[volume.Label] = true
		}
		pending := make([]build.Volume, 0, len(selected))
		for _, volume := range selected {
			if !skip[volume.Label] {
				pending = append(pending, volume)
			}
		}
		selected = pending
		if len(selected) == 0 {
			return nil, fmt.Errorf("всё выбранное уже скачано - пересобрать можно с --force")
		}
	}

	covers := map[string]string{}
	if coverSource, ok := src.(source.CoverSource); ok {
		if found, err := coverSource.VolumeCovers(ctx, title.Slug); err == nil {
			covers = found
		}
	}

	runOpts := pipeline.Options{
		Source:        src,
		Title:         title,
		Volumes:       selected,
		Covers:        covers,
		Layout:        layout,
		Format:        format,
		OutDir:        a.Config.OutPath(),
		IncludeImages: a.Config.ImagesEnabled() && !opts.NoImages,
		Progress:      opts.Progress,
		OnChapter:     opts.OnChapter,
		OnVolume: func(done, total int, result pipeline.Result) {
			a.record(src, title, layout, format, result)
			if opts.OnVolume != nil {
				opts.OnVolume(done, total, result)
			}
		},
	}
	if err := os.MkdirAll(a.Config.OutPath(), 0o755); err != nil {
		return nil, err
	}
	return pipeline.Run(ctx, runOpts)
}

// record writes one finished volume into the state and saves the file, so an interrupted run keeps
// everything it already built.
func (a *App) record(src source.Source, title source.Title, layout, format string, result pipeline.Result) {
	dir := filepath.Join(a.Config.OutPath(), pipeline.SafeName(title.Title))
	entry := a.State.Upsert(state.Title{
		Source: src.Name(),
		Slug:   title.Slug,
		Name:   title.Title,
		Kind:   string(src.Kind()),
		Status: title.Status,
		Layout: layout,
		Format: format,
		Dir:    dir,
	})
	entry.SetVolume(state.Volume{
		Label:    result.Label,
		Number:   result.Number,
		Chapters: result.Chapters,
		File:     relativeTo(dir, result.Path),
		Size:     int64(result.Size),
	})
	entry.CheckedAt = time.Now().UTC().Format(time.RFC3339)
	_ = a.Save()
}

// relativeTo shortens a path to the title folder when the file is inside it.
func relativeTo(dir, path string) string {
	rel, err := filepath.Rel(dir, path)
	if err != nil || strings.HasPrefix(rel, "..") {
		return path
	}
	return rel
}

// Reports checks every tracked title. The source is looked up by name; a title whose source is not
// registered is reported as an error instead of being skipped silently.
func (a *App) Reports(ctx context.Context) []check.Report {
	reports := make([]check.Report, 0, len(a.State.Titles))
	for _, title := range a.State.Titles {
		src, ok := a.Registry.ByName(title.Source)
		if !ok {
			reports = append(reports, check.Report{Title: title, Err: fmt.Errorf("источник %q не настроен", title.Source)})
			continue
		}
		reports = append(reports, check.Check(ctx, src, title))
		if err := ctx.Err(); err != nil {
			break
		}
	}
	return reports
}

// CookieInfo is the cookie state of one source.
type CookieInfo struct {
	Name    string
	Label   string
	Host    string
	File    string
	Cookies int
	Names   []string
}

// Cookies lists the sources with the cookies they have.
func (a *App) Cookies() []CookieInfo {
	infos := make([]CookieInfo, 0, 8)
	for _, src := range a.Registry.All() {
		file := a.Config.CookieFile(src.Name())
		header := cookies.LoadHeader(file)
		count, names := cookies.Summary(header)
		infos = append(infos, CookieInfo{
			Name:    src.Name(),
			Label:   a.Registry.Label(src.Name()),
			Host:    a.Registry.Host(src.Name()),
			File:    file,
			Cookies: count,
			Names:   names,
		})
	}
	return infos
}

// SetCookie normalizes a pasted header or an exported cookies.txt and stores it for one source.
func (a *App) SetCookie(name string, body []byte) (int, error) {
	if _, ok := a.Registry.ByName(name); !ok {
		return 0, fmt.Errorf("неизвестный источник %q", name)
	}
	file := a.Config.CookieFile(name)
	header, err := cookies.SaveHeader(file, body, a.Registry.Hosts(name))
	if err != nil {
		return 0, err
	}
	a.Registry.SetSourceCookies(name, header)
	count, _ := cookies.Summary(header)
	return count, nil
}

// ClearCookie removes the cookies of one source.
func (a *App) ClearCookie(name string) error {
	if _, ok := a.Registry.ByName(name); !ok {
		return fmt.Errorf("неизвестный источник %q", name)
	}
	a.Registry.SetSourceCookies(name, "")
	err := os.Remove(a.Config.CookieFile(name))
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// Forget drops a title from the state file. The downloaded files are left alone.
func (a *App) Forget(sourceName, slug string) bool {
	if slug == "" {
		return false
	}
	return a.State.Remove(sourceName, slug)
}
