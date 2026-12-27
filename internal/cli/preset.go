package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Conte777/autogit/internal/config"
	"github.com/Conte777/autogit/internal/preset"
	"github.com/Conte777/autogit/internal/ui"
)

const ejectDir = ".autogit/prompts"

func presetCmd(g *globals, out *ui.UI) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "preset",
		Short: "Inspect and eject the built-in presets",
	}
	cmd.AddCommand(presetListCmd(out), presetEjectCmd(g, out))
	return cmd
}

func presetListCmd(out *ui.UI) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List the built-in presets",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			for _, name := range preset.Names() {
				out.Print("%s", name)
			}
			return nil
		},
	}
}

func presetEjectCmd(g *globals, out *ui.UI) *cobra.Command {
	var write bool

	cmd := &cobra.Command{
		Use:               "eject NAME",
		ValidArgsFunction: cobra.FixedCompletions(preset.Names(), cobra.ShellCompDirectiveNoFileComp),
		Short:             "Copy a preset's prompts into the repository so they can be edited",
		Args:              cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := args[0]
			if _, ok := preset.Builtin(name); !ok {
				return &usageError{fmt.Errorf("unknown preset %q; built in: %v", name, preset.Names())}
			}
			repo, err := openRepo(cmd.Context(), g.repo, prompterFor(g, out))
			if err != nil {
				return err
			}

			root, err := os.OpenRoot(repo.Root())
			if err != nil {
				return err
			}
			defer func() { _ = root.Close() }()
			return ejectPreset(root, name, write, out)
		},
	}

	cmd.Flags().BoolVar(&write, "write", false, "add the prompt paths to "+config.FileName)
	return cmd
}

type ejectedPrompt struct {
	op, path, target, text string
}

func ejectPreset(root *os.Root, name string, write bool, out *ui.UI) (retErr error) {
	// os.Root rejects even in-repository absolute symlinks. Resolve only the
	// directory so an existing prompt symlink still counts as a conflict.
	dir, ok := config.RepoPromptPath(root.Name(), ejectDir)
	if !ok {
		return fmt.Errorf("%s is outside the repository", ejectDir)
	}
	var prompts []ejectedPrompt
	for _, op := range []string{"commit", "branch"} {
		path := ejectDir + "/" + op + ".md"
		target := filepath.Join(dir, op+".md")
		if _, err := root.Lstat(target); err == nil {
			return fmt.Errorf("%s already exists; move it aside before ejecting", path)
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		src, err := preset.EmbeddedPrompt(name, op)
		if err != nil {
			return err
		}
		prompts = append(prompts, ejectedPrompt{op: op, path: path, target: target, text: src})
	}
	data, err := ejectConfig(root, name, prompts, write)
	if err != nil {
		return &config.Error{Err: fmt.Errorf("%s: %w", config.FileName, err)}
	}

	if err := root.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	for _, prompt := range prompts {
		f, err := root.OpenFile(prompt.target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return err
		}
		// Only files created by this invocation can be rolled back.
		defer func() {
			if retErr != nil {
				retErr = errors.Join(retErr, root.Remove(prompt.target))
			}
		}()
		_, writeErr := f.WriteString(prompt.text)
		if err := errors.Join(writeErr, f.Close()); err != nil {
			return err
		}
	}
	if write {
		if err := root.WriteFile(config.FileName, append(data, '\n'), 0o600); err != nil {
			return &config.Error{Err: err}
		}
	}
	for _, prompt := range prompts {
		out.Warn("wrote %s", prompt.path)
	}
	if write {
		out.Warn("updated %s", config.FileName)
	} else {
		out.Print("%s", data)
		out.Warn("merge the fragment above into %s", config.FileName)
	}
	return nil
}

// The printed fragment and --write set the same keys. Only --write needs
// the existing repository config.
func ejectConfig(root *os.Root, name string, prompts []ejectedPrompt, write bool) ([]byte, error) {
	doc := map[string]any{}
	if write {
		var err error
		doc, err = readEjectConfig(root)
		if err != nil {
			return nil, err
		}
	}
	if err := setEjectString(doc, name, "preset"); err != nil {
		return nil, err
	}
	for _, prompt := range prompts {
		if err := setEjectString(doc, prompt.path, "presets", name, prompt.op, "prompt"); err != nil {
			return nil, err
		}
	}
	return json.MarshalIndent(doc, "", "  ")
}

func readEjectConfig(root *os.Root) (map[string]any, error) {
	info, err := root.Lstat(config.FileName)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]any{"$schema": config.SchemaURL}, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("expected a regular file")
	}
	// Check write access before creating the prompts, without truncating the file.
	f, err := root.OpenFile(config.FileName, os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	dec := json.NewDecoder(f)
	dec.UseNumber()
	var doc map[string]any
	if err := dec.Decode(&doc); err != nil {
		return nil, err
	}
	if doc == nil {
		return nil, errors.New("expected a JSON object")
	}
	if err := dec.Decode(new(json.RawMessage)); !errors.Is(err, io.EOF) {
		return nil, errors.New("trailing content after the JSON object")
	}
	return doc, nil
}

func setEjectString(doc map[string]any, value string, path ...string) error {
	for i, key := range path[:len(path)-1] {
		if _, exists := doc[key]; !exists {
			doc[key] = map[string]any{}
		}
		var ok bool
		doc, ok = doc[key].(map[string]any)
		if !ok {
			return fmt.Errorf("%s must be an object", strings.Join(path[:i+1], "."))
		}
	}
	key := path[len(path)-1]
	old, exists := doc[key]
	if _, ok := old.(string); exists && !ok {
		return fmt.Errorf("%s must be a string", strings.Join(path, "."))
	}
	doc[key] = value
	return nil
}
