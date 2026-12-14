// Package check compares a tracked title with its source: which volumes are new, and which of the
// downloaded volumes have grown since they were built.
//
// The check works from the state file alone, so it answers "is there something new" without the
// downloaded files being present.
package check

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Mimic890/yomibako/internal/build"
	"github.com/Mimic890/yomibako/internal/source"
	"github.com/Mimic890/yomibako/internal/state"
)

// Update describes a recorded volume that has more chapters on the site.
type Update struct {
	Label string
	Have  int
	Site  int
	// Missing is how many chapters of the volume are not inside the file yet.
	Missing int
	// Changed lists the chapters that are inside the file but whose text the site has replaced: the
	// translation was re-released or the chapter was edited. The count alone would say "nothing new".
	Changed []source.Chapter
}

// Report is the result for one title.
type Report struct {
	Title  state.Title
	Source source.Source
	New    []build.Volume
	// Site is how many volumes the source has in total, for a summary line.
	Site    int
	Updated []Update
	// Skipped is why the title was not asked at all, for example that it is finished.
	Skipped string
	Err     error
}

// Check inspects one tracked title.
func Check(ctx context.Context, src source.Source, title state.Title) Report {
	chapters, err := src.Chapters(ctx, title.Slug)
	if err != nil {
		return Report{Title: title, Source: src, Err: err}
	}
	volumes, err := build.PlanVolumes(src.Kind(), chapters)
	if err != nil {
		return Report{Title: title, Source: src, Err: err}
	}
	return FromVolumes(src, title, volumes)
}

// FromVolumes builds the report out of volumes that are already known, without asking the site
// again: after a download the news list has to be refreshed, and the volumes the title was just
// planned from are exactly what the site said a moment ago.
func FromVolumes(src source.Source, title state.Title, volumes []build.Volume) Report {
	report := Report{Title: title, Source: src, Site: len(volumes)}
	for _, volume := range volumes {
		if !Recorded(title, volume) {
			report.New = append(report.New, volume)
			continue
		}
		missing := Missing(title, volume)
		changed := Changed(title, volume)
		if len(missing) == 0 && len(changed) == 0 {
			continue
		}
		report.Updated = append(report.Updated, Update{
			Label:   volume.Label,
			Have:    len(volume.Chapters) - len(missing),
			Site:    len(volume.Chapters),
			Missing: len(missing),
			Changed: changed,
		})
	}
	return report
}

// recordedLabel is the label a volume is stored under: in a one-file-per-chapter layout every
// chapter file carries its own label and its volume in Volume, while a whole title in one file
// lives under "single" whatever volumes the site lists.
func recordedLabel(layout, label string) string {
	if layout == build.LayoutSingle {
		return "single"
	}
	return label
}

// Recorded says whether the state has any file for a volume.
func Recorded(title state.Title, volume build.Volume) bool {
	return len(title.Entries(recordedLabel(title.Layout, volume.Label))) > 0
}

// Missing lists the chapters of a volume that are not inside the recorded files yet. An old record
// that only counted chapters cannot say which ones it holds, so everything after the count is
// taken as missing; the caller rebuilds such a file instead of appending to it.
func Missing(title state.Title, volume build.Volume) []source.Chapter {
	label := recordedLabel(title.Layout, volume.Label)
	ids, known := title.ChapterIDs(label)
	if !known {
		have, recorded := title.Downloaded(label)
		if !recorded || have >= len(volume.Chapters) {
			return nil
		}
		return volume.Chapters[have:]
	}
	out := make([]source.Chapter, 0, 4)
	for _, chapter := range volume.Chapters {
		if ids[build.ChapterKey(chapter)] {
			continue
		}
		out = append(out, chapter)
	}
	return out
}

// Changed lists the chapters already inside a recorded volume whose text the site has replaced
// since the file was written. A record without dates cannot tell - an older version did not store
// them - and then nothing is reported, which is the honest answer: the file has to be rebuilt once
// for the comparison to start working.
func Changed(title state.Title, volume build.Volume) []source.Chapter {
	recorded := title.ChapterDates(recordedLabel(title.Layout, volume.Label))
	if len(recorded) == 0 {
		return nil
	}
	changed := make([]source.Chapter, 0, 4)
	for _, chapter := range volume.Chapters {
		if chapter.Updated.IsZero() {
			continue
		}
		at, known := recorded[build.ChapterKey(chapter)]
		if !known {
			continue
		}
		was, err := time.Parse(time.RFC3339, at)
		if err != nil {
			continue
		}
		if chapter.Updated.After(was) {
			changed = append(changed, chapter)
		}
	}
	return changed
}

// Known says whether the state knows which chapters a volume holds. A record written by an older
// version only knows how many, and a file like that must be rebuilt rather than appended to.
func Known(title state.Title, volume build.Volume) bool {
	_, known := title.ChapterIDs(recordedLabel(title.Layout, volume.Label))
	return known
}

// HasNews reports whether the title has anything not downloaded yet.
func (r Report) HasNews() bool {
	return len(r.New) > 0 || len(r.Updated) > 0
}

// NewsLabels lists the volumes that are new or have grown: what a download of the news picks.
func (r Report) NewsLabels() []string {
	labels := make([]string, 0, len(r.New)+len(r.Updated))
	for _, volume := range r.New {
		labels = append(labels, volume.Label)
	}
	for _, update := range r.Updated {
		labels = append(labels, update.Label)
	}
	return labels
}

// Summary is a one-line description of what is new, empty when nothing is.
func (r Report) Summary() string {
	if r.Err != nil {
		return "ошибка: " + r.Err.Error()
	}
	if r.Skipped != "" {
		return r.Skipped
	}
	if !r.HasNews() {
		return "нового нет"
	}
	out := ""
	if len(r.New) > 0 {
		out += fmt.Sprintf("новых томов: %d (%s)", len(r.New), labels(r.New))
	}
	grown := make([]Update, 0, len(r.Updated))
	edited := make([]Update, 0, len(r.Updated))
	for _, update := range r.Updated {
		if update.Missing > 0 {
			grown = append(grown, update)
		}
		if len(update.Changed) > 0 {
			edited = append(edited, update)
		}
	}
	if len(grown) > 0 {
		if out != "" {
			out += ", "
		}
		out += "выросли: " + grownText(grown)
	}
	if len(edited) > 0 {
		if out != "" {
			out += ", "
		}
		out += "обновился перевод: " + editedText(edited)
	}
	return out
}

func grownText(updates []Update) string {
	out := ""
	for i, update := range updates {
		if i > 0 {
			out += ", "
		}
		out += fmt.Sprintf("%s (%d → %d глав)", build.VolumeTitle(update.Label), update.Have, update.Site)
	}
	return out
}

func editedText(updates []Update) string {
	out := ""
	for i, update := range updates {
		if i > 0 {
			out += ", "
		}
		out += fmt.Sprintf("%s (%d глав)", build.VolumeTitle(update.Label), len(update.Changed))
	}
	return out
}

func labels(volumes []build.Volume) string {
	out := ""
	for i, volume := range volumes {
		if i > 0 {
			out += ", "
		}
		if i == 5 {
			out += fmt.Sprintf("и ещё %d", len(volumes)-i)
			break
		}
		out += volume.Label
	}
	return out
}

// SkipReason says why a title needs no checking, or an empty string when it does. A finished title
// is not asked about at all: the site would answer with the same chapters forever, and every check
// would spend a request on it.
func SkipReason(title state.Title) string {
	if title.Ended != nil {
		if *title.Ended {
			return "завершён, задано вручную"
		}
		return ""
	}
	if Finished(title.Status) {
		return "завершён"
	}
	return ""
}

// StatusText is what the screens show for a title: the verdict and who made it, because a finished
// title silently skipped would look like a bug.
func StatusText(title state.Title) string {
	if title.Ended != nil {
		if *title.Ended {
			return "завершён, задано вручную"
		}
		return "выходит, задано вручную"
	}
	if strings.TrimSpace(title.Status) == "" {
		return "неизвестно"
	}
	if Finished(title.Status) {
		return "завершён (" + title.Status + ")"
	}
	return "выходит (" + title.Status + ")"
}

// Ended reports whether a title is finished, taking the user's own verdict over the site's.
func Ended(title state.Title) bool {
	return SkipReason(title) != ""
}

// Finished reads the source's own status text. Sources write it in their own words and their own
// language, so the wording is matched loosely; anything unrecognised counts as ongoing, because a
// missed check costs more than an extra request.
func Finished(status string) bool {
	value := strings.ToLower(strings.TrimSpace(status))
	if value == "" {
		return false
	}
	for _, negation := range []string{"не заверш", "not complete", "not finished"} {
		if strings.Contains(value, negation) {
			return false
		}
	}
	for _, word := range []string{"заверш", "законч", "окончен", "completed", "complete", "finished"} {
		if strings.Contains(value, word) {
			return true
		}
	}
	return false
}
