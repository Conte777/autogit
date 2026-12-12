package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"

	"github.com/spf13/cobra"

	"github.com/Conte777/autogit/internal/config"
	"github.com/Conte777/autogit/internal/preset"
	"github.com/Conte777/autogit/internal/ui"
)

func initCmd(g *globals, out *ui.UI) *cobra.Command {
	var detect bool
	cmd := &cobra.Command{
		Use:   "init",
		Short: "Set up a new global configuration interactively",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			var suggestion conventions
			if detect {
				var err error
				suggestion, err = detectConventions(cmd.Context(), g, out)
				if err != nil || !prompterFor(g, out).Interactive() {
					return err
				}
			}
			if !prompterFor(g, out).Interactive() {
				return &usageError{errors.New("init requires an interactive terminal")}
			}
			return runInit(cmd.Context(), g, out, suggestion)
		},
	}
	cmd.Flags().BoolVar(&detect, "detect", false, "suggest defaults from local commit history")
	return cmd
}

func runInit(ctx context.Context, g *globals, out *ui.UI, suggestion conventions) error {
	path := (config.Options{GlobalPath: g.confPath, Env: g.env}).GlobalConfigPath()
	if path == "" {
		return &config.Error{Err: errors.New("no global config path; use --config")}
	}
	if _, err := os.Lstat(path); err == nil || !errors.Is(err, os.ErrNotExist) {
		return &config.Error{Err: fmt.Errorf("cannot create %s; check access or edit the existing file", path)}
	}
	cfg := config.Default()
	var options []ui.Option
	names := config.ProviderNames()
	for i, name := range names {
		label := name
		switch name {
		case "claude-cli", "codex-cli":
			binary := cfg.Providers.ClaudeCLI.Binary
			if name == "codex-cli" {
				binary = cfg.Providers.CodexCLI.Binary
			}
			if _, err := exec.LookPath(binary); err == nil {
				label += " (installed)"
			} else {
				label += " (not found)"
			}
		default:
			if config.APIKey(name, g.env) != "" {
				label += " (key detected)"
			} else {
				spec, _ := config.LookupProvider(name)
				label += " (needs " + spec.EnvKey + ")"
			}
		}
		options = append(options, ui.Option{Key: strconv.Itoa(i + 1), Label: label})
	}
	options = append(options, ui.Option{Key: "l", Label: "local OpenAI-compatible model"})
	choice, err := out.Choose("Choose a provider", options)
	if err != nil {
		return err
	}
	doc := map[string]any{"$schema": config.SchemaURL}
	if choice == "l" {
		cfg.Provider = "openai"
		local := &cfg.Providers.OpenAI
		local.NoAuth = true
		server, chooseErr := out.Choose("Local server", []ui.Option{{Key: "o", Label: "Ollama"}, {Key: "l", Label: "LM Studio"}})
		if chooseErr != nil {
			return chooseErr
		}
		local.BaseURL = "http://127.0.0.1:11434/v1"
		if server == "l" {
			local.BaseURL = "http://127.0.0.1:1234/v1"
		}
		local.Model, err = out.Text("Installed model name:", "")
		if err != nil {
			return err
		}
		if local.Model == "" {
			return &usageError{errors.New("a local model name is required")}
		}
		doc["providers"] = map[string]any{"openai": local}
	} else {
		i, _ := strconv.Atoi(choice)
		cfg.Provider = names[i-1]
	}
	options = nil
	for _, name := range preset.Names() {
		options = append(options, ui.Option{Key: name, Label: name})
	}
	if suggestion.preset != "" {
		use, chooseErr := out.Confirm("Use detected format "+suggestion.preset+"?", true)
		if chooseErr != nil {
			return chooseErr
		}
		if use {
			cfg.Preset = suggestion.preset
		} else {
			suggestion.preset = ""
		}
	}
	if suggestion.preset == "" {
		cfg.Preset, err = out.Choose("Commit format", options)
	}
	if err != nil {
		return err
	}
	cfg.Confirm, err = out.Confirm("Confirm before committing?", false)
	if err != nil {
		return err
	}
	if suggestion.language == "" {
		suggestion.language = "English"
	}
	cfg.Language, err = out.Text("Commit language", suggestion.language)
	if err != nil {
		return err
	}
	doc["provider"], doc["preset"], doc["confirm"], doc["language"] = cfg.Provider, cfg.Preset, cfg.Confirm, cfg.Language
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	check, err := out.Confirm("Check the provider now with a ping?", true)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return &config.Error{Err: err}
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // user-selected global config
	if err != nil {
		return &config.Error{Err: err}
	}
	_, err = f.Write(append(data, '\n'))
	closeErr := f.Close()
	if err = errors.Join(err, closeErr); err != nil {
		return &config.Error{Err: err}
	}
	out.Print("Saved %s", path)
	if check {
		return checkProvider(ctx, &cfg, g.env, diagnostics{terminal: out})
	}
	return nil
}
