package cli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Conte777/autogit/assets"
	"github.com/Conte777/autogit/internal/config"
	"github.com/Conte777/autogit/internal/ui"
)

func TestPresetEjectPrintsAManualMerge(t *testing.T) {
	dir := initRepo(t)
	var fragment, messages strings.Builder
	cmd := presetEjectCmd(&globals{repo: dir}, ui.New(&fragment, &messages, strings.NewReader(""), false))
	cmd.SetArgs([]string{"conventional"})
	if err := cmd.ExecuteContext(t.Context()); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(messages.String(), "--write") {
		t.Errorf("suggested re-running a command that refuses existing prompts: %s", &messages)
	}
	if _, err := os.Stat(filepath.Join(dir, config.FileName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("plain eject touched the config: %v", err)
	}
	writeFile(t, dir, config.FileName, fragment.String())
	checkEjectedPreset(t, dir, "conventional")
}

func TestPresetEjectWriteMergesOverrides(t *testing.T) {
	dir := initRepo(t)
	writeFile(t, dir, config.FileName, `{
		"language": "German",
		"diff": {"context": 9007199254740993},
		"presets": {
			"conventional": {"branch": {"prompt": "custom/branch.md"}},
			"ticket": {"commit": {"maxSubject": 45}}
		}
	}`)
	if err := runRoot(t, "-C", dir, "preset", "eject", "ticket", "--write"); err != nil {
		t.Fatal(err)
	}
	cfg := checkEjectedPreset(t, dir, "ticket")
	p, err := cfg.ResolvePreset()
	if err != nil || p.Commit.MaxSubject != 45 || cfg.Language != "German" || cfg.Diff.Context != 9007199254740993 {
		t.Fatalf("lost overrides: language %q, context %d, maxSubject %d, err %v", cfg.Language, cfg.Diff.Context, p.Commit.MaxSubject, err)
	}
	cfg.Preset = "conventional"
	other, err := cfg.ResolvePreset()
	if err != nil || other.Branch.Prompt != filepath.Join(dir, "custom/branch.md") {
		t.Errorf("other preset's branch prompt = %q, err %v", other.Branch.Prompt, err)
	}
}

func checkEjectedPreset(t *testing.T, dir, name string) *config.Config {
	t.Helper()
	cfg, err := config.Load(config.Options{RepoRoot: dir, Env: envOf(nil)})
	if err != nil {
		t.Fatal(err)
	}
	p, err := cfg.ResolvePreset()
	if err != nil || cfg.Preset != name {
		t.Fatalf("preset = %q, want %q, err %v", cfg.Preset, name, err)
	}
	for op, path := range map[string]string{"commit": p.Commit.Prompt, "branch": p.Branch.Prompt} {
		if path != filepath.Join(dir, ".autogit/prompts", op+".md") {
			t.Fatalf("%s prompt path = %q", op, path)
		}
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		want, err := assets.Presets.ReadFile("presets/" + name + "/" + op + ".md")
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("%s does not match the built-in %s prompt: %v", path, name, err)
		}
	}
	return cfg
}

func TestPresetEjectFollowsPromptDirectoryLinksOnlyInsideTheRepo(t *testing.T) {
	for _, location := range []string{"inside", "outside"} {
		t.Run(location, func(t *testing.T) {
			dir := initRepo(t)
			parent := dir
			if location == "outside" {
				parent = t.TempDir()
			}
			target := filepath.Join(parent, "templates")
			if err := os.Mkdir(target, 0o750); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(filepath.Join(dir, ".autogit"), 0o750); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, filepath.Join(dir, ".autogit/prompts")); err != nil {
				t.Fatal(err)
			}

			err := runRoot(t, "-C", dir, "preset", "eject", "conventional", "--write")
			if location == "inside" {
				if err != nil {
					t.Fatal(err)
				}
				checkEjectedPreset(t, dir, "conventional")
				return
			}
			if err == nil {
				t.Fatal("eject accepted a prompt directory outside the repository")
			}
			if files, err := os.ReadDir(target); err != nil || len(files) != 0 {
				t.Errorf("outside directory changed: %v, %v", files, err)
			}
			if _, err := os.Stat(filepath.Join(dir, config.FileName)); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("config was created: %v", err)
			}
		})
	}
}

func TestPresetEjectRefusesExistingPromptsBeforeWriting(t *testing.T) {
	for _, name := range []string{"commit.md", "branch.md"} {
		t.Run(name, func(t *testing.T) {
			dir := initRepo(t)
			path := writeFile(t, dir, ".autogit/prompts/"+name, "edited")
			err := runRoot(t, "-C", dir, "preset", "eject", "conventional", "--write")
			if err == nil || !strings.Contains(err.Error(), name) {
				t.Fatalf("expected a conflict with %s, got %v", name, err)
			}
			if data, err := os.ReadFile(path); err != nil || string(data) != "edited" {
				t.Errorf("existing prompt changed: %q, %v", data, err)
			}
			if files, err := os.ReadDir(filepath.Dir(path)); err != nil || len(files) != 1 {
				t.Errorf("partial export: %v, %v", files, err)
			}
			if _, err := os.Stat(filepath.Join(dir, config.FileName)); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("config was created: %v", err)
			}
		})
	}
}

func TestPresetEjectWriteRejectsBadConfigBeforeExport(t *testing.T) {
	for _, input := range []string{
		`null`, `[]`, `{"preset":`, `{} {}`, `{"preset":[]}`,
		`{"presets":{"ticket":{"branch":"edited"}}}`,
		`{"presets":{"ticket":{"commit":{"prompt":42}}}}`,
	} {
		t.Run(input, func(t *testing.T) {
			dir := initRepo(t)
			path := writeFile(t, dir, config.FileName, input)
			err := runRoot(t, "-C", dir, "preset", "eject", "ticket", "--write")
			if ExitCode(err) != ExitConfig || !strings.Contains(err.Error(), config.FileName) {
				t.Errorf("got exit %d (%v), want config error for %s", ExitCode(err), err, config.FileName)
			}
			if data, err := os.ReadFile(path); err != nil || string(data) != input {
				t.Errorf("config changed: %q, %v", data, err)
			}
			if _, err := os.Stat(filepath.Join(dir, ".autogit")); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("export created the prompts directory: %v", err)
			}
		})
	}
}
