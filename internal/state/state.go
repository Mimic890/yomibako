// Package state keeps what has already been downloaded, in a JSON file the user can open and edit
// by hand. The books themselves are ordinary EPUB and CBZ files, so losing this file only loses the
// history: the next check would offer everything again.
package state

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Volume is one downloaded file of a title: a whole volume, or a single chapter when the title is
// stored chapter by chapter.
type Volume struct {
	// Label is what was written: the volume label, or the chapter title for a chapter file.
	Label string `json:"label"`
	// Volume is the volume a chapter file belongs to; empty when the file is a volume itself.
	Volume   string `json:"volume,omitempty"`
	Number   int    `json:"number,omitempty"`
	Chapters int    `json:"chapters"`
	// IDs are the chapters the file holds, in reading order. A count alone cannot say which
	// chapters are missing from a file that grew on the site.
	IDs []string `json:"ids,omitempty"`
	// Dates is the moment the site last changed each of those chapters. Without it a file that holds
	// every chapter still holds an outdated translation, and nothing would say so.
	Dates map[string]string `json:"dates,omitempty"`
	// Pages is how many page images a comic file holds.
	Pages int `json:"pages,omitempty"`
	// File is the path of the built file, relative to the title directory when possible.
	File    string `json:"file,omitempty"`
	Size    int64  `json:"size,omitempty"`
	BuiltAt string `json:"built_at,omitempty"`
}

// Title is one tracked book series.
type Title struct {
	Source string `json:"source"`
	Slug   string `json:"slug"`
	Name   string `json:"name"`
	Kind   string `json:"kind"`
	// Status is the source's own state of the title: ongoing, completed or unknown.
	Status string `json:"status,omitempty"`
	// Ended is the user's own verdict on whether the title is finished. It wins over the site,
	// which sometimes calls a title completed too early or keeps it ongoing forever. nil means the
	// site decides.
	Ended *bool `json:"ended,omitempty"`
	// Update is the last chosen way to update a file that already exists: append or rebuild.
	Update string `json:"update,omitempty"`
	// Layout and Format describe how the title is stored: volumes, chapters or single, and epub or
	// cbz. They are kept so a later download of the same title uses the same shape.
	Layout string `json:"layout,omitempty"`
	Format string `json:"format,omitempty"`
	// Dir is the folder holding the files of this title.
	Dir string `json:"dir,omitempty"`
	// CheckedAt is when the site was last asked about new volumes.
	CheckedAt string   `json:"checked_at,omitempty"`
	Volumes   []Volume `json:"volumes"`
}

// State is the whole file.
type State struct {
	Titles []Title `json:"titles"`
}

// Load reads the state file. A missing file is an empty state, not an error.
func Load(path string) (*State, error) {
	body, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return &State{Titles: []Title{}}, nil
		}
		return nil, fmt.Errorf("state: %w", err)
	}
	if len(strings.TrimSpace(string(body))) == 0 {
		return &State{Titles: []Title{}}, nil
	}
	var st State
	if err := json.Unmarshal(body, &st); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if st.Titles == nil {
		st.Titles = []Title{}
	}
	return &st, nil
}

// Save writes the file through a temporary one, so an interrupted write never leaves a broken
// state behind.
func (s *State) Save(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if s.Titles == nil {
		s.Titles = []Title{}
	}
	sort.SliceStable(s.Titles, func(i, j int) bool {
		left, right := s.Titles[i], s.Titles[j]
		if left.Name != right.Name {
			return strings.ToLower(left.Name) < strings.ToLower(right.Name)
		}
		return left.Slug < right.Slug
	})
	for i := range s.Titles {
		sortVolumes(s.Titles[i].Volumes)
	}

	body, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	body = append(body, '\n')

	temp := path + ".tmp"
	if err := os.WriteFile(temp, body, 0o644); err != nil {
		return err
	}
	return os.Rename(temp, path)
}

// Find returns the tracked title for a source and slug.
func (s *State) Find(sourceName, slug string) *Title {
	for i := range s.Titles {
		if s.Titles[i].Source == sourceName && s.Titles[i].Slug == slug {
			return &s.Titles[i]
		}
	}
	return nil
}

// Upsert returns the tracked title, creating it when it is new. Metadata the source answered with
// is refreshed on every call, while the volume history is left alone.
func (s *State) Upsert(title Title) *Title {
	if found := s.Find(title.Source, title.Slug); found != nil {
		found.Name = title.Name
		found.Kind = title.Kind
		if title.Status != "" {
			found.Status = title.Status
		}
		if title.Layout != "" {
			found.Layout = title.Layout
		}
		if title.Format != "" {
			found.Format = title.Format
		}
		if title.Dir != "" {
			found.Dir = title.Dir
		}
		return found
	}
	if title.Volumes == nil {
		title.Volumes = []Volume{}
	}
	s.Titles = append(s.Titles, title)
	return &s.Titles[len(s.Titles)-1]
}

// SetVolume records a built volume, replacing the entry with the same label.
func (t *Title) SetVolume(volume Volume) {
	if volume.BuiltAt == "" {
		volume.BuiltAt = time.Now().UTC().Format(time.RFC3339)
	}
	for i := range t.Volumes {
		if t.Volumes[i].Label == volume.Label {
			t.Volumes[i] = volume
			return
		}
	}
	t.Volumes = append(t.Volumes, volume)
}

// Volume returns the recorded volume with a label.
func (t *Title) Volume(label string) (Volume, bool) {
	for _, volume := range t.Volumes {
		if volume.Label == label {
			return volume, true
		}
	}
	return Volume{}, false
}

// Entries lists the recorded files that make up a volume: the volume file itself, or every chapter
// file of a volume when the title is stored chapter by chapter.
func (t *Title) Entries(volumeLabel string) []Volume {
	out := make([]Volume, 0, 4)
	for _, volume := range t.Volumes {
		if volume.Label == volumeLabel || volume.Volume == volumeLabel {
			out = append(out, volume)
		}
	}
	return out
}

// ChapterIDs collects the chapter identities recorded for a volume and says whether they are known
// at all. A record written by an older version only counted chapters, and then the caller has to
// rebuild the file instead of guessing what is inside.
func (t *Title) ChapterIDs(volumeLabel string) (map[string]bool, bool) {
	ids := make(map[string]bool, 64)
	known := false
	for _, volume := range t.Entries(volumeLabel) {
		if len(volume.IDs) > 0 {
			known = true
		}
		for _, id := range volume.IDs {
			ids[id] = true
		}
	}
	return ids, known
}

// ChapterDates collects the change times recorded for a volume, keyed by chapter identity.
func (t *Title) ChapterDates(volumeLabel string) map[string]string {
	dates := make(map[string]string, 64)
	for _, volume := range t.Entries(volumeLabel) {
		for id, at := range volume.Dates {
			if at > dates[id] {
				dates[id] = at
			}
		}
	}
	return dates
}

// Downloaded says how many chapters of a volume are on disk, whichever layout the title uses: a
// volume file counts its chapters, a chapter file counts as one.
func (t *Title) Downloaded(volumeLabel string) (int, bool) {
	total, found := 0, false
	for _, volume := range t.Volumes {
		if volume.Label != volumeLabel && volume.Volume != volumeLabel {
			continue
		}
		found = true
		if volume.Chapters > 0 {
			total += volume.Chapters
			continue
		}
		total++
	}
	return total, found
}

// RemoveVolume forgets one downloaded file.
func (t *Title) RemoveVolume(label string) {
	out := make([]Volume, 0, len(t.Volumes))
	for _, volume := range t.Volumes {
		if volume.Label == label {
			continue
		}
		out = append(out, volume)
	}
	t.Volumes = out
}

// Pending removes every recorded volume whose label is not among the ones actually on disk. It is
// how a volume deleted from the folder stops being reported as downloaded.
func (t *Title) Pending(keep map[string]bool) []string {
	kept := make([]Volume, 0, len(t.Volumes))
	var dropped []string
	for _, volume := range t.Volumes {
		if keep[volume.Label] {
			kept = append(kept, volume)
			continue
		}
		dropped = append(dropped, volume.Label)
	}
	t.Volumes = kept
	return dropped
}

// Remove drops a title from the state.
func (s *State) Remove(sourceName, slug string) bool {
	out := make([]Title, 0, len(s.Titles))
	removed := false
	for _, title := range s.Titles {
		if title.Source == sourceName && title.Slug == slug {
			removed = true
			continue
		}
		out = append(out, title)
	}
	s.Titles = out
	return removed
}

// sortVolumes keeps the file readable: volumes are written in reading order whatever order they
// were recorded in.
func sortVolumes(volumes []Volume) {
	sort.SliceStable(volumes, func(i, j int) bool {
		left, right := volumes[i], volumes[j]
		if left.Number != right.Number {
			return left.Number < right.Number
		}
		if left.Label != right.Label {
			return left.Label < right.Label
		}
		return left.BuiltAt < right.BuiltAt
	})
}
