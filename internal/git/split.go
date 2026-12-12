package git

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Snapshot pins both ends of the diff while the model generates messages.
type Snapshot struct {
	Branch     Branch
	Head, Tree string
	Operation  Operation
}

func (r *Repo) Snapshot(ctx context.Context) (Snapshot, error) {
	branch, err := r.Current(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	head, err := r.run(ctx, defaultTimeout, "", "rev-parse", "--verify", "--quiet", "HEAD")
	if err != nil && exitCode(err) != 1 {
		return Snapshot{}, err
	}
	tree, err := r.writeTree(ctx)
	return Snapshot{Branch: branch, Head: strings.TrimSpace(head), Tree: tree}, err
}

func (r *Repo) writeTree(ctx context.Context) (string, error) {
	tree, err := r.run(ctx, defaultTimeout, "", "write-tree")
	return strings.TrimSpace(tree), err
}

func (s Snapshot) base() string {
	if s.Head == "" {
		return EmptyTree
	}
	return s.Head
}

func (r *Repo) SnapshotDiff(ctx context.Context, s Snapshot, opts DiffOptions) (Diff, error) {
	return r.diff(ctx, opts, []string{"diff", s.base(), s.Tree})
}

// SplitPaths keeps the two sides of a rename in one selectable unit.
func (r *Repo) SplitPaths(ctx context.Context, s Snapshot) ([][]string, error) {
	base := s.base()
	raw, err := r.run(ctx, defaultTimeout, "", "diff", "--name-status", "-z", "--find-renames", base, s.Tree)
	if err != nil {
		return nil, err
	}
	var files [][]string
	for fields := splitZ(raw); len(fields) > 0; {
		n := 1
		if strings.HasPrefix(fields[0], "R") {
			n = 2
		}
		if len(fields) <= n {
			return nil, &StateError{Reason: "incomplete staged path list"}
		}
		files = append(files, fields[1:n+1])
		fields = fields[n+1:]
	}
	return files, nil
}

type Part struct {
	Tree string
	Diff Diff
}

// PlanParts builds the cumulative trees from staged blobs only. The real index
// stays at the final tree, so a stopped series leaves the remainder staged.
func (r *Repo) PlanParts(ctx context.Context, s Snapshot, groups [][]string, opts DiffOptions) ([]Part, error) {
	base := s.base()
	tmp, cleanup, err := r.temporaryIndex(ctx, base)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	var parts []Part
	for _, paths := range groups {
		input := strings.Join(paths, "\x00") + "\x00"
		if _, err = tmp.run(ctx, defaultTimeout, input, "--literal-pathspecs", "restore", "--staged", "--source="+s.Tree, "--pathspec-from-file=-", "--pathspec-file-nul"); err != nil {
			return nil, err
		}
		tree, treeErr := tmp.writeTree(ctx)
		if treeErr != nil {
			return nil, treeErr
		}
		actual, listErr := r.diffFiles(ctx, []string{"diff", "--no-renames", base, tree})
		if listErr != nil {
			return nil, listErr
		}
		slices.Sort(actual)
		slices.Sort(paths)
		if !slices.Equal(actual, paths) {
			return nil, &StateError{Reason: "file groups overlap; commit without splitting"}
		}
		diff, diffErr := r.diff(ctx, opts, []string{"diff", base, tree})
		if diffErr != nil {
			return nil, diffErr
		}
		parts = append(parts, Part{tree, diff})
		base = tree
	}
	if base != s.Tree {
		return nil, &StateError{Reason: "split did not reproduce the staged tree"}
	}
	return parts, nil
}

func (r *Repo) CommitPart(ctx context.Context, expected Snapshot, tree, message string) (Result, error) {
	return r.commitTree(ctx, expected, tree, message, false, true)
}

func (r *Repo) CommitSnapshot(ctx context.Context, s Snapshot, message string, amend bool) (Result, error) {
	return r.commitTree(ctx, s, s.Tree, message, amend, false)
}

func (r *Repo) commitTree(ctx context.Context, expected Snapshot, tree, message string, amend, split bool) (Result, error) {
	tmp, cleanup, err := r.temporaryIndex(ctx, tree)
	if err != nil {
		return Result{}, err
	}
	defer cleanup()
	actual, err := r.Snapshot(ctx)
	if err != nil {
		return Result{}, err
	}
	state, err := r.State(ctx)
	if err != nil {
		return Result{}, err
	}
	if split && actual.Tree != expected.Tree {
		return Result{}, &StateError{Reason: "branch, HEAD, index or Git operation changed during splitting"}
	}
	if actual.Branch != expected.Branch || actual.Head != expected.Head || state.Op != expected.Operation || state.Locked {
		return Result{}, &StateError{Reason: "branch, HEAD or Git operation changed during generation"}
	}
	parents := expected.Head
	if amend {
		raw, readErr := r.run(ctx, defaultTimeout, "", "log", "-1", "--format=%P", expected.Head)
		if readErr != nil {
			return Result{}, readErr
		}
		parents = strings.TrimSpace(raw)
	}
	result, err := tmp.commit(ctx, message, amend)
	if err != nil {
		return Result{}, err
	}
	recorded, err := r.run(ctx, defaultTimeout, "", "log", "-1", "--format=%T %P", result.Hash)
	if err != nil {
		return result, err
	}
	if strings.TrimSpace(recorded) != strings.TrimSpace(tree+" "+parents) {
		return result, &StateError{Reason: "commit tree or parent changed; inspect git log and git status"}
	}
	return result, nil
}

func (r *Repo) temporaryIndex(ctx context.Context, tree string) (*Repo, func(), error) {
	tmp, cleanup, err := r.privateIndex()
	if err != nil {
		return nil, nil, err
	}
	if _, err = tmp.run(ctx, defaultTimeout, "", "read-tree", tree); err != nil {
		cleanup()
		return nil, nil, err
	}
	return tmp, cleanup, nil
}

func (r *Repo) privateIndex() (*Repo, func(), error) {
	dir, err := os.MkdirTemp("", "autogit-index-")
	if err != nil {
		return nil, nil, err
	}
	cleanup := func() { _ = os.RemoveAll(dir) }
	tmp := *r
	tmp.indexFile = filepath.Join(dir, "index")
	return &tmp, cleanup, nil
}
