// Package config layers the settings: built-in defaults, the global file, the
// repository file, environment, then flags. The repository file is untrusted —
// anyone can clone a repo carrying one — so it may only touch formatting.
package config

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/Conte777/autogit/internal/preset"
)

// SchemaURL is the $schema value autogit writes into generated config files.
const SchemaURL = "https://raw.githubusercontent.com/Conte777/autogit/main/schema/config.schema.json"

// Config is the whole configuration surface, and the source of the JSON schema.
type Config struct {
	Fallback          []string                  `json:"fallback,omitempty" jsonschema:"ordered backup providers for transient errors; global only"`
	ScanSecrets       bool                      `json:"scanSecrets" jsonschema:"require Gitleaks before generation; global only"`
	Stats             bool                      `json:"stats" jsonschema:"record anonymous local generation counters; global only"`
	Schema            string                    `json:"$schema,omitempty" jsonschema:"URL of the JSON schema for this file"`
	Provider          string                    `json:"provider,omitempty" jsonschema:"which provider answers; global config only"`
	Preset            string                    `json:"preset,omitempty" jsonschema:"name of the commit/branch format"`
	Language          string                    `json:"language,omitempty" jsonschema:"language for commit descriptions and bodies"`
	Split             string                    `json:"split,omitempty" jsonschema:"CLI commit splitting: off, ask or always"`
	Confirm           bool                      `json:"confirm" jsonschema:"ask before committing; honoured only on an interactive terminal"`
	PreparedMessage   bool                      `json:"preparedMessage" jsonschema:"commit the message git prepared for a merge, squash merge, cherry-pick or revert instead of generating one"`
	Attempts          int                       `json:"attempts,omitempty" jsonschema:"how many times the model may be asked to fix its output"`
	Timeout           Duration                  `json:"timeout,omitempty" jsonschema:"budget for one generation, e.g. 90s"`
	ProtectedBranches []string                  `json:"protectedBranches,omitempty" jsonschema:"protected branches for MCP and the Claude Code hook"`
	Diff              Diff                      `json:"diff"`
	MCP               MCP                       `json:"mcp"`
	Providers         Providers                 `json:"providers"`
	Presets           map[string]PresetOverride `json:"presets,omitempty" jsonschema:"per-preset overrides, merged over the built-in of the same name"`
	Workspaces        []Workspace               `json:"workspaces,omitempty" jsonschema:"settings scoped to a directory tree; global config only"`

	// presetLayers keeps overrides in the order they were declared, together
	// with the directory each came from, because prompt paths resolve against
	// the file that declared them.
	presetLayers []presetLayer
	// sources lists the config files that were actually read, for `doctor`.
	origins          map[string]string
	sources          []string
	workspaceMatches []string
	// env is the environment Load read, kept so that a `~` in a prompt path
	// expands against the same one rather than the process's.
	env func(string) (string, bool)
}

// Diff controls how much of the change the model gets to see.
type Diff struct {
	MaxBytes         int      `json:"maxBytes,omitempty" jsonschema:"truncation budget for the diff text"`
	Context          int      `json:"context,omitempty" jsonschema:"lines of context per hunk"`
	IgnoreSubmodules bool     `json:"ignoreSubmodules"`
	ExcludePathspecs []string `json:"excludePathspecs,omitempty" jsonschema:"git pathspecs kept out of the diff body; the file list stays complete"`
}

// MCP configures the MCP server. Global config only: a repository that could
// set this would be handing an agent the right to commit on the very branches
// the same file declares protected.
type MCP struct {
	Split                bool `json:"split" jsonschema:"automatically group staged files into commits"`
	AllowProtectedBranch bool `json:"allowProtectedBranch" jsonschema:"let the commit tool commit to a protected branch with explicit user approval, instead of refusing"`
}

// Providers is the per-provider settings. API keys are deliberately absent:
// they come from the environment only.
type Providers struct {
	Anthropic HTTPProvider `json:"anthropic"`
	ClaudeCLI ClaudeCLI    `json:"claude-cli"`
	CodexCLI  CodexCLI     `json:"codex-cli"`
	OpenAI    HTTPProvider `json:"openai"`
	Gemini    HTTPProvider `json:"gemini"`
}

// HTTPProvider configures one of the API-key providers.
type HTTPProvider struct {
	NoAuth    bool   `json:"noAuth,omitempty" jsonschema:"omit the environment key for a keyless custom endpoint"`
	Model     string `json:"model,omitempty"`
	BaseURL   string `json:"baseUrl,omitempty" jsonschema:"override for self-hosted or compatible endpoints"`
	MaxTokens int    `json:"maxTokens,omitempty"`
}

// ClaudeCLI configures the subscription path through the user's own binary.
type ClaudeCLI struct {
	Binary    string   `json:"binary,omitempty"`
	Model     string   `json:"model,omitempty"`
	ExtraArgs []string `json:"extraArgs,omitempty"`
	Thinking  bool     `json:"thinking" jsonschema:"let the model think before it answers; off keeps one turn short and predictable"`
}

type CodexCLI struct {
	Binary string `json:"binary,omitempty"`
	Model  string `json:"model,omitempty" jsonschema:"Codex model; omitted uses the CLI default, not the user config"`
}

// PresetOverride is a partial preset kept as raw JSON so it can be decoded on
// top of the built-in it names.
type PresetOverride struct{ raw json.RawMessage }

func (p PresetOverride) MarshalJSON() ([]byte, error) {
	if len(p.raw) == 0 {
		return []byte("{}"), nil
	}
	return p.raw, nil
}

func (p *PresetOverride) UnmarshalJSON(b []byte) error {
	p.raw = append(json.RawMessage(nil), b...)
	return nil
}

type presetLayer struct {
	dir        string
	confinedTo string
	defs       map[string]PresetOverride
}

// Duration is a time.Duration written as a Go duration string.
type Duration time.Duration

func (d Duration) MarshalJSON() ([]byte, error) {
	return json.Marshal(time.Duration(d).String())
}

func (d *Duration) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return fmt.Errorf("timeout must be a duration string like \"90s\"")
	}
	parsed, err := time.ParseDuration(s)
	if err != nil {
		return fmt.Errorf("invalid duration %q: %w", s, err)
	}
	*d = Duration(parsed)
	return nil
}

// Duration converts back to the stdlib type.
func (d Duration) Duration() time.Duration { return time.Duration(d) }

// Default is the configuration autogit uses with no files at all.
func Default() Config {
	return Config{
		Provider:          "claude-cli",
		Preset:            "conventional",
		Confirm:           false,
		Split:             "off",
		PreparedMessage:   true,
		Attempts:          3,
		Timeout:           Duration(90 * time.Second),
		ProtectedBranches: []string{"main", "master", "develop", "stage", "staging", "release/*"},
		Diff: Diff{
			MaxBytes:         40000,
			Context:          3,
			IgnoreSubmodules: true,
			ExcludePathspecs: []string{
				":(exclude)*.lock",
				":(exclude)go.sum",
				":(exclude)package-lock.json",
				":(exclude)pnpm-lock.yaml",
				":(exclude)yarn.lock",
			},
		},
		Providers: defaultProviders(),
	}
}

// Sources lists the config files that were read, nearest last.
func (c *Config) Sources() []string { return c.sources }

// WorkspaceMatches lists the workspace rules that covered the repository,
// nearest last.
func (c *Config) WorkspaceMatches() []string { return c.workspaceMatches }

// Preset resolves the effective preset: the built-in of that name with every
// declared override decoded on top, prompt paths already made absolute.
func (c *Config) ResolvePreset() (preset.Preset, error) {
	p, ok := preset.Builtin(c.Preset)
	if !ok {
		// A preset unknown to the binary is still usable if a layer defines it
		// in full, but it needs somewhere to start.
		if !c.definedInLayers(c.Preset) {
			return preset.Preset{}, &Error{
				fmt.Errorf("unknown preset %q; built in: %v", c.Preset, preset.Names()),
			}
		}
		p = preset.Empty(c.Preset)
	}

	for _, layer := range c.presetLayers {
		override, ok := layer.defs[c.Preset]
		if !ok || len(override.raw) == 0 {
			continue
		}
		commit, branch := p.Commit.Prompt, p.Branch.Prompt
		p.Commit.Prompt, p.Branch.Prompt = "", ""
		if err := decodeStrict(override.raw, &p); err != nil {
			return preset.Preset{}, &Error{fmt.Errorf("presets.%s: %w", c.Preset, err)}
		}
		if err := layer.resolvePrompts(&p, commit, branch, c.env); err != nil {
			return preset.Preset{}, &Error{fmt.Errorf("presets.%s: %w", c.Preset, err)}
		}
	}

	if err := p.Validate(); err != nil {
		return preset.Preset{}, &Error{fmt.Errorf("presets.%s: %w", c.Preset, err)}
	}
	return p, nil
}

func (c *Config) definedInLayers(name string) bool {
	for _, layer := range c.presetLayers {
		if _, ok := layer.defs[name]; ok {
			return true
		}
	}
	return false
}

func (l presetLayer) resolvePrompts(p *preset.Preset, commit, branch string, env func(string) (string, bool)) error {
	for _, entry := range []struct {
		key       string
		path      *string
		inherited string
	}{
		{"commit.prompt", &p.Commit.Prompt, commit},
		{"branch.prompt", &p.Branch.Prompt, branch},
	} {
		if *entry.path == "" {
			*entry.path = entry.inherited
			continue
		}
		resolved, err := l.promptPath(*entry.path, env)
		if err != nil {
			return fmt.Errorf("%s: %w", entry.key, err)
		}
		*entry.path = resolved
	}
	return nil
}

func (l presetLayer) promptPath(declared string, env func(string) (string, bool)) (string, error) {
	if l.confinedTo != "" {
		if _, ok := RepoPromptPath(l.confinedTo, declared); !ok {
			return "", fmt.Errorf("%q is outside the repository; "+
				"a repository config may only name a prompt file inside the repository itself", declared)
		}
	}
	return resolvePath(declared, l.dir, env), nil
}

// RepoPromptPath returns the repository-relative target of a prompt path.
// Unresolved paths keep their declared spelling, so writes still need os.Root.
func RepoPromptPath(dir, path string) (string, bool) {
	if path == "~" || strings.HasPrefix(path, "~/") || filepath.IsAbs(path) {
		return "", false
	}
	full := filepath.Join(dir, path)
	if _, ok := relativeWithin(dir, full); !ok {
		return "", false
	}
	target, err := filepath.EvalSymlinks(full)
	if err != nil {
		return path, true
	}
	realDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", false
	}
	return relativeWithin(realDir, target)
}

func relativeWithin(dir, path string) (string, bool) {
	rel, err := filepath.Rel(dir, path)
	return rel, err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
