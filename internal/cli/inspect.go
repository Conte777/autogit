package cli

import (
	"context"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Conte777/autogit/internal/app"
	"github.com/Conte777/autogit/internal/config"
	"github.com/Conte777/autogit/internal/ui"
)

func inspectCmd(g *globals, out *ui.UI) *cobra.Command {
	var patch bool
	cmd := &cobra.Command{
		Use:   "inspect",
		Short: "Show staged files and diff limits without contacting the provider",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return inspect(cmd.Context(), g, out, patch)
		},
	}
	cmd.Flags().BoolVar(&patch, "patch", false, "print the filtered, budgeted diff text")
	return cmd
}

func inspect(ctx context.Context, g *globals, out *ui.UI, patch bool) error {
	repo, err := openRepo(ctx, g.repo, ui.Noop{})
	if err != nil {
		return err
	}
	cfg, err := config.Load(config.Options{RepoRoot: repo.Root(), GlobalPath: g.confPath, Env: g.env})
	if err != nil {
		return err
	}
	applyFlags(cfg, g)
	reportBranch(ctx, out, repo)
	out.Print("provider     %s (model %s)", cfg.Provider, cfg.Model())
	out.Print("preset       %s", cfg.Preset)
	state, err := repo.State(ctx)
	if err != nil {
		return err
	}
	if cfg.PreparedMessage && state.HasPreparedMessage() {
		msg, readErr := repo.PreparedMessage(ctx, state.Op)
		if readErr != nil {
			return readErr
		}
		if msg != "" {
			out.Print("Git has already prepared the message. No diff will be sent to the model.")
			return nil
		}
	}
	if blocked := state.Blocked(); blocked != nil {
		return blocked
	}
	changes, err := repo.Changes(ctx)
	if err != nil {
		return err
	}
	for _, file := range changes {
		if file.Status == "??" && (filepath.Base(file.Path) == ".env" || strings.HasPrefix(filepath.Base(file.Path), ".env.")) {
			out.Warn("Untracked %q would be staged by --all", file.Path)
		}
	}
	opts := app.DiffOptions(cfg.Diff)
	diff, err := repo.StagedDiff(ctx, opts)
	if err != nil {
		return err
	}
	if diff.Empty() {
		out.Print("No staged files. Stage changes to inspect the commit diff.")
		return nil
	}
	files, err := repo.IncludedFiles(ctx, opts)
	if err != nil {
		return err
	}
	included := map[string]bool{}
	for _, file := range files {
		included[file] = true
	}
	out.Print("staged       %d files", len(diff.Files))
	for _, file := range diff.Files {
		note := ""
		if !included[file] {
			note = " (body excluded)"
		}
		out.Print("  %q%s", file, note)
	}
	prefix := ""
	if diff.ReadLimitReached {
		prefix = "more than "
	}
	out.Print("diff         %s%d bytes filtered → %d bytes for generation", prefix, diff.ReadBytes, len(diff.Text))
	if diff.Truncated {
		out.Warn("Diff truncated. The file list is complete.")
	}
	if patch {
		out.Raw(diff.Text)
	}
	return nil
}
