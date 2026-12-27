package cli

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/Conte777/autogit/internal/git"
	"github.com/Conte777/autogit/internal/testgit"
)

func TestDoctorReportsMergeReadiness(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	dir := testgit.NewRepo(t, "main", testgit.Output)
	run := func(args ...string) { testgit.Output(t, dir, args...) }
	run("commit", "--allow-empty", "-m", "base")
	run("switch", "-c", "side")
	writeFile(t, dir, "a.txt", "side\n")
	run("add", "a.txt")
	run("commit", "-m", "side")
	run("switch", "main")
	writeFile(t, dir, "a.txt", "main\n")
	run("add", "a.txt")
	run("commit", "-m", "main")
	if err := exec.CommandContext(t.Context(), "git", "-C", dir, "merge", "side").Run(); err == nil {
		t.Fatal("expected a merge conflict")
	}
	repo, err := git.Open(t.Context(), dir, git.Options{})
	if err != nil {
		t.Fatal(err)
	}
	check := func(enabled bool, want string) {
		t.Helper()
		fields := map[string]any{}
		reportState(t.Context(), diagnostics{fields: fields}, repo, enabled)
		if got, _ := fields["state"].(string); !strings.Contains(got, want) {
			t.Errorf("doctor state = %q, want %q", got, want)
		}
	}

	check(true, "BLOCKED: resolve the conflicts")
	writeFile(t, dir, "a.txt", "resolved\n")
	run("add", "a.txt")
	check(true, "git's own message")
	check(false, "BLOCKED")
	writeFile(t, dir, ".git/MERGE_MSG", "")
	check(true, "BLOCKED")

	run("merge", "--quit")
	writeFile(t, dir, ".git/MERGE_MSG", "")
	check(true, "generated")
}
