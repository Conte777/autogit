// Package app orchestrates the three operations. It is the only place where
// git, a provider and a prompt meet.
package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Conte777/autogit/internal/config"
	"github.com/Conte777/autogit/internal/gen"
	"github.com/Conte777/autogit/internal/git"
	"github.com/Conte777/autogit/internal/preset"
	"github.com/Conte777/autogit/internal/ui"
)

// App holds everything one operation needs.
type App struct {
	Fallback func(string) (gen.Provider, error)
	Record   func(provider string, elapsed time.Duration, rejected int, success bool)
	repo     *git.Repo
	cfg      *config.Config
	preset   preset.Preset
	provider gen.Provider
	// prompt is the one place that says whether there is anybody to ask.
	// Required: a nil prompt is a wiring bug, not a quiet no.
	prompt ui.Prompter
	// progress is required for the same reason; ui.Noop is the silence.
	progress ui.Progress
	history  func(ctx context.Context, n int) ([]string, error)
	observe  func(candidate string, problems []string)
}

// New assembles an App. The preset is resolved here, so a broken one is a
// construction error rather than a surprise halfway through a run.
func New(
	repo *git.Repo,
	cfg *config.Config,
	prov gen.Provider,
	prompter ui.Prompter,
	progress ui.Progress,
) (*App, error) {
	p, err := cfg.ResolvePreset()
	if err != nil {
		return nil, err
	}
	return &App{
		repo:     repo,
		cfg:      cfg,
		preset:   p,
		provider: prov,
		prompt:   prompter,
		progress: progress,
		history:  repo.Subjects,
	}, nil
}

// The two things a Progress report can be about; there are two Operations.
const (
	commitProgressLabel = "Generating commit message…"
	branchProgressLabel = "Generating branch name…"
)

func (a *App) Root() string { return a.repo.Root() }

// ErrNothingToCommit means the index is empty and nothing was asked to fill
// it. It is git's own sentinel: the index can also turn out empty at the last
// moment, inside Repo.Commit, and both losses are the same state to a caller.
var ErrNothingToCommit = git.ErrNothingToCommit

// ProtectedBranchError reports a refusal on the hook or MCP.
type ProtectedBranchError struct {
	Branch string
	Hint   string
}

func (e *ProtectedBranchError) Error() string {
	return fmt.Sprintf("branch %q is protected: %s", e.Branch, e.Hint)
}

// ErrCanceled means the user said no.
var ErrCanceled = errors.New("cancelled")

func (a *App) generate(ctx context.Context, req gen.Request) (gen.Result, error) {
	caller, timeout := ctx, a.cfg.Timeout.Duration()
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	req.Attempts = a.cfg.Attempts
	if a.observe != nil {
		req.Validator = observedValidator{req.Validator, a.observe}
	}

	result, err := a.tryProviders(ctx, req)
	// "context deadline exceeded" alone names neither the budget that ran out
	// nor the setting that holds it. Only ours is ours to explain: the caller's
	// deadline is not, and neither is a transport's own, which reports the same
	// error while this context is still running.
	if err != nil && caller.Err() == nil &&
		errors.Is(ctx.Err(), context.DeadlineExceeded) && errors.Is(err, context.DeadlineExceeded) {
		return result, fmt.Errorf("%w (%s budget; raise \"timeout\" in the config)", err, timeout)
	}
	return result, err
}

type observedValidator struct {
	gen.Validator
	observe func(candidate string, problems []string)
}

func (v observedValidator) Check(raw string) (string, []string) {
	value, problems := v.Validator.Check(raw)
	v.observe(value, problems)
	return value, problems
}
