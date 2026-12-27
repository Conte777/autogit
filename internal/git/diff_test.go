package git

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"testing"

	"github.com/Conte777/autogit/internal/testgit"
)

func TestStagedDiffFull(t *testing.T) {
	ctx := context.Background()
	dir := newRepo(t)
	write(t, dir, "a.txt", "one\n")
	write(t, dir, "sub/b.txt", "two\n")
	runGit(t, dir, "add", ".")

	d, err := open(t, dir).StagedDiff(ctx, DiffOptions{MaxBytes: 40000, Context: 3})
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Files) != 2 {
		t.Fatalf("Files = %v, want 2", d.Files)
	}
	if d.Truncated {
		t.Error("Truncated = true for a tiny diff")
	}
	if !strings.Contains(d.Text, "+one") || !strings.Contains(d.Text, "+two") {
		t.Errorf("diff text missing content:\n%s", d.Text)
	}
}

func TestStagedDiffOnEmptyRepoWorks(t *testing.T) {
	ctx := context.Background()
	dir := newRepo(t)
	write(t, dir, "a.txt", "one\n")
	runGit(t, dir, "add", ".")

	d, err := open(t, dir).StagedDiff(ctx, DiffOptions{MaxBytes: 40000})
	if err != nil {
		t.Fatalf("StagedDiff in a repo with no commits: %v", err)
	}
	if len(d.Files) != 1 || d.Text == "" {
		t.Fatalf("StagedDiff = %+v, want one file with a body", d)
	}
}

func TestWorktreeDiffOnEmptyRepoUsesSentinel(t *testing.T) {
	ctx := context.Background()
	dir := newRepo(t)
	write(t, dir, "a.txt", "one\n")
	runGit(t, dir, "add", ".")

	d, err := open(t, dir).WorktreeDiff(ctx, DiffOptions{MaxBytes: 40000})
	if err != nil {
		t.Fatalf("WorktreeDiff in a repo with no commits: %v", err)
	}
	if len(d.Files) != 1 {
		t.Fatalf("Files = %v, want a.txt", d.Files)
	}
}

func TestStagedDiffExcludePathspecsKeepFileList(t *testing.T) {
	ctx := context.Background()
	dir := newRepo(t)
	write(t, dir, "a.txt", "code\n")
	write(t, dir, "go.sum", "lockfile noise\n")
	runGit(t, dir, "add", ".")

	d, err := open(t, dir).StagedDiff(ctx, DiffOptions{
		MaxBytes:         40000,
		ExcludePathspecs: []string{":(exclude)go.sum"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Files) != 2 {
		t.Errorf("Files = %v, want the excluded file still listed", d.Files)
	}
	if strings.Contains(d.Text, "lockfile noise") {
		t.Error("excluded pathspec leaked into the diff body")
	}
}

func TestStagedDiffLadderKeepsFullFileListAndWholeHunks(t *testing.T) {
	ctx := context.Background()
	dir := newRepo(t)
	const files = 200
	for i := range files {
		write(t, dir, fmt.Sprintf("f%03d.txt", i), strings.Repeat(fmt.Sprintf("line %d\n", i), 60))
	}
	runGit(t, dir, "add", ".")

	const maxBytes = 40000
	d, err := open(t, dir).StagedDiff(ctx, DiffOptions{MaxBytes: maxBytes, Context: 3})
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Files) != files {
		t.Fatalf("Files = %d entries, want the complete list of %d", len(d.Files), files)
	}
	if !d.Truncated {
		t.Fatal("Truncated = false for a diff far over the budget")
	}
	if len(d.Text) > maxBytes {
		t.Errorf("diff text is %d bytes, over the %d budget", len(d.Text), maxBytes)
	}
	if !strings.Contains(d.Text, "f000.txt |") {
		t.Error("--stat block missing: the model would not see which files changed")
	}
	if !strings.Contains(d.Text, "diff --git ") {
		t.Fatal("no file body survived: the section rung of the ladder is not being exercised")
	}
	assertWholeSections(t, d.Text)
}

// assertWholeSections checks the tail is not a hunk cut in half: every `diff
// --git` section that made it in must carry its complete header.
func assertWholeSections(t *testing.T, text string) {
	t.Helper()
	body := text
	if i := strings.Index(body, "diff --git "); i >= 0 {
		body = body[i:]
	} else {
		return
	}
	for _, section := range splitDiffSections(body) {
		lines := strings.Split(section, "\n")
		if len(lines) < 4 {
			t.Errorf("section cut short:\n%s", section)
			continue
		}
		if !strings.HasPrefix(lines[0], "diff --git ") {
			t.Errorf("section does not start with its header:\n%s", lines[0])
		}
		if !strings.Contains(section, "@@") {
			t.Errorf("section has no hunk header:\n%s", section)
		}
	}
	if strings.HasSuffix(body, "@@") {
		t.Error("diff ends on a bare hunk header")
	}
}

func TestSplitDiffSections(t *testing.T) {
	body := "diff --git a/x b/x\n--- a/x\n+++ b/x\n@@ -1 +1 @@\n-a\n+diff --git a/fake b/fake\n" +
		"diff --git a/y b/y\n--- a/y\n+++ b/y\n@@ -1 +1 @@\n-b\n+c\n"

	got := splitDiffSections(body)
	if len(got) != 2 {
		t.Fatalf("splitDiffSections = %d sections, want 2 (a `+diff --git` line is content)", len(got))
	}
	if !strings.HasPrefix(got[1], "diff --git a/y b/y") {
		t.Errorf("second section = %q", got[1])
	}
}

func TestShrinkFallsBackToStatOnly(t *testing.T) {
	stat := " a.txt | 400 ++++\n 1 file changed\n"
	body := "diff --git a/a.txt b/a.txt\n" + strings.Repeat("+x\n", 5000)

	got := shrink(body, stat, 200)
	if strings.Contains(got, "diff --git") {
		t.Errorf("shrink kept a file body that does not fit:\n%s", got)
	}
	if !strings.Contains(got, "a.txt") {
		t.Errorf("shrink dropped the --stat block:\n%s", got)
	}
}

func TestStagedDiffBudgetsTheNoticeAndWholeStatLines(t *testing.T) {
	dir := newRepo(t)
	runGit(t, dir, "config", "core.quotePath", "false")
	const files = 12
	for i := range files {
		write(t, dir, fmt.Sprintf("файл%02d.txt", i), "one\n")
	}
	runGit(t, dir, "add", ".")
	repo := open(t, dir)
	stat := testgit.Output(t, dir, "diff", "--cached", "--no-color", "--stat=200")
	line, _, _ := strings.Cut(stat, "\n")
	line += "\n"

	for _, tc := range []struct {
		limit int
		want  string
	}{
		{1, ""},
		{len(truncNote) - 1, "[diff truncated]\n"},
		{len(truncNote), truncNote},
		{len(truncNote) + 2, truncNote},
		{len(truncNote) + len(line), line + truncNote},
		{len(truncNote) + len(line) + 2, line + truncNote},
	} {
		d, err := repo.StagedDiff(t.Context(), DiffOptions{MaxBytes: tc.limit})
		if err != nil {
			t.Fatal(err)
		}
		if !d.Truncated || !d.ReadLimitReached || len(d.Files) != files {
			t.Errorf("budget %d: expected a bounded read with all files listed, got %+v", tc.limit, d)
		}
		if len(d.Text) > tc.limit || d.Text != tc.want {
			t.Errorf("budget %d: got %d bytes %q, want %q", tc.limit, len(d.Text), d.Text, tc.want)
		}
	}
}

func TestStagedDiffFarOverBudgetReadsBoundedMemory(t *testing.T) {
	ctx := context.Background()
	dir := newRepo(t)
	const size = 16 << 20
	write(t, dir, "big.txt", strings.Repeat("a line of vendored noise\n", size/25))
	runGit(t, dir, "add", ".")
	repo := open(t, dir)

	const maxBytes = 4000
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	d, err := repo.StagedDiff(ctx, DiffOptions{MaxBytes: maxBytes, Context: 3})
	runtime.ReadMemStats(&after)
	if err != nil {
		t.Fatal(err)
	}
	if allocated := after.TotalAlloc - before.TotalAlloc; allocated > size/8 {
		t.Errorf("StagedDiff allocated %d bytes for a %d-byte diff, want a bound tied to the %d budget",
			allocated, size, maxBytes)
	}
	if !d.Truncated {
		t.Error("Truncated = false for a diff far over the budget")
	}
	if len(d.Text) > maxBytes {
		t.Errorf("diff text is %d bytes, over the %d budget", len(d.Text), maxBytes)
	}
	if len(d.Files) != 1 || d.Files[0] != "big.txt" {
		t.Errorf("Files = %v, want the complete list", d.Files)
	}
	if !strings.Contains(d.Text, "big.txt |") {
		t.Errorf("--stat block missing:\n%s", d.Text)
	}
	if strings.Contains(d.Text, "diff --git") {
		t.Error("a body that was never read whole made it into the text")
	}
}

func TestStagedDiffKeepsSmallBodiesReadBeforeTheBound(t *testing.T) {
	ctx := context.Background()
	dir := newRepo(t)
	write(t, dir, "src/a.go", "package a\n")
	write(t, dir, "src/b.go", "package b\n")
	write(t, dir, "vendor/big.txt", strings.Repeat("vendored noise\n", (16<<20)/15))
	runGit(t, dir, "add", ".")

	const maxBytes = 40000
	d, err := open(t, dir).StagedDiff(ctx, DiffOptions{MaxBytes: maxBytes, Context: 3})
	if err != nil {
		t.Fatal(err)
	}
	if !d.Truncated || len(d.Text) > maxBytes {
		t.Fatalf("Truncated = %v, text = %d bytes, want a truncated diff within %d", d.Truncated, len(d.Text), maxBytes)
	}
	if !strings.Contains(d.Text, "package a") || !strings.Contains(d.Text, "package b") {
		t.Errorf("bodies read before the bound were dropped:\n%s", d.Text)
	}
	if strings.Contains(d.Text, "vendored noise") {
		t.Error("the oversized body leaked into the text")
	}
	assertWholeSections(t, d.Text)
}

func TestCommitDiffAgainstFirstParentLeavesTreeAlone(t *testing.T) {
	ctx := context.Background()
	dir := newRepo(t)
	write(t, dir, "a.txt", "one\n")
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-m", "first")
	write(t, dir, "b.txt", "two\n")
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-m", "second")
	write(t, dir, "a.txt", "dirty\n")
	write(t, dir, "c.txt", "staged\n")
	runGit(t, dir, "add", "c.txt")
	statusBefore := runGit(t, dir, "status", "--porcelain")
	r := open(t, dir)

	root, err := r.CommitDiff(ctx, "HEAD~1", DiffOptions{MaxBytes: 40000})
	if err != nil {
		t.Fatal(err)
	}
	if len(root.Files) != 1 || root.Files[0] != "a.txt" || !strings.Contains(root.Text, "+one") {
		t.Errorf("root commit diff = %v\n%s", root.Files, root.Text)
	}

	second, err := r.CommitDiff(ctx, "HEAD", DiffOptions{MaxBytes: 40000})
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Files) != 1 || second.Files[0] != "b.txt" || !strings.Contains(second.Text, "+two") {
		t.Errorf("second commit diff = %v\n%s", second.Files, second.Text)
	}

	if _, err := r.CommitDiff(ctx, "nosuchrev", DiffOptions{}); err == nil {
		t.Error("CommitDiff on an unknown rev succeeded, want an error")
	}
	if subjects, err := r.SubjectsFrom(ctx, "HEAD~1", 10); err != nil || len(subjects) != 1 || subjects[0] != "first" {
		t.Errorf("SubjectsFrom(HEAD~1) = %v, %v; want [first]", subjects, err)
	}

	if after := runGit(t, dir, "status", "--porcelain"); after != statusBefore {
		t.Errorf("status changed:\nbefore %q\nafter  %q", statusBefore, after)
	}
}
