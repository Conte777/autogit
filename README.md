# autogit

Generate git commit messages and branch names with an LLM — then check the
answer against rules you control, and commit only what passed.

```
$ autogit commit --all
committed 4f2a1c9: feat(diff): drop file bodies instead of cutting bytes
```

The generation core knows nothing about transports or message formats. Providers
and presets plug in from the outside, so switching from a Claude subscription to
your own API key is a one-line config change, not a rewrite.

- **Five providers**: `claude-cli` (your existing Claude subscription, via the
  `claude` binary), `codex-cli` (your ChatGPT subscription, via the installed
  Codex CLI), `anthropic`, `openai` (also Ollama and LM Studio through
  `baseUrl`), `gemini`.
- **CLI and agent integrations**: the Claude Code and Codex plugins start
  the local MCP server and register a `UserPromptSubmit` hook.
- **Two built-in presets**: full Conventional Commits, and a single-line
  `TICKET: description` dialect. Eject either one and edit the prompts.

---

## Install

```sh
brew install Conte777/tap/autogit
# or
go install github.com/Conte777/autogit/cmd/autogit@latest
```

Run `autogit init` to choose a provider, preset, confirmation preference
and commit language. It detects installed CLIs and key availability, offers
a test ping, and creates a new global file without overwriting an existing one.
For a local model, choose Ollama or LM Studio and enter its installed model name.
Local setup saves `noAuth: true` so the adapter omits cloud API keys.

Check that it can reach a model:

```sh
autogit doctor
```

## Use

```sh
autogit commit                # commit what is staged
autogit commit --all          # stage everything first, including untracked
autogit commit --tracked      # stage tracked files first
autogit commit --hint "avoid duplicate charges on retry"
autogit inspect               # staged files, filtered sizes and exclusions
autogit inspect --all         # preview git add -A in a temporary index
autogit commit --all --exclude local.env
autogit commit --amend        # rewrite HEAD using its full change and staged edits
autogit config explain        # effective settings with sources
autogit init --detect --no-input  # local history report only
autogit stats                 # summarize opt-in local generation data
autogit completion zsh        # also bash, fish and powershell
autogit inspect --patch       # include the diff text sent for generation
autogit split                 # same as autogit commit --split
autogit commit --dry-run      # print the message, commit nothing

autogit commit-msg            # the same code path, stopped before the commit

autogit branch CUS-1234 add user auth
autogit branch                # infer both the type and the slug from the diff
```

The CLI accepts the current branch, including protected branches, even with
`--no-input`. Remove `--force` and `-f` from existing scripts. The Claude Code
hook and MCP retain their own protected-branch rules.

If the index is empty, choose everything, tracked files, manual selection or
cancel. In manual selection, type a file number to toggle it and `d` to finish.
With staged changes, the default command uses exactly what is staged.
`inspect` reads the staged diff without calling a model. It reports excluded
bodies and truncation. Git's prepared messages skip generation altogether.

Use `--hint` on `commit` or `commit-msg` for optional author context. For MCP
pass `hint`. In Claude Code put it last, as in
`/autogit:commit all --hint avoid duplicate charges on retry`.
Every word after the flag belongs to the hint.

### Selecting changes

For ordinary generated commits, the model and Git use the same snapshot.
Changes staged while the model answers stay in the real index for the next
commit. If you unstage something during generation it still belongs to this
snapshot and the reverse change can appear staged afterwards. Changes to the
branch, HEAD or Git operation detected before recording stop the commit.
Git hooks still run. Inspect the recorded commit if a hook changes its tree.

Repeat `--exclude` for literal files or directories relative to the repository
root. Even previously staged changes under those paths stay out of this commit
and remain staged. `--amend` replaces the current commit, including when only
the message needs changing. Generation compares the proposed tree to the
first parent (the empty tree for a root commit). Rewriting a published commit
changes its ID. Both options select a single commit and reject explicit
splitting and in-progress Git operations.

`inspect --all` and ordinary `commit --dry-run --all` stage in a temporary
index. Use `--json` with `inspect`, `doctor` or `commit` for machine-readable
output. Only `inspect --patch` includes the diff text. Shell completion
suggests provider names, built-in presets and configured preset names.

`init --detect` analyzes up to 200 local non-merge subjects and reports
format counts, common scopes and the 95th percentile subject length.
It suggests a preset when a majority matches. Language suggestions use
Cyrillic and Latin script as rough hints for Russian and English. Review
them in the setup wizard. With `--no-input` it only prints the report.

### Optional global settings

```json
{
  "provider": "claude-cli",
  "fallback": ["codex-cli", "openai"],
  "scanSecrets": true,
  "stats": true
}
```

All three options default to off and are accepted only in the global file,
including workspace rules. Listing a fallback authorizes sending the same
input to that provider, even when switching from a local model to a cloud
endpoint. Transient HTTP failures after retries and recognized CLI errors
such as rate limits start a fresh session in list order. The whole chain
shares one timeout. Cancellation, validation failure and authentication
errors do not trigger fallback. `doctor` checks the primary provider.

`scanSecrets` requires Gitleaks with `gitleaks stdin` on PATH. It scans
the rendered system and user prompts before generation, in an isolated
directory with default rules. Findings or scanner failures block generation.
Files omitted from the prompt are outside this check. Keep commit hooks for
checking the actual repository content.

`stats` appends the provider name, elapsed time, rejected candidate count and
success flag per generation to `autogit/stats.jsonl` under the OS user cache
directory. It stores no prompts, file paths or messages. Cache writes are
best effort. Remove the file to reset statistics.

### Splitting commits

Set global `split` to `"off"` (default), `"ask"` or `"always"`. With two or more
staged files, `"ask"` prompts before planning. Pass `--split` or `--split=false`
to override it, including in scripts. MCP has its own global `mcp.split` boolean
(default false). The hook, previews and in-progress Git operations stay single.

The model groups whole files and may keep related changes together in one commit.
Each group gets its own validated message before the first commit. With
`confirm` enabled the terminal shows the groups together for approval.
If Git stops mid-series, earlier commits remain and the rest stays staged.
Check `git log` and `git status` before continuing.

### When git has already written the message

A merge, a `merge --squash`, a cherry-pick and a revert leave the right message
on disk before autogit is invoked — including the `--no-commit` forms, where git
writes the message but no ref to go with it. autogit commits that message
**verbatim** — no model call, no validation — and says so:

```
$ autogit commit
committed 4f2a1c9: Merge branch 'feature' (git's own merge message)
```

`Merge branch 'x'` is a convention that `git log --merges` and changelog tooling
read, and a cherry-pick's message belongs to its original author; neither is
autogit's to rewrite. No conventional-commits validator would pass either one,
so running it would burn every attempt and then reject a merge you had already
resolved correctly.

Conflicts must be resolved and staged first — `--all` against a half-resolved
merge would otherwise commit the conflict markers. That refusal is
unconditional and does not depend on `preparedMessage`.

A rebase, a bisect and a multi-commit `cherry-pick A B C` are still refused
outright: there the tool is `--continue`, and a commit from autogit would leave
the todo list unadvanced and quietly drop the remaining steps. A single-commit
pick or revert has no such list and goes through.

With `"preparedMessage": false`, autogit generates a message for a squash
merge or when only `MERGE_MSG` remains. It refuses to commit while
`MERGE_HEAD`, `CHERRY_PICK_HEAD` or `REVERT_HEAD` is present.

### Exit codes

| Code | Meaning |
|---|---|
| 0 | success, including `--dry-run` |
| 1 | internal error |
| 2 | usage error |
| 3 | not a git repository, a state that blocks committing, unresolved conflicts, a branch name already in use, or a git command that failed or timed out |
| 4 | nothing to commit |
| 5 | protected branch refusal |
| 6 | provider failure (missing binary, 401, timeout, network) |
| 7 | validation failed after every attempt |
| 8 | configuration error |
| 130 | cancelled, including Ctrl-C during a git or provider call |

## Configure

Deep-merged layers, the repository file on top of the global one. Per key:
CLI flags → `AUTOGIT_*` → `<repo>/.autogit.json` → `workspaces` → `$AUTOGIT_CONFIG`
or `~/.config/autogit/config.json` → built-in defaults.

`~/.config/autogit/config.json`:

```json
{
  "$schema": "https://raw.githubusercontent.com/Conte777/autogit/main/schema/config.schema.json",
  "provider": "claude-cli",
  "preset": "conventional",
  "confirm": false,
  "language": "English",
  "split": "off",
  "preparedMessage": true,
  "attempts": 3,
  "timeout": "90s",
  "protectedBranches": ["main", "master", "develop", "stage", "staging", "release/*"],
  "mcp": {
    "split": false,
    "allowProtectedBranch": false
  },
  "diff": {
    "maxBytes": 40000,
    "context": 3,
    "ignoreSubmodules": true,
    "excludePathspecs": [
      ":(exclude)*.lock",
      ":(exclude)go.sum",
      ":(exclude)package-lock.json",
      ":(exclude)pnpm-lock.yaml"
    ]
  },
  "providers": {
    "anthropic":  { "model": "claude-haiku-4-5", "baseUrl": "https://api.anthropic.com/v1", "maxTokens": 1024 },
    "claude-cli": { "binary": "claude", "model": "haiku", "thinking": false },
    "codex-cli":  { "binary": "codex" },
    "openai":     { "model": "gpt-4.1-mini", "baseUrl": "https://api.openai.com/v1", "maxTokens": 1024 },
    "gemini":     { "model": "gemini-2.5-flash", "baseUrl": "https://generativelanguage.googleapis.com/v1beta", "maxTokens": 1024 }
  }
}
```

Run `autogit schema` to print the schema the config validates against.

Set `language` to a language name such as `Russian` for the description and
body. It goes into the prompt and, with Claude Code, the session's language
setting. Prefixes, identifiers and ticket rules stay unchanged.

### Settings scoped to a directory

Trees differ: one holds work that follows Conventional Commits, another only
takes `CUS-1234: subject`. `workspaces` scopes any global key to a directory,
and applies to every repository under it:

```json
{
  "preset": "conventional",
  "workspaces": [
    { "path": "~/Work/friday-releases", "preset": "ticket" }
  ]
}
```

A rule carries the whole global key set — `provider`, `providers.*`, `presets`,
`diff.*` and the rest — because this file is your own, unlike the repository one
below. It matches on the root of the repository being committed, not on the
working directory, so an MCP server started elsewhere still picks the right
rule. `path` takes a `~`, and a relative one resolves against the directory of
the config file itself. Matching is per path segment, so `~/Work/friday` does
not catch `~/Work/friday-releases`; on macOS it ignores case, as APFS does.
Rules that overlap all apply, shallowest first, so a deeper directory refines a
shallower one — and `autogit doctor` names the ones that matched.

### API keys never live in the config file

They come from the environment only: `ANTHROPIC_API_KEY`, `OPENAI_API_KEY`,
`GEMINI_API_KEY`, or `AUTOGIT_API_KEY` as a fallback. A key found in a config
file is a startup error, not a warning.

### The repository file is untrusted input

A `.autogit.json` you cloned along with someone else's repository may set only
`preset`, `presets.*`, `protectedBranches`, `language`, `confirm`, `preparedMessage`,
`diff.maxBytes` and `diff.context`. `provider`,
`providers.*` and `mcp` are global-only: otherwise `providers.claude-cli.binary` from
a stranger's repo would be arbitrary code execution, and `baseUrl` would be a
key collector. `diff.excludePathspecs` and `diff.ignoreSubmodules` are
global-only too: each hides the body of a change from the model while the file
list stays complete, so a repo excluding `*.go` would earn a commit message that
describes none of the code that changed. `mcp.allowProtectedBranch` is
global-only because a repository able to set it would be handing an agent the
right to commit to the very branches the same file declares protected.
`diff.maxBytes` is accepted only
downwards, so a repo cannot turn the diff read into an out-of-memory one.
`workspaces` is global-only for the sum of those reasons: it is the one key
that carries all of them. Unknown keys are errors everywhere — a typo in
`protectedBranches` must not silently switch branch protection off.

### Environment

| Variable | Effect |
|---|---|
| `AUTOGIT_CONFIG` | path to the global config file |
| `AUTOGIT_PROVIDER` | override the provider |
| `AUTOGIT_PRESET` | override the preset |
| `AUTOGIT_MODEL` | override the model **of the selected provider** |
| `AUTOGIT_ATTEMPTS` | how many times the model may fix its output |
| `AUTOGIT_TIMEOUT` | budget for one generation |
| `AUTOGIT_CONFIRM` | ask before committing |
| `AUTOGIT_PREPARED_MESSAGE` | use git's own merge/squash/cherry-pick/revert message |

## Presets

A preset is a pair of prompts plus the rules that check what comes back.

- **`conventional`** (default) — subject, optional scope, body and footers.
  Subject limit 72. Scopes are mined from the repository's own history
  (`git log -n 500`, top 20 by frequency) and offered to the model as a
  vocabulary; below 10 conventional commits nothing is offered at all, because
  two examples teach worse than none. A body is requested only above a size
  threshold. `Refs:` appears only when the branch name carries a ticket.
  `ticketPattern` is applied as written: the defaults find an upper-case ticket
  only at the start of the name (`ABC-123/slug`); drop the `^` to search the
  whole name, add `(?i)` to accept lower case. `uppercaseTicket: false` keeps
  the ticket in the case it was found or typed.
- **`ticket`** — `CUS-1234|feat|fix: description`, 50 characters, one line,
  with an abbreviation glossary.

Override any field of either:

```json
{
  "preset": "conventional",
  "presets": {
    "conventional": {
      "commit": {
        "maxSubject": 60,
        "scope": { "mode": "whitelist", "values": ["api", "cli", "db"] },
        "body": { "mode": "off" }
      }
    }
  }
}
```

To edit the prompts themselves:

```sh
autogit preset eject conventional --write
```

That writes `.autogit/prompts/{commit,branch}.md` and points the repository
config at them. Prompt paths resolve against the config file that declared
them, and a repository config may only name a file inside the repository —
an absolute path, a `~` and an escape through `..` are config errors.

A prompt file is frontmatter, then `## System` and `## User`, rendered with
`text/template`. Referencing a field the data type does not have is an error at
load time, not halfway through a commit.

### What the validator does and does not enforce

It enforces what a diff-blind checker can prove: the subject shape, the length
limit, a description that does not start with a capital letter (code
identifiers later in it keep their case), no trailing period, no body when the
format is single-line, a description that is not simply the branch name. It
does **not** enforce "there should be a body here" or "this change is breaking"
— those are not decidable from the message alone, and enforcing them burns every retry and then rejects a
perfectly good commit.

## Agents

### Codex

Install the `autogit` binary on your PATH, then run these commands in a terminal.

```sh
codex plugin marketplace add Conte777/autogit
codex plugin add autogit@autogit
```

Start a new Codex session. Use `$autogit:commit-msg` to preview a message for
staged changes, `$autogit:commit` to commit, or `$autogit:branch` to create and
switch to a branch. These skills guide the model through the `commit` and
`branch` MCP tools. You can also ask Codex in plain language.

The optional `autogit hook` handles matching slash commands such as
`/autogit:commit-msg` directly when the client forwards them to
`UserPromptSubmit`. Review the hook in `/hooks` before trusting it.

Run `codex plugin list -m autogit` and `codex mcp list` to check the installation.
Remove any duplicate manual registration of the same MCP server or hook.
The plugin uses your usual autogit configuration. Choosing the `codex-cli`
provider is optional.

### Claude Code

The plugin is the whole wiring. If you ever ran `autogit install claude-code`,
clean up after it first — see _Migrating_ below, or the two of them fight over
every prompt. Otherwise, in Claude Code:

```
/plugin marketplace add Conte777/autogit
/plugin install autogit@autogit
```

It brings three things at once: `/autogit:commit`, `/autogit:commit-msg` and
`/autogit:branch`; the `UserPromptSubmit` hook, which recognises a commit or
branch request, blocks the prompt and does the work itself, so the model never
wakes up for it; and the `autogit` MCP server, which exposes the same two
operations as tools. All of them run the `autogit` binary on your `PATH` —
install it first, or the plugin says so at the start of the session.

Permissions are not part of the plugin: a plugin cannot grant them, and the
first approval of a tool is yours to give.

The version in `plugins/autogit/.claude-plugin/plugin.json` is the release's: it
always equals the tag, whether or not a command, a hook or the MCP wiring moved,
and the release workflow checks both plugin versions before publishing. Marketplace and binary
are still installed and updated separately — `/plugin` and `brew upgrade` — so
the shared number tells you which release a plugin was cut from, not that the
two are in step on your machine.

#### Migrating from `autogit install claude-code`

`autogit install claude-code` and `autogit uninstall claude-code` are gone —
the plugin replaces them. What the installer wrote is still in your own
`~/.claude/settings.json`, and it collides with the plugin: two `autogit hook`
entries both block the same prompt, and a hand-added `autogit` MCP server offers
`commit` and `branch` a second time, so an agent picks between
`mcp__autogit__commit` and `mcp__plugin_autogit_autogit__commit` blind.

Before installing the plugin:

- In `~/.claude/settings.json`, remove the `hooks.UserPromptSubmit` entry whose
  command ends in `autogit hook` — the installer wrote the binary's resolved
  absolute path, so it reads `/opt/homebrew/bin/autogit hook` or similar — and
  the `mcp__autogit__commit` and `mcp__autogit__branch` entries from
  `permissions.allow`.
- Delete `commit.md`, `commit-msg.md` and `branch.md` from `~/.claude/commands/`
  if they carry the `<!-- generated by autogit ... -->` marker, and leave them
  alone if they do not: those are yours. The plugin's own are namespaced
  `/autogit:*` and do not collide either way.
- Drop a manually registered server: `claude mcp remove autogit`.
- The `settings.json.autogit-<timestamp>.bak` copies the installer left behind
  are yours to keep or delete; nothing reads them.

### Other agents

```sh
autogit mcp
```

Runs the MCP server on stdio for an agent that has no plugin to carry it.
It exposes `commit` and `branch`. The tool generates and validates the message
itself; the agent never writes or passes one. The tools carry no
`allowProtectedBranch` parameter: whether a protected branch may be committed to
is your configuration's answer, not an argument of the call. An agent may create
branches and commit to unprotected branches as needed for your requested task,
without separate approval. Explicit consent is required for commits to branches
listed in `protectedBranches`.

MCP refuses protected branches by default. With `mcp.allowProtectedBranch`
enabled globally, “commit directly to main” already grants permission for that
change on that branch in that repository. The agent should ask only if that
permission is missing. A general “commit” does not grant it. The agent must
respect a server refusal. A human can use `autogit commit` directly or
`/autogit:commit force` in Claude Code.

## Two ways to reach Claude

`claude-cli` drives the `claude` binary you already have installed and logged
in, over `stream-json` on a long-lived process. This is the only legitimate
route to a Claude subscription: Anthropic
[does not permit](https://code.claude.com/docs/en/legal-and-compliance)
third-party tools to hold Free, Pro or Max credentials.

The child runs with thinking off. Whatever budget the environment carries was
chosen for an interactive session, and here it buys nothing but latency on a
diff the model already has in full — measured on one 33 KB diff, the same
generation took anywhere from 6 to 70 seconds with thinking on, and blew the
`timeout` outright. Set `providers.claude-cli.thinking` to `true` if you want
the model to deliberate anyway, and raise `timeout` with it. The setting is a
request to the `claude` binary, not a guarantee: a model or a gateway that
cannot switch thinking off will think regardless.

`anthropic` goes straight to the Messages API with your own key. It is the
escape hatch, and it is tested rather than theoretical — `claude -p` has drifted
away from subscription usage twice already, and if it goes for good, autogit
survives it by changing one line of config.

## ChatGPT subscription through Codex

`codex-cli` runs the official installed Codex CLI with your existing ChatGPT
login. Sign in with ChatGPT using `codex login` first; `codex login status`
reports the login method. autogit never reads or extracts login credentials.
The provider requires the flags supported by Codex CLI 0.166.0 (the tested
version); older versions can fail with an unsupported-option error.

Select it in your global autogit config:

```json
{
  "provider": "codex-cli",
  "providers": {
    "codex-cli": { "binary": "codex" }
  }
}
```

`binary` defaults to `codex` on PATH. Set `model` in this section, or pass
`--model`, to select a model available to your subscription. Otherwise Codex
uses its built-in default. The provider ignores the Codex user config, so its
configured model, hooks and MCP servers are not inherited.

Each attempt runs [`codex exec`](https://learn.chatgpt.com/docs/non-interactive-mode)
in a temporary directory with a read-only sandbox, project instructions disabled,
and shell, apps, hooks, multi-agent and skill search disabled. It sends the system
prompt and complete session history through stdin. A rejected candidate and its
correction remain in that history for the next attempt. Ephemeral mode avoids
saved session transcripts; Codex may still maintain its own operational state.
autogit removes the temporary directory after each attempt, including errors and
cancellation, and reads only the final-answer file. Child stdout never reaches
autogit's stdout.

The child requires ChatGPT login and receives neither `OPENAI_API_KEY` nor
`CODEX_API_KEY`. It does not fall back to the paid OpenAI API. Subscription
limits, expired login, process failures and missing answers are reported as
provider errors. The existing `openai` provider remains available for API-key
use. `codex-cli` settings are global-only, like all provider settings.

## Development

```sh
brew install lefthook gitleaks
lefthook install
go test ./...
golangci-lint run
```

`schema/config.schema.json` is generated from the Go types. CI fails if
`autogit schema` no longer matches it.

## License

MIT
