package cli

import (
	"context"
	"errors"

	"github.com/Conte777/autogit/internal/config"
	"github.com/Conte777/autogit/internal/ui"
	"github.com/spf13/cobra"
)

func loadSettings(ctx context.Context, g *globals) (*config.Config, error) {
	opts := config.Options{GlobalPath: g.confPath, Env: g.env, Explain: true}
	if repo, err := openRepo(ctx, g.repo, ui.Noop{}); err == nil {
		opts.RepoRoot = repo.Root()
	} else if errors.Is(err, context.Canceled) || g.repo != "" {
		return nil, err
	}
	cfg, err := config.Load(opts)
	if err != nil {
		return nil, err
	}
	applyFlags(cfg, g)
	return cfg, nil
}

func configCmd(g *globals, out *ui.UI) *cobra.Command {
	cmd := &cobra.Command{Use: "config", Short: "Inspect configuration"}
	cmd.AddCommand(&cobra.Command{Use: "explain", Short: "Show resolved settings and where they came from", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		cfg, err := loadSettings(cmd.Context(), g)
		if err != nil {
			return err
		}
		settings, err := cfg.Settings()
		if err != nil {
			return err
		}
		for _, s := range settings {
			out.Print("%-40s %s  (%s)", s.Key, s.Value, s.Source)
		}
		return nil
	}})
	return cmd
}
