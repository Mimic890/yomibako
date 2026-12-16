package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Mimic890/yomibako/internal/pipeline"
	"github.com/Mimic890/yomibako/internal/state"
)

// DeleteKind says what a deletion removes: the folder on the disk, the record in state.json or
// both.
type DeleteKind int

const (
	DeleteFiles DeleteKind = iota
	DeleteRecord
	DeleteBoth
)

// DeleteResult is what actually happened, so the screen can tell "removed" from "was not there".
type DeleteResult struct {
	// FolderPath is the title folder that was asked about.
	FolderPath string
	// FolderGone is true when the folder existed and was removed.
	FolderGone bool
	// RecordGone is true when the record existed and was removed from state.json.
	RecordGone bool
}

// DeleteFolder is where the files of a title live: its own folder when the record names one,
// otherwise the folder the download creates.
func (a *App) DeleteFolder(title state.Title) string {
	if title.Dir != "" {
		return title.Dir
	}
	return filepath.Join(a.Config.OutPath(), pipeline.SafeName(title.Name))
}

// Delete removes the local folder of a title, its record in state.json or both. A missing folder
// or record is not an error: the caller reports what it found.
func (a *App) Delete(title state.Title, kind DeleteKind) (DeleteResult, error) {
	var result DeleteResult
	if kind == DeleteFiles || kind == DeleteBoth {
		dir := a.DeleteFolder(title)
		result.FolderPath = dir
		if err := deletable(dir, a.Config.OutPath()); err != nil {
			return result, err
		}
		info, err := os.Stat(dir)
		switch {
		case err == nil && info.IsDir():
			if err := os.RemoveAll(dir); err != nil {
				return result, fmt.Errorf("удаляю %s: %w", dir, err)
			}
			result.FolderGone = true
		case err == nil:
			return result, fmt.Errorf("%s - это файл, а не папка тайтла", dir)
		case !os.IsNotExist(err):
			return result, fmt.Errorf("смотрю %s: %w", dir, err)
		}
	}
	if kind == DeleteRecord || kind == DeleteBoth {
		if a.Forget(title.Source, title.Slug) {
			if err := a.Save(); err != nil {
				return result, err
			}
			result.RecordGone = true
		}
	}
	return result, nil
}

// deletable refuses to remove anything that is not a title folder: the project directory, the
// output folder itself or a parent of either would take the whole library with them.
func deletable(dir, out string) error {
	clean := filepath.Clean(dir)
	if clean == "" || clean == "." || clean == "/" || clean == string(filepath.Separator) {
		return fmt.Errorf("отказываюсь удалять %q", dir)
	}
	root := filepath.Clean(out)
	if clean == root || strings.HasPrefix(root, clean+string(filepath.Separator)) {
		return fmt.Errorf("отказываюсь удалять %s: это папка вывода или её родитель", clean)
	}
	return nil
}
