package git

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type Change struct{ Status, Path string }

func (r *Repo) Changes(ctx context.Context) ([]Change, error) {
	out, err := r.run(ctx, defaultTimeout, "", "--no-optional-locks", "status", "--porcelain=v1", "-z", "--untracked-files=all", "--no-renames")
	if err != nil {
		return nil, err
	}
	var files []Change
	for _, line := range splitZ(out) {
		if len(line) > 3 {
			files = append(files, Change{line[:2], line[3:]})
		}
	}
	return files, nil
}

func (r *Repo) StageFiles(ctx context.Context, paths []string) error {
	if len(paths) == 0 {
		return ErrNothingToCommit
	}
	// Literal pathspecs still recurse into directories. A deleted file may
	// have been replaced with a directory containing unselected files.
	changes, err := r.Changes(ctx)
	if err != nil {
		return err
	}
	for _, file := range changes {
		if file.Status[0] != ' ' && file.Status != "??" {
			return &StateError{Reason: "index changed during selection; check git status"}
		}
		if file.Status != " D" {
			continue
		}
		for _, path := range paths {
			if strings.HasPrefix(path, file.Path+"/") || strings.HasPrefix(file.Path, path+"/") {
				return &StateError{Reason: "file/directory replacement; stage it explicitly with git add"}
			}
		}
	}
	for _, path := range paths {
		if !slices.ContainsFunc(changes, func(c Change) bool { return c.Path == path }) {
			return &StateError{Reason: "file changed during selection; check git status"}
		}
		info, statErr := os.Lstat(filepath.Join(r.root, path))
		if statErr == nil && info.IsDir() {
			return &StateError{Reason: "directory selected; stage it explicitly with git add"}
		}
		if statErr != nil && !os.IsNotExist(statErr) {
			return statErr
		}
	}
	_, err = r.run(ctx, defaultTimeout, strings.Join(paths, "\x00")+"\x00", "--literal-pathspecs", "add", "--pathspec-from-file=-", "--pathspec-file-nul")
	return err
}
