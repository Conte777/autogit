package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/Conte777/autogit/internal/app"
	"github.com/Conte777/autogit/internal/config"
	"github.com/Conte777/autogit/internal/gen"
	"github.com/Conte777/autogit/internal/git"
	"github.com/Conte777/autogit/internal/provider"
	"github.com/Conte777/autogit/internal/ui"
)

func doctorCmd(g *globals, out *ui.UI) *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "Check the configuration and whether the selected provider answers",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !asJSON {
				return runDoctor(cmd.Context(), g, out)
			}
			report := map[string]any{}
			err := diagnose(cmd.Context(), g, diagnostics{fields: report})
			report["ok"] = err == nil
			report["exitCode"] = ExitCode(err)
			if err != nil {
				report["error"] = err.Error()
			}
			if writeErr := out.JSON(report); writeErr != nil {
				return writeErr
			}
			return err
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print a JSON report")
	return cmd
}

func runDoctor(ctx context.Context, g *globals, out *ui.UI) error {
	return diagnose(ctx, g, diagnostics{terminal: out})
}

type diagnostics struct {
	terminal *ui.UI
	fields   map[string]any
}

func (d diagnostics) show(key, format string, args ...any) {
	value := fmt.Sprintf(format, args...)
	if d.fields != nil {
		d.fields[key] = value
		return
	}
	if key == "hint" {
		key = ""
	}
	d.terminal.Print("%-13s%s", key, value)
}

func diagnose(ctx context.Context, g *globals, out diagnostics) error {
	repoRoot := ""
	var repo *git.Repo
	if opened, err := openRepo(ctx, g.repo, ui.Noop{}); err == nil {
		repo = opened
		repoRoot = repo.Root()
		out.show("repository", "%s", repoRoot)
		reportBranch(ctx, out, repo)
	} else if errors.Is(err, context.Canceled) {
		return err
	} else {
		out.show("repository", "none (%v)", err)
	}

	opts := config.Options{RepoRoot: repoRoot, GlobalPath: g.confPath, Env: g.env}
	schemaErr := reportSchema(out, config.CheckFiles(opts))

	cfg, err := config.Load(opts)
	if err != nil {
		out.show("config", "BROKEN: %v", err)
		return err
	}
	applyFlags(cfg, g)

	sources := cfg.Sources()
	if len(sources) == 0 {
		out.show("config", "built-in defaults only")
	} else {
		out.show("config", "%s", strings.Join(sources, ", "))
	}
	reportWorkspaces(out, cfg, repoRoot)

	// After the config, because whether a prepared message will actually be
	// used is a configuration answer, not a repository one.
	if repo != nil {
		reportState(ctx, out, repo, cfg.PreparedMessage)
	}

	if _, err := cfg.ResolvePreset(); err != nil {
		out.show("preset", "BROKEN: %v", err)
		return err
	}
	out.show("preset", "%s", cfg.Preset)
	out.show("provider", "%s (model %s)", cfg.Provider, cfg.Model())

	if err := checkProvider(ctx, cfg, g.env, out); err != nil {
		return err
	}
	// A document the schema rejects still loaded, so the report above is worth
	// finishing — but `timeout: "-5m"` parses and then kills every generation,
	// and a caller branching on the exit code has to hear about it.
	return schemaErr
}

// reportWorkspaces names the rules that scoped the settings to this
// repository. A rule that silently changes the preset is worse than no rule.
func reportWorkspaces(out diagnostics, cfg *config.Config, repoRoot string) {
	if len(cfg.Workspaces) == 0 {
		return
	}
	if repoRoot == "" {
		out.show("workspaces", "%d declared, not matched without a repository", len(cfg.Workspaces))
		return
	}
	if matched := cfg.WorkspaceMatches(); len(matched) > 0 {
		out.show("workspaces", "%s", strings.Join(matched, ", "))
		return
	}
	out.show("workspaces", "%d declared, none cover this repository", len(cfg.Workspaces))
}

// reportSchema prints the verdict on each config file and returns the first
// failure, so that a config nothing else objects to still fails the run.
func reportSchema(out diagnostics, checks []config.FileCheck) error {
	var first error
	for _, c := range checks {
		if c.Err == nil {
			continue
		}
		out.show("schema", "BROKEN: %s: %v", c.Path, c.Err)
		if first == nil {
			first = &config.Error{Err: fmt.Errorf("%s: %w", c.Path, c.Err)}
		}
	}
	if len(checks) > 0 && first == nil {
		out.show("schema", "%s", "ok")
	}
	return first
}

func reportState(ctx context.Context, out diagnostics, repo *git.Repo, passthrough bool) {
	st, err := repo.State(ctx)
	if err != nil {
		out.show("state", "unknown: %v", err)
		return
	}
	_, op, err := app.CheckCommitState(ctx, repo, st, passthrough)
	if err == nil {
		err = app.RequireResolved(ctx, repo)
	}
	var blocked *git.StateError
	switch {
	case errors.As(err, &blocked):
		out.show("state", "BLOCKED: %v", blocked)
	case err != nil:
		out.show("state", "unknown: %v", err)
	case op == git.OpPrepared:
		out.show("state", "a message is prepared; git's own will be used")
	case op != git.OpNone:
		out.show("state", "%s in progress; git's own message will be used", op)
	case !passthrough && st.HasPreparedMessage():
		out.show("state", "%s in progress; preparedMessage is off, a message will be generated", st.Op)
	case st.HasPreparedMessage():
		out.show("state", "no usable Git message. A message will be generated from staged changes")
	default:
		out.show("state", "clean")
	}
}

func reportBranch(ctx context.Context, out diagnostics, repo *git.Repo) {
	branch, err := repo.Current(ctx)
	if err != nil {
		out.show("branch", "unknown: %v", err)
		return
	}
	if branch.Detached {
		out.show("branch", "detached at %s", branch.Name)
		return
	}
	out.show("branch", "%s", branch.Name)
}

// checkProvider does a real round trip. A provider that cannot answer is the
// single most common failure, and the fix is usually to switch to another one.
func checkProvider(ctx context.Context, cfg *config.Config, env func(string) (string, bool), out diagnostics) error {
	p, err := provider.Build(cfg, env, nil)
	if err != nil {
		out.show("liveness", "UNAVAILABLE: %v", err)
		out.show("hint", "%s", switchHint(cfg.Provider))
		return &config.Error{Err: err}
	}

	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	start := time.Now()
	_, err = gen.Generate(ctx, p, gen.Request{
		System:    "Reply with exactly the word: ok",
		Prompt:    "ping",
		Attempts:  1,
		Validator: wordValidator{"ok"},
	})
	if err != nil {
		var fail *gen.FailureError
		if errors.As(err, &fail) {
			// It answered, just not with the word we asked for — the transport
			// is fine, which is all doctor is testing.
			out.show("liveness", "ok in %s (answered %q)", time.Since(start).Round(time.Millisecond), fail.Last)
			return nil
		}
		out.show("liveness", "FAILED: %v", err)
		out.show("hint", "%s", switchHint(cfg.Provider))
		return err
	}
	out.show("liveness", "ok in %s", time.Since(start).Round(time.Millisecond))
	return nil
}

type wordValidator struct{ want string }

func (v wordValidator) Check(raw string) (string, []string) {
	got := strings.ToLower(strings.TrimSpace(raw))
	if got == v.want {
		return got, nil
	}
	return got, []string{fmt.Sprintf("reply with exactly %q", v.want)}
}

func switchHint(current string) string {
	var others []string
	for _, name := range provider.Names() {
		if name != current {
			others = append(others, name)
		}
	}
	return fmt.Sprintf("try another provider: --provider %s, or set \"provider\" in the config file",
		strings.Join(others, " | "))
}
