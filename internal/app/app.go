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
	application := &App{Config: cfg, Registry: registry, State: st}
	for _, src := range registry.All() {
		registry.SetSourceCookies(src.Name(), application.sourceHeader(src.Name()))
	}
	// A source that solves its own gate keeps the trust cookies it gets; without this the work dies
	// with the process and the next run starts from the challenge again.
	registry.SetCookieSaver(application.persistCookies)
	return application, nil
}

// Save writes the state file.
func (a *App) Save() error { return a.State.Save(a.Config.StatePath()) }

// Init creates the project directory with an example config, a cookies folder and an empty state.
func Init(dir string) (string, error) {
	home, err := config.Dir(dir)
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

// PlanFor reads the volumes of a tracked title given by link or by name.
func (a *App) PlanFor(ctx context.Context, input string) (source.Source, source.Title, []build.Volume, error) {
	a.ReloadCookies()
	tracked, src, err := a.Tracked(input)
	if err != nil {
		return nil, source.Title{}, nil, err
	}
	title, err := src.Title(ctx, tracked.Slug)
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
	a.ReloadCookies()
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

// validLayout reports whether a layout name is one the builder knows for this kind. A novel is
// always stored by volumes: a chapter file would repeat the book's front matter in every file.
func validLayout(kind source.Kind, layout string) bool {
	allowed := build.Layouts
	if kind != source.KindManga {
		allowed = build.VolumeLayouts
	}
	for _, known := range allowed {
		if layout == known {
			return true
		}
	}
	return false
}

// LayoutsFor lists the layouts offered for a kind, in menu order.
func LayoutsFor(kind source.Kind) []string {
	if kind == source.KindManga {
		return build.Layouts
	}
	return build.VolumeLayouts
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

// Info is what adding a title produces: the card, its volumes and what the state already knows.
type Info struct {
	SourceName string
	Title      source.Title
	Kind       source.Kind
	Volumes    []build.Volume
	Layout     string
	Format     string
	// Known is how many volumes the state already holds for this title.
	Known int
}

// Add reads a title and records it in the state file. Nothing is downloaded: the download command
// decides the layout and the format later.
func (a *App) Add(ctx context.Context, link string) (Info, error) {
	src, title, volumes, err := a.Plan(ctx, link)
	if err != nil {
		return Info{}, err
	}
	entry := a.State.Upsert(state.Title{
		Source: src.Name(),
		Slug:   title.Slug,
		Name:   title.Title,
		Kind:   string(src.Kind()),
		Status: title.Status,
	})
	if err := a.Save(); err != nil {
		return Info{}, err
	}
	return Info{
		SourceName: src.Name(),
		Title:      title,
		Kind:       src.Kind(),
		Volumes:    volumes,
		Layout:     entry.Layout,
		Format:     entry.Format,
		Known:      len(entry.Volumes),
	}, nil
}

// Tracked finds a title in the state by link or by name.
func (a *App) Tracked(input string) (*state.Title, source.Source, error) {
	if src, slug, err := a.Registry.Resolve(input); err == nil {
		if found := a.State.Find(src.Name(), slug); found != nil {
			return found, src, nil
		}
		return nil, src, fmt.Errorf("%s нет в state.json: сначала yomibako add <ссылка>", input)
	}

	needle := strings.ToLower(strings.TrimSpace(input))
	var partial *state.Title
	for i := range a.State.Titles {
		title := &a.State.Titles[i]
		if strings.ToLower(title.Name) == needle || strings.EqualFold(title.Slug, needle) {
			partial = title
			break
		}
		if partial == nil && strings.Contains(strings.ToLower(title.Name), needle) {
			partial = title
		}
	}
	if partial == nil {
		return nil, nil, fmt.Errorf("не нашёл %q в state.json: yomibako add <ссылка>", input)
	}
	src, ok := a.Registry.ByName(partial.Source)
	if !ok {
		return nil, nil, fmt.Errorf("источник %q не настроен", partial.Source)
	}
	return partial, src, nil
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
	OnUnit    func(index, total int, volume build.Volume)
	OnBytes   func(bytes int)
	OnVolume  func(done, total int, result pipeline.Result)
}

// Download builds the selected volumes in the chosen layout and records them in the state file.
func (a *App) Download(ctx context.Context, opts DownloadOptions) ([]pipeline.Result, error) {
	a.ReloadCookies()
	tracked, src, err := a.Tracked(opts.Link)
	if err != nil {
		return nil, err
	}
	title, err := src.Title(ctx, tracked.Slug)
	if err != nil {
		return nil, err
	}
	// The site is the source of truth for the card: refresh it before touching the files.
	tracked.Name = title.Title
	if title.Status != "" {
		tracked.Status = title.Status
	}
	_ = a.Save()
	chapters, err := src.Chapters(ctx, title.Slug)
	if err != nil {
		return nil, err
	}
	volumes, err := build.PlanVolumes(src.Kind(), chapters)
	if err != nil {
		return nil, err
	}
	selected, err := Select(volumes, opts.Volumes, opts.All)
	if err != nil {
		return nil, err
	}

	layout := firstNonEmpty(opts.Layout, tracked.Layout, DefaultLayout(src.Kind()))
	if !validLayout(src.Kind(), layout) {
		return nil, fmt.Errorf("раскладка %q не подходит для %s: %s", layout, src.Kind(), strings.Join(build.VolumeLayouts, ", "))
	}
	format := firstNonEmpty(opts.Format, tracked.Format, DefaultFormat(src.Kind()))
	if !validFormat(src.Kind(), format) {
		return nil, fmt.Errorf("формат %q не подходит для %s: %s", format, src.Kind(), strings.Join(build.Formats(src.Kind()), ", "))
	}

	prepared := pipeline.Expand(pipeline.Options{Title: title, Volumes: selected, Layout: layout})
	if !opts.Force {
		pending := make([]build.Volume, 0, len(prepared))
		for _, unit := range prepared {
			if a.Built(tracked, unit.Label) {
				continue
			}
			pending = append(pending, unit)
		}
		prepared = pending
		if len(prepared) == 0 {
			return nil, fmt.Errorf("всё выбранное уже скачано и лежит на диске - пересобрать можно с --force")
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
		Units:         prepared,
		Covers:        covers,
		Layout:        layout,
		Format:        format,
		OutDir:        a.Config.OutPath(),
		IncludeImages: a.Config.ImagesEnabled() && !opts.NoImages,
		Progress:      opts.Progress,
		OnChapter:     opts.OnChapter,
		OnUnit:        opts.OnUnit,
		OnBytes:       opts.OnBytes,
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

// Built says whether a volume needs no work: the state has a record for it and the file that record
// points at is still on the disk. The state is the truth for what was downloaded and for the new
// chapters check, but a file the user moved to the server and deleted locally has to be rebuilt,
// otherwise "already downloaded" is a lie the disk flatly contradicts.
func (a *App) Built(title *state.Title, label string) bool {
	volume, recorded := title.Volume(label)
	if !recorded {
		return false
	}
	if volume.File == "" {
		return false
	}
	path := volume.File
	if !filepath.IsAbs(path) {
		dir := title.Dir
		if dir == "" {
			dir = filepath.Join(a.Config.OutPath(), pipeline.SafeName(title.Name))
		}
		path = filepath.Join(dir, volume.File)
	}
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// firstNonEmpty returns the first value that is not blank.
func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

// record writes one finished file into the state and saves the file, so an interrupted run keeps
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
		Volume:   result.Parent,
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

// Refresh updates the stored card of a title from the site: its name and its status. The database
// stays the source of truth for what is downloaded; the site is the source of truth for what the
// title is and whether it is finished.
func (a *App) Refresh(ctx context.Context, src source.Source, title *state.Title) (source.Title, error) {
	fresh, err := src.Title(ctx, title.Slug)
	if err != nil {
		return source.Title{}, err
	}
	changed := false
	if fresh.Title != "" && fresh.Title != title.Name {
		title.Name = fresh.Title
		changed = true
	}
	if fresh.Status != "" && fresh.Status != title.Status {
		title.Status = fresh.Status
		changed = true
	}
	if changed {
		_ = a.Save()
	}
	return fresh, nil
}

// Reports checks every tracked title. The source is looked up by name; a title whose source is not
// registered is reported as an error instead of being skipped silently.
func (a *App) Reports(ctx context.Context) []check.Report {
	a.ReloadCookies()
	reports := make([]check.Report, 0, len(a.State.Titles))
	for _, title := range a.State.Titles {
		src, ok := a.Registry.ByName(title.Source)
		if !ok {
			reports = append(reports, check.Report{Title: title, Err: fmt.Errorf("источник %q не настроен", title.Source)})
			continue
		}
		if tracked := a.State.Find(title.Source, title.Slug); tracked != nil {
			_, _ = a.Refresh(ctx, src, tracked)
			title = *tracked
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

// Cookies lists the sources with the cookies they have. Cookies come from every file of the folder,
// not from one file per source: the utility reads whatever is there.
func (a *App) Cookies() []CookieInfo {
	infos := make([]CookieInfo, 0, 8)
	for _, src := range a.Registry.All() {
		header := a.sourceHeader(src.Name())
		count, names := cookies.Summary(header)
		infos = append(infos, CookieInfo{
			Name:    src.Name(),
			Label:   a.Registry.Label(src.Name()),
			Host:    a.Registry.Host(src.Name()),
			File:    a.Config.CookieFile(src.Name()),
			Cookies: count,
			Names:   names,
		})
	}
	return infos
}

// SetCookie normalizes a pasted header or an exported cookies.txt and stores it in the folder. The
// file is named after the source, but nothing depends on that: every file of the folder is read.
func (a *App) SetCookie(name string, body []byte) (int, error) {
	if _, ok := a.Registry.ByName(name); !ok {
		return 0, fmt.Errorf("неизвестный источник %q", name)
	}
	if _, err := cookies.SaveHeader(a.Config.CookieFile(name), body, a.Registry.Hosts(name)); err != nil {
		return 0, err
	}
	header := a.cookieHeader(name)
	a.Registry.SetSourceCookies(name, header)
	count, _ := cookies.Summary(header)
	return count, nil
}

// ReloadCookies re-reads the cookies folder and hands every source its header again. Cookies are
// read once at Open, so a file the user edits in another terminal used to be ignored until the
// utility restarted and a retry failed the same way in a blink. The folder is the truth.
func (a *App) ReloadCookies() {
	for _, src := range a.Registry.All() {
		a.Registry.SetSourceCookies(src.Name(), a.sourceHeader(src.Name()))
	}
}

// persistCookies writes cookies a source earned itself into its file in the folder. The write is a
// merge, so trust cookies are added or refreshed and the login session stays where it was.
func (a *App) persistCookies(name, header string) {
	if strings.TrimSpace(header) == "" {
		return
	}
	_, _ = cookies.SaveHeader(a.Config.CookieFile(name), []byte(header), a.Registry.Hosts(name))
}

// cookieHeader is what the source gets after the whole folder has been read.
func (a *App) cookieHeader(name string) string { return a.sourceHeader(name) }

// sourceHeader is the Cookie header one source gets: the cookies of its hosts from a browser
// export, plus the files without domains that belong to it by name or to no source at all.
func (a *App) sourceHeader(name string) string {
	dir := cookies.LoadDir(a.Config.CookiesPath())
	parts := []string{dir.HostHeader(a.Registry.Hosts(name))}
	for _, file := range dir.RawFiles() {
		if owner := a.cookieFileOwner(file.Name); owner == "" || owner == name {
			parts = append(parts, file.Header)
		}
	}
	return cookies.Combine(parts...)
}

// cookieFileOwner reads a file name: "com-x.txt" belongs to Com-X, while "cookies.txt" belongs to
// nobody and therefore applies to every source.
func (a *App) cookieFileOwner(file string) string {
	base := cookieTag(file)
	if base == "" {
		return ""
	}
	for _, src := range a.Registry.All() {
		for _, tag := range a.cookieTags(src.Name()) {
			if base == tag || strings.Contains(base, tag) || (len(base) >= 4 && strings.Contains(tag, base)) {
				return src.Name()
			}
		}
	}
	return ""
}

// cookieTags are the names a file may carry to belong to a source: the source name, its host and
// the first label of the host.
func (a *App) cookieTags(name string) []string {
	tags := []string{cookieTag(name)}
	host := a.Registry.Host(name)
	if host != "" {
		tags = append(tags, cookieTag(host))
		if first := strings.Split(host, ".")[0]; first != "" {
			tags = append(tags, cookieTag(first))
		}
	}
	out := tags[:0]
	for _, tag := range tags {
		if tag != "" {
			out = append(out, tag)
		}
	}
	return out
}

// cookieTag turns a file name or host into a comparable tag: lower case, no extension, letters and
// digits only.
func cookieTag(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	value = filepath.Base(value)
	value = strings.TrimSuffix(value, filepath.Ext(value))
	var out strings.Builder
	for _, r := range value {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r >= 'а' && r <= 'я', r == 'ё':
			out.WriteRune(r)
		default:
			out.WriteRune('-')
		}
	}
	return strings.Trim(out.String(), "-")
}

// CookieFiles lists the files of the cookies folder, whatever they are called.
func (a *App) CookieFiles() []string {
	return cookies.LoadDir(a.Config.CookiesPath()).Files()
}

// ClearCookie removes the cookies of one source: its own file goes away, and whatever other files
// in the folder still match the source are applied instead.
func (a *App) ClearCookie(name string) error {
	if _, ok := a.Registry.ByName(name); !ok {
		return fmt.Errorf("неизвестный источник %q", name)
	}
	err := os.Remove(a.Config.CookieFile(name))
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	a.Registry.SetSourceCookies(name, a.cookieHeader(name))
	return nil
}

// Forget drops a title from the state file. The downloaded files are left alone.
func (a *App) Forget(sourceName, slug string) bool {
	if slug == "" {
		return false
	}
	return a.State.Remove(sourceName, slug)
}
