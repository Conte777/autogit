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
	var patch, all, asJSON bool
	cmd := &cobra.Command{
		Use:   "inspect",
		Short: "Show staged files and diff limits without contacting the provider",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return inspect(cmd.Context(), g, out, patch, all, asJSON)
		},
	}
	cmd.Flags().BoolVar(&all, "all", false, "preview staging all changes in an isolated index")
	cmd.Flags().BoolVar(&asJSON, "json", false, "print a JSON report")
	cmd.Flags().BoolVar(&patch, "patch", false, "print the filtered, budgeted diff text")
	return cmd
}

func inspect(ctx context.Context, g *globals, out *ui.UI, patch, all, asJSON bool) error {
	repo, err := openRepo(ctx, g.repo, ui.Noop{})
	if err != nil {
		return err
	}
	cfg, err := config.Load(config.Options{RepoRoot: repo.Root(), GlobalPath: g.confPath, Env: g.env})
	if err != nil {
		return err
	}
	applyFlags(cfg, g)
	report := map[string]any{"provider": cfg.Provider, "model": cfg.Model(), "preset": cfg.Preset, "files": []string{}}
	if asJSON {
		branch, branchErr := repo.Current(ctx)
		if branchErr != nil {
			return branchErr
		}
		report["branch"] = branch.Name
	} else {
		reportBranch(ctx, diagnostics{terminal: out}, repo)
		out.Print("provider     %s (model %s)", cfg.Provider, cfg.Model())
		out.Print("preset       %s", cfg.Preset)
	}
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
			if asJSON {
				report["prepared"] = state.Op
				return out.JSON(report)
			}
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
	if all {
		tmp, cleanup, copyErr := repo.PreviewIndex(ctx)
		if copyErr != nil {
			return copyErr
		}
		defer cleanup()
		if err = tmp.StageAll(ctx); err != nil {
			return err
		}
		repo = tmp
	}
	opts := app.DiffOptions(cfg.Diff)
	diff, err := repo.StagedDiff(ctx, opts)
	if err != nil {
		return err
	}
	if diff.Empty() {
		if asJSON {
			return out.JSON(report)
		}
		out.Print("No staged files. Stage changes to inspect the commit diff.")
		return nil
	}
	files, err := repo.IncludedFiles(ctx, opts)
	if err != nil {
		return err
	}
	if asJSON {
		report["files"] = diff.Files
		report["included"] = files
		report["truncated"] = diff.Truncated
		report["readBytes"] = diff.ReadBytes
		report["readLimitReached"] = diff.ReadLimitReached
		report["generationBytes"] = len(diff.Text)
		if patch {
			report["patch"] = diff.Text
		}
		return out.JSON(report)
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
