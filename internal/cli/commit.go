package cli

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/Conte777/autogit/internal/app"
	"github.com/Conte777/autogit/internal/git"
	"github.com/Conte777/autogit/internal/ui"
)

// openRepo gives git the same permission to ask that autogit has.
func openRepo(ctx context.Context, path string, prompter ui.Prompter) (*git.Repo, error) {
	if path == "" {
		path = "."
	}
	return git.Open(ctx, path, git.Options{Interactive: prompter.Interactive()})
}

func commitCmd(g *globals, out *ui.UI, splitCommand bool) *cobra.Command {
	var (
		all                   bool
		tracked               bool
		hint                  string
		split                 = splitCommand
		dryRun, amend, asJSON bool
		excluded              []string
	)

	cmd := &cobra.Command{
		Use:   "commit",
		Short: "Commit the staged changes with a generated message",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if all && tracked {
				return &usageError{errors.New("--all and --tracked are mutually exclusive")}
			}
			if split && (amend || len(excluded) > 0) {
				return &usageError{errors.New("--split cannot be combined with --amend or --exclude")}
			}
			for i, path := range excluded {
				if !filepath.IsLocal(path) || filepath.Clean(path) == "." {
					return &usageError{errors.New("--exclude expects a repository-relative path")}
				}
				excluded[i] = filepath.ToSlash(filepath.Clean(path))
			}
			req := app.CommitRequest{
				Amend: amend, Exclude: excluded,
				Stage:   app.StageModeFor(all, tracked),
				Hint:    hint,
				CLI:     true,
				Preview: dryRun,
			}
			if splitCommand || cmd.Flags().Changed("split") {
				req.Split = &split
			}
			return runCommit(cmd.Context(), g, out, req, asJSON)
		},
	}

	cmd.Flags().BoolVarP(&all, "all", "a", false, "stage everything first, including untracked files")
	cmd.Flags().BoolVar(&tracked, "tracked", false, "stage tracked files first")
	cmd.Flags().StringVar(&hint, "hint", "", "optional context for the commit message")
	if splitCommand {
		cmd.Use = "split"
		cmd.Short = "Group related staged files and commit each group"
	} else {
		cmd.Flags().BoolVar(&amend, "amend", false, "replace HEAD using its full change and staged edits")
		cmd.Flags().StringArrayVar(&excluded, "exclude", nil, "omit a repository-relative file or directory (repeatable)")
		cmd.Flags().BoolVar(&asJSON, "json", false, "print a JSON result")
		cmd.Flags().BoolVar(&split, "split", false, "group related files into separate commits")
		cmd.Flags().BoolVar(&dryRun, "dry-run", false, "print one message without splitting or committing")
	}
	return cmd
}

func commitMsgCmd(g *globals, out *ui.UI) *cobra.Command {
	var hint string
	cmd := &cobra.Command{
		Use:   "commit-msg",
		Short: "Print the message that `commit` would use, without committing",
		Long:  "Generate a single message for the staged changes without splitting or committing.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runCommit(cmd.Context(), g, out, app.CommitRequest{
				Stage:   app.StageStaged,
				Hint:    hint,
				CLI:     true,
				Preview: true,
			}, false)
		},
	}
	cmd.Flags().StringVar(&hint, "hint", "", "optional context for the commit message")
	return cmd
}

func runCommit(ctx context.Context, g *globals, out *ui.UI, req app.CommitRequest, asJSON bool) error {
	a, err := build(ctx, g, prompterFor(g, out), progressFor(g, out))
	if err != nil {
		return err
	}

	req.Warn = out.Warn
	result, err := a.Commit(ctx, req)
	if err != nil {
		return err
	}
	if asJSON {
		return out.JSON(result)
	}
	out.Print("%s", result.Summary(app.SummaryHuman))
	// A preview keeps the note on stderr so that `autogit commit-msg > file`
	// gets the message and nothing else; the committed line carries it inline.
	if result.Preview && result.Prepared != git.OpNone {
		out.Warn("this is git's own %s message, used verbatim", result.Prepared)
	}
	return nil
}
