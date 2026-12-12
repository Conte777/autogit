package git

import (
	"context"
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
	_, err := r.run(ctx, defaultTimeout, strings.Join(paths, "\x00")+"\x00", "--literal-pathspecs", "add", "--pathspec-from-file=-", "--pathspec-file-nul")
	return err
}
