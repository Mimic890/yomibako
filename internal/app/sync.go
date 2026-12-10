package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/Mimic890/yomibako/internal/build"
	"github.com/Mimic890/yomibako/internal/check"
	"github.com/Mimic890/yomibako/internal/state"
)

// SyncTitle is one title seen from three sides: the site, the state file and the disk. Each list is
// exactly the work that has to happen for the three to agree.
type SyncTitle struct {
	Title state.Title
	// Site is what the source lists now.
	Site []build.Volume
	// SiteChapters is how many chapters that adds up to.
	SiteChapters int
	// Recorded is how many files the state claims, OnDisk how many of them are really there.
	Recorded int
	OnDisk   int
	// Missing are records whose file is gone.
	Missing []state.Volume
	// Adoptable are files on disk that look like a volume of this title but are not recorded.
	Adoptable []state.Volume
	// Orphans are files on disk that match nothing.
	Orphans []string
	// Something new on the site.
	New   []build.Volume
	Grown []check.Update
	// Err is why the site half is empty, if it is.
	Err error
}

// Clean reports whether the database agrees with the site: nothing new there and nothing on disk
// that the database does not know about.
func (s SyncTitle) Clean() bool {
	return s.Err == nil && len(s.Adoptable) == 0 && len(s.New) == 0 && len(s.Grown) == 0
}

// HasWork reports whether fixing the title would change the database. A file that is gone is not
// work: local files are a cache, the database is what counts.
func (s SyncTitle) HasWork() bool {
	return len(s.Adoptable) > 0
}

// Sync compares every tracked title with its source and with the disk.
func (a *App) Sync(ctx context.Context) []SyncTitle {
	a.ReloadCookies()
	out := make([]SyncTitle, 0, len(a.State.Titles))
	for _, title := range a.State.Titles {
		out = append(out, a.syncTitle(ctx, title))
		if err := ctx.Err(); err != nil {
			break
		}
	}
	return out
}

func (a *App) syncTitle(ctx context.Context, title state.Title) SyncTitle {
	report := SyncTitle{Title: title, Recorded: len(title.Volumes)}

	if src, ok := a.Registry.ByName(title.Source); ok {
		// Refresh the card first: the site knows the name and the status, the database knows what
		// has been downloaded.
		if tracked := a.State.Find(title.Source, title.Slug); tracked != nil {
			if _, err := a.Refresh(ctx, src, tracked); err == nil {
				title = *tracked
			}
		}
		chapters, err := src.Chapters(ctx, title.Slug)
		if err != nil {
			report.Err = err
		} else if volumes, err := build.PlanVolumes(src.Kind(), chapters); err != nil {
			report.Err = err
		} else {
			report.Site = volumes
			for _, volume := range volumes {
				report.SiteChapters += len(volume.Chapters)
			}
		}
	} else {
		report.Err = fmt.Errorf("источник %q не настроен", title.Source)
	}

	onDisk := make(map[string]bool)
	for _, volume := range title.Volumes {
		path := volume.File
		if !filepath.IsAbs(path) {
			path = filepath.Join(title.Dir, path)
		}
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			report.OnDisk++
			onDisk[filepath.Clean(path)] = true
			continue
		}
		report.Missing = append(report.Missing, volume)
	}

	for _, file := range filesUnder(title.Dir) {
		if onDisk[filepath.Clean(file)] {
			continue
		}
		label := volumeLabelFromFile(file)
		if label != "" && report.Site != nil {
			if volume, ok := siteVolume(report.Site, label); ok {
				report.Adoptable = append(report.Adoptable, state.Volume{
					Label:    volume.Label,
					Number:   volume.Number,
					Chapters: len(volume.Chapters),
					File:     relativeTo(title.Dir, file),
				})
				continue
			}
		}
		report.Orphans = append(report.Orphans, relativeTo(title.Dir, file))
	}

	for _, volume := range report.Site {
		have, known := title.Downloaded(volume.Label)
		switch {
		case !known:
			report.New = append(report.New, volume)
		case have < len(volume.Chapters):
			report.Grown = append(report.Grown, check.Update{Label: volume.Label, Have: have, Site: len(volume.Chapters)})
		}
	}
	return report
}

// Apply writes what the comparison found back into the state. Local files are only a cache, so a
// record never disappears because its file is gone: only files that are clearly a volume of the
// title are adopted.
func (a *App) Apply(report SyncTitle) {
	entry := a.State.Find(report.Title.Source, report.Title.Slug)
	if entry == nil {
		return
	}
	for _, adopt := range report.Adoptable {
		entry.SetVolume(adopt)
	}
	_ = a.Save()
}

// filesUnder lists the book files of a title folder.
func filesUnder(dir string) []string {
	if dir == "" {
		return nil
	}
	var out []string
	_ = filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return nil
		}
		switch strings.ToLower(filepath.Ext(path)) {
		case ".epub", ".cbz":
			out = append(out, path)
		}
		return nil
	})
	sort.Strings(out)
	return out
}

// volumeLabelFromFile reads "Том 03.epub" or "Tом 3/Том 3.cbz" as volume 3. Anything else has no
// label, and is reported as an unknown file instead of being adopted blindly.
func volumeLabelFromFile(path string) string {
	base := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	lower := strings.ToLower(strings.TrimSpace(base))
	for _, prefix := range []string{"том ", "том"} {
		if strings.HasPrefix(lower, prefix) {
			rest := strings.TrimSpace(lower[len(prefix):])
			if number, err := strconv.Atoi(rest); err == nil && number > 0 {
				return strconv.Itoa(number)
			}
		}
	}
	return ""
}

func siteVolume(volumes []build.Volume, label string) (build.Volume, bool) {
	for _, volume := range volumes {
		if volume.Label == label {
			return volume, true
		}
	}
	return build.Volume{}, false
}
