// Package testgit creates real Git repositories for tests.
package testgit

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
)

const identity = `
[user]
	email = test@example.com
	name = Test
`

func NewRepo(t *testing.T, branch string, run func(*testing.T, string, ...string) string) string {
	t.Helper()
	dir := t.TempDir()
	run(t, dir, "init", "-b", branch)

	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	cfg, err := root.ReadFile(".git/config")
	if err != nil {
		t.Fatalf("%s: %v", dir, err)
	}
	common, err := root.Lstat(".git/commondir")
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("%s: %v", dir, err)
	}
	if common != nil {
		// Git writes to the common directory instead of .git. Check the
		// directory and any existing config symlink before Git writes there.
		path := strings.TrimSuffix(Output(t, dir, "rev-parse", "--path-format=relative", "--git-common-dir"), "\n")
		if _, err := root.Stat(path); err != nil {
			t.Fatalf("%s: %v", dir, err)
		}
		if _, err := root.Stat(path + "/config"); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s: %v", dir, err)
		}
	}
	// Let Git update a template's [user] section in place. Duplicate
	// keys would prevent tests from changing the identity later.
	if common != nil || bytes.Contains(bytes.ToLower(cfg), []byte("[user")) {
		run(t, dir, "config", "user.email", "test@example.com")
		run(t, dir, "config", "user.name", "Test")
	} else if err := root.WriteFile(".git/config", append(cfg, identity...), 0o600); err != nil {
		t.Fatalf("%s: %v", dir, err)
	}
	// The first Git command after init also diagnoses broken onbranch
	// includes before Open can report them as a missing repository.
	run(t, dir, "config", "commit.gpgsign", "false")
	return dir
}

// Output keeps Git warnings and traces out of values parsed by tests.
func Output(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "LC_ALL=C", "GIT_TERMINAL_PROMPT=0")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git %s: %v\n%s%s", strings.Join(args, " "), err, out, stderr.Bytes())
	}
	return string(out)
}
