// Package check compares a tracked title with its source: which volumes are new, and which of the
// downloaded volumes have grown since they were built.
//
// The check works from the state file alone, so it answers "is there something new" without the
// downloaded files being present.
package check

import (
	"context"
	"fmt"

	"github.com/Mimic890/yomibako/internal/build"
	"github.com/Mimic890/yomibako/internal/source"
	"github.com/Mimic890/yomibako/internal/state"
)

// Update describes a recorded volume that has more chapters on the site.
type Update struct {
	Label string
	Have  int
	Site  int
}

// Report is the result for one title.
type Report struct {
	Title  state.Title
	Source source.Source
	New    []build.Volume
	// Site is how many volumes the source has in total, for a summary line.
	Site    int
	Updated []Update
	Err     error
}

// Check inspects one tracked title.
func Check(ctx context.Context, src source.Source, title state.Title) Report {
	report := Report{Title: title, Source: src}

	chapters, err := src.Chapters(ctx, title.Slug)
	if err != nil {
		report.Err = err
		return report
	}
	volumes, err := build.PlanVolumes(src.Kind(), chapters)
	if err != nil {
		report.Err = err
		return report
	}
	report.Site = len(volumes)

	for _, volume := range volumes {
		recorded, ok := title.Volume(volume.Label)
		if !ok {
			report.New = append(report.New, volume)
			continue
		}
		if len(volume.Chapters) > recorded.Chapters {
			report.Updated = append(report.Updated, Update{
				Label: volume.Label,
				Have:  recorded.Chapters,
				Site:  len(volume.Chapters),
			})
		}
	}
	return report
}

// HasNews reports whether the title has anything not downloaded yet.
func (r Report) HasNews() bool {
	return len(r.New) > 0 || len(r.Updated) > 0
}

// Summary is a one-line description of what is new, empty when nothing is.
func (r Report) Summary() string {
	if r.Err != nil {
		return "ошибка: " + r.Err.Error()
	}
	if !r.HasNews() {
		return "нового нет"
	}
	out := ""
	if len(r.New) > 0 {
		out += fmt.Sprintf("новых томов: %d (%s)", len(r.New), labels(r.New))
	}
	if len(r.Updated) > 0 {
		if out != "" {
			out += ", "
		}
		out += "выросли: "
		for i, update := range r.Updated {
			if i > 0 {
				out += ", "
			}
			out += fmt.Sprintf("%s (%d → %d глав)", build.VolumeTitle(update.Label), update.Have, update.Site)
		}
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
