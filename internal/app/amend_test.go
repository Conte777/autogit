package app_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Conte777/autogit/internal/app"
	"github.com/Conte777/autogit/internal/git"
)

func TestAmendReportsHookRefusalWithoutNewChanges(t *testing.T) {
	for _, tc := range []struct {
		hook    string
		exclude []string
	}{
		{"pre-commit", nil},
		{"commit-msg", []string{"a.txt"}},
	} {
		t.Run(tc.hook, func(t *testing.T) {
			t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
			e := newEnv(t, "fix: update sample")
			e.commitFile("a.txt", "one\n", "init")
			e.commitFile("a.txt", "two\n", "second")

			if len(tc.exclude) > 0 {
				e.write("a.txt", "keep staged\n")
				e.git("add", "a.txt")
			}
			head, staged := e.head(), e.stagedDiff()
			path := filepath.Join(".git", "hooks", tc.hook)
			e.write(path, "#!/bin/sh\necho 'amend declined' >&2\nexit 1\n")
			chmodExec(t, filepath.Join(e.dir, path))

			_, err := e.app().Commit(t.Context(), app.CommitRequest{Amend: true, Exclude: tc.exclude})
			var failure *git.ExecError
			if !errors.As(err, &failure) || !strings.Contains(err.Error(), "amend declined") {
				t.Fatalf("Commit() = %v, want Git's hook refusal", err)
			}
			if e.head() != head || e.stagedDiff() != staged {
				t.Error("the rejected amend changed HEAD or the staged changes")
			}
		})
	}
}
