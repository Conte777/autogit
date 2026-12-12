package app

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/Conte777/autogit/internal/git"

	"github.com/Conte777/autogit/internal/ui"
)

func (a *App) selectFiles(ctx context.Context, excluded []string) error {
	files, err := a.repo.Changes(ctx)
	if err != nil {
		return err
	}
	files = slices.DeleteFunc(files, func(file git.Change) bool {
		return slices.ContainsFunc(excluded, func(path string) bool { return file.Path == path || strings.HasPrefix(file.Path, path+"/") })
	})
	if len(files) == 0 {
		return ErrNothingToCommit
	}
	selected := make([]bool, len(files))
	for {
		var paths []string
		var opts []ui.Option
		for i, file := range files {
			mark := " "
			if selected[i] {
				mark = "x"
				paths = append(paths, file.Path)
			}
			opts = append(opts, ui.Option{Key: strconv.Itoa(i + 1), Label: fmt.Sprintf("[%s] %s %q", mark, file.Status, file.Path)})
		}
		if len(paths) > 0 {
			opts = append(opts, ui.Option{Key: "d", Label: fmt.Sprintf("stage %d selected file(s)", len(paths))})
		}
		opts = append(opts, ui.Option{Key: "c", Label: "cancel"})
		key, err := a.prompt.Choose("Toggle files by number", opts)
		if err != nil {
			return err
		}
		switch key {
		case "d":
			return a.repo.StageFiles(ctx, paths)
		case "c":
			return ErrCanceled
		default:
			i, err := strconv.Atoi(key)
			if err != nil || i < 1 || i > len(files) {
				return ErrCanceled
			}
			selected[i-1] = !selected[i-1]
		}
	}
}
