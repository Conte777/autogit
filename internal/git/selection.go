package git

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// PreviewIndex isolates staging from the user's index, including partial adds.
func (r *Repo) PreviewIndex(ctx context.Context) (*Repo, func(), error) {
	path, err := r.run(ctx, defaultTimeout, "", "rev-parse", "--path-format=absolute", "--git-path", "index")
	if err != nil {
		return nil, nil, err
	}
	// A tree would lose intent-to-add, skip-worktree and assume-unchanged.
	data, err := os.ReadFile(filepath.Clean(strings.TrimSuffix(path, "\n")))
	if errors.Is(err, os.ErrNotExist) {
		return r.privateIndex()
	}
	if err != nil {
		return nil, nil, err
	}
	tmp, cleanup, err := r.privateIndex()
	if err != nil {
		return nil, nil, err
	}
	if err = os.WriteFile(tmp.indexFile, data, 0o600); err != nil { //nolint:gosec // privateIndex creates a fresh directory and a fixed filename
		cleanup()
		return nil, nil, err
	}
	return tmp, cleanup, nil
}

func (r *Repo) StageExcept(ctx context.Context, tracked bool, paths []string) error {
	mode := "-A"
	if tracked {
		mode = "-u"
	}
	args := []string{"add", mode, "--", "."}
	for _, p := range paths {
		args = append(args, ":(exclude,literal)"+p)
	}
	_, err := r.run(ctx, defaultTimeout, "", args...)
	return err
}

// Exclude restores paths only in the proposed tree. Already staged versions
// of those paths must remain staged after the commit.
func (r *Repo) Exclude(ctx context.Context, s Snapshot, paths []string) (Snapshot, error) {
	tmp, cleanup, err := r.temporaryIndex(ctx, s.Tree)
	if err != nil {
		return s, err
	}
	defer cleanup()
	args := append([]string{"--literal-pathspecs", "reset", "-q", s.base(), "--"}, paths...)
	if _, err = tmp.run(ctx, defaultTimeout, "", args...); err != nil {
		return s, err
	}
	s.Tree, err = tmp.writeTree(ctx)
	return s, err
}

func (r *Repo) AmendDiff(ctx context.Context, s Snapshot, opts DiffOptions) (Diff, error) {
	parent, err := r.FirstParent(ctx, s.Head)
	if err != nil {
		return Diff{}, err
	}
	s.Head = parent
	return r.SnapshotDiff(ctx, s, opts)
}
