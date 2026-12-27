package git

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAmendSignedCommitWithCustomLogSettings(t *testing.T) {
	if _, err := exec.LookPath("ssh-keygen"); err != nil {
		t.Skip("SSH signing requires ssh-keygen")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	dir := newRepo(t)
	runGit(t, dir, "commit", "--allow-empty", "-m", "root")
	key := filepath.Join(t.TempDir(), "key")
	cmd := exec.CommandContext(t.Context(), "ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", key)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ssh-keygen: %v\n%s", err, out)
	}
	pub, err := os.ReadFile(key + ".pub")
	if err != nil {
		t.Fatal(err)
	}
	write(t, dir, ".git/allowed_signers", "test@example.com "+string(pub))
	runGit(t, dir, "config", "gpg.ssh.allowedSignersFile", filepath.Join(dir, ".git", "allowed_signers"))
	runGit(t, dir, "config", "gpg.format", "ssh")
	runGit(t, dir, "config", "user.signingkey", key)
	runGit(t, dir, "config", "commit.gpgsign", "true")
	write(t, dir, "a.txt", "one\n")
	runGit(t, dir, "add", "a.txt")
	r := open(t, dir)
	if _, err = r.run(t.Context(), defaultTimeout, "", "commit", "-m", "initial"); err != nil {
		t.Skipf("Git cannot create an SSH-signed fixture: %v", err)
	}
	runGit(t, dir, "config", "log.showSignature", "true")
	runGit(t, dir, "config", "i18n.logOutputEncoding", "UTF-16LE")

	s, err := r.Snapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	const message = "feat: add a file\n\nKeep café in the body.\n# Keep this line."
	got, err := r.CommitSnapshot(t.Context(), s, message, true)
	if err != nil {
		t.Fatal(err)
	}
	if head := strings.TrimSpace(runGit(t, dir, "rev-parse", "HEAD")); got.Hash != head {
		t.Fatalf("reported hash %q, want %q", got.Hash, head)
	}
	if got.Message != message {
		t.Errorf("reported message %q, want %q", got.Message, message)
	}
	runGit(t, dir, "verify-commit", got.Hash)
}

// TestCommitTimesOutOnAHangingSigner is the pinentry case: a signing setup that
// waits for input must fail with a deadline, not wedge the caller forever.
func TestCommitTimesOutOnAHangingSigner(t *testing.T) {
	dir := newRepo(t)
	signer := filepath.Join(t.TempDir(), "hanging-gpg")
	if err := os.WriteFile(signer, []byte("#!/bin/sh\nsleep 60\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	runGit(t, dir, "config", "gpg.program", signer)
	runGit(t, dir, "config", "commit.gpgsign", "true")
	runGit(t, dir, "config", "user.signingkey", "DEADBEEF")

	write(t, dir, "a.txt", "one\n")
	runGit(t, dir, "add", ".")

	repo, err := Open(context.Background(), dir, Options{CommitTimeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}

	start := time.Now()
	_, err = repo.Commit(context.Background(), "feat: add thing")
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("Commit succeeded with a signer that never answers")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want a deadline error the CLI can map to exit 6", err)
	}
	if elapsed > 10*time.Second {
		t.Errorf("Commit took %s; the timeout did not fire", elapsed)
	}
	if repo.HasCommits(context.Background()) {
		t.Error("a commit landed although signing never finished")
	}
}
