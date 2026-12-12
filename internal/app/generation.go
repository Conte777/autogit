package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/Conte777/autogit/internal/config"
	"github.com/Conte777/autogit/internal/gen"
)

func scan(ctx context.Context, input string) error {
	// Never let a checkout supply .gitleaks.toml or .gitleaksignore.
	dir, err := os.MkdirTemp("", "autogit-scan-")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(dir) }()
	cmd := exec.CommandContext(ctx, "gitleaks", "stdin", "--no-banner", "--redact", "--ignore-gitleaks-allow", "--exit-code", "42")
	cmd.Dir = dir
	cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
	cmd.Stdin = strings.NewReader(input)
	if err = cmd.Run(); err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if cmd.ProcessState != nil && cmd.ProcessState.ExitCode() == 42 {
		return &config.Error{Err: errors.New("potential secret in model input; request blocked")}
	}
	return &config.Error{Err: fmt.Errorf("secret scan failed; install Gitleaks with stdin support: %w", err)}
}

func transient(err error) bool {
	var failure *gen.ProviderError
	if !errors.As(err, &failure) {
		return false
	}
	var exhausted interface{ Retryable() bool }
	if errors.As(err, &exhausted) && exhausted.Retryable() {
		return true
	}
	if failure.Provider != "claude-cli" && failure.Provider != "codex-cli" {
		return false
	}
	text := strings.ToLower(failure.Err.Error())
	for _, reason := range []string{"rate limit", "rate_limit", "usage limit", "overloaded", "too many requests", "connection reset", "temporarily unavailable", "timed out"} {
		if strings.Contains(text, reason) {
			return true
		}
	}
	return false
}

func (a *App) tryProviders(ctx context.Context, req gen.Request) (gen.Result, error) {
	if a.cfg.ScanSecrets {
		if err := scan(ctx, req.System+"\n"+req.Prompt); err != nil {
			return gen.Result{}, err
		}
	}
	p := a.provider
	for i := 0; ; i++ {
		start := time.Now()
		var rejected int
		attempt := req
		if a.Record != nil {
			attempt.Validator = observedValidator{req.Validator, func(_ string, problems []string) {
				if len(problems) > 0 {
					rejected++
				}
			}}
		}
		result, err := gen.Generate(ctx, p, attempt)
		if a.Record != nil {
			a.Record(p.Name(), time.Since(start), rejected, err == nil)
		}
		if ctx.Err() != nil || !transient(err) || i >= len(a.cfg.Fallback) || a.Fallback == nil {
			return result, err
		}
		next := a.cfg.Fallback[i]
		p, err = a.Fallback(next)
		if err != nil {
			return gen.Result{}, &config.Error{Err: fmt.Errorf("fallback %s: %w", next, err)}
		}
	}
}
