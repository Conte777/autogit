package app

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/Conte777/autogit/internal/config"
	"github.com/Conte777/autogit/internal/gen"
	"github.com/Conte777/autogit/internal/git"
	"github.com/Conte777/autogit/internal/preset"
	"github.com/Conte777/autogit/internal/prompt"
	"github.com/Conte777/autogit/internal/ui"
	"github.com/Conte777/autogit/internal/validate"
)

// StageMode says what to add to the index before generating.
type StageMode string

const (
	StageStaged  StageMode = "staged"
	StageAll     StageMode = "all"
	StageTracked StageMode = "tracked"
)

// StageModeFor maps the boolean flags a command line carries onto a StageMode.
// The two are not exclusive on every surface, so `all` wins over `tracked`.
func StageModeFor(all, tracked bool) StageMode {
	switch {
	case all:
		return StageAll
	case tracked:
		return StageTracked
	default:
		return StageStaged
	}
}

// ParseStageMode maps the MCP tool's string argument onto a StageMode. Anything
// unrecognised means the default: commit what is already staged.
func ParseStageMode(s string) StageMode {
	switch StageMode(s) {
	case StageAll:
		return StageAll
	case StageTracked:
		return StageTracked
	default:
		return StageStaged
	}
}

// CommitRequest is one commit or commit-msg run.
type CommitRequest struct {
	Amend   bool
	Exclude []string
	Stage   StageMode
	CLI     bool
	Hint    string
	Split   *bool
	Warn    func(string, ...any)
	// Force permits a protected branch. Only a human can set it.
	Force bool
	// Agent says the caller is an agent that was told, by the tool's own
	// description, to obtain explicit approval for this branch and change.
	// Set by the MCP surface, never by the model.
	Agent bool
	// Preview generates the message and stops — this is `commit-msg`, which is
	// the same code path so that the preview cannot differ from the commit.
	Preview bool
}

// CommitResult is what happened.
type CommitResult struct {
	Parts     []CommitResult
	Message   string
	Hash      string
	ShortHash string
	Preview   bool
	Attempts  int
	// Prepared names the operation whose own message was committed verbatim.
	// Empty when the message was generated.
	Prepared git.Operation
}

// Commit stages, generates, checks and commits.
//
// Split errors report any completed commits. Uncommitted groups stay staged.
func (a *App) Commit(ctx context.Context, req CommitRequest) (CommitResult, error) {
	st, err := a.repo.State(ctx)
	if err != nil {
		return CommitResult{}, err
	}
	if st.Op != git.OpNone && (req.Amend || len(req.Exclude) > 0) {
		return CommitResult{}, &git.StateError{Reason: "cannot amend or exclude paths during a Git operation"}
	}
	if req.Amend && !a.repo.HasCommits(ctx) {
		return CommitResult{}, &git.StateError{Reason: "no commit to amend"}
	}
	prepared, op := a.preparedMessage(ctx, st)
	if op == git.OpNone {
		if blocked := st.Blocked(); blocked != nil {
			return CommitResult{}, blocked
		}
	}

	branch, err := a.repo.Current(ctx)
	if err != nil {
		return CommitResult{}, err
	}

	if op != git.OpNone && req.Preview {
		return CommitResult{Message: prepared, Preview: true, Prepared: op}, nil
	}
	if !req.Preview {
		// Never gated on preparedMessage: a conflicted `merge --squash` blocks
		// nothing, so without this `--all` would stage the markers whatever the
		// configuration says.
		if conflictErr := a.requireResolved(ctx); conflictErr != nil {
			return CommitResult{}, conflictErr
		}
		if protErr := a.checkProtected(branch, req); protErr != nil {
			return CommitResult{}, protErr
		}
	}
	if req.Preview && st.Op == git.OpNone {
		tmp, cleanup, copyErr := a.repo.PreviewIndex(ctx)
		if copyErr != nil {
			return CommitResult{}, copyErr
		}
		defer cleanup()
		preview := *a
		preview.repo = tmp
		a = &preview
	}
	// `git merge -s ours` records a commit with no diff at all, and refusing it
	// would leave the merge half-finished with no way out through autogit.
	if stageErr := a.stage(ctx, req, op == git.OpMerge || req.Amend); stageErr != nil {
		return CommitResult{}, stageErr
	}

	var snapshot git.Snapshot
	out := CommitResult{Preview: req.Preview, Prepared: op}
	if op != git.OpNone {
		out.Message = prepared
	} else {
		var diff git.Diff
		if st.Op == git.OpNone {
			snapshot, err = a.repo.Snapshot(ctx)
			if err != nil {
				return CommitResult{}, err
			}
			if snapshot.Branch != branch {
				return CommitResult{}, &git.StateError{Reason: "branch changed during staging"}
			}
			if len(req.Exclude) > 0 {
				snapshot, err = a.repo.Exclude(ctx, snapshot, req.Exclude)
				if err != nil {
					return CommitResult{}, err
				}
			}
			if req.Amend {
				diff, err = a.repo.AmendDiff(ctx, snapshot, a.diffOptions())
			} else {
				diff, err = a.repo.SnapshotDiff(ctx, snapshot, a.diffOptions())
			}
		} else {
			diff, err = a.repo.StagedDiff(ctx, a.diffOptions())
		}
		if err != nil {
			return CommitResult{}, err
		}
		if diff.Empty() {
			return CommitResult{}, ErrNothingToCommit
		}
		if diff.Truncated && req.Warn != nil {
			req.Warn("Diff truncated. The file list is complete.")
		}
		if !req.Preview && !req.Amend && len(req.Exclude) == 0 && a.splitEnabled(req) && snapshot.Tree != "" && len(diff.Files) > 1 {
			split, splitErr := a.confirmSplit(req)
			if splitErr != nil {
				return CommitResult{}, splitErr
			}
			if split {
				return a.splitCommit(ctx, branch, snapshot, diff, req.Hint)
			}
		}
		generated, msgErr := a.messageFor(ctx, branch, diff, req.Hint)
		if msgErr != nil {
			return CommitResult{}, msgErr
		}
		out.Message, out.Attempts = generated.Value, generated.Attempts
	}
	if req.Preview {
		return out, nil
	}

	if confirmErr := a.confirmCommit(out.Message); confirmErr != nil {
		return CommitResult{}, confirmErr
	}

	var landed git.Result
	if snapshot.Tree != "" {
		landed, err = a.repo.CommitSnapshot(ctx, snapshot, out.Message, req.Amend)
	} else {
		landed, err = a.repo.Commit(ctx, out.Message)
	}
	if err != nil {
		return CommitResult{}, err
	}
	out.Hash, out.ShortHash = landed.Hash, landed.ShortHash
	out.Message = landed.Message
	return out, nil
}

func (a *App) messageFor(ctx context.Context, branch git.Branch, diff git.Diff, hint string) (gen.Result, error) {
	stop := a.progress.Start(commitProgressLabel)
	defer stop()

	return a.generateMessage(ctx, branch, diff, hint)
}

// preparedMessage returns the message git already wrote for this state, or the
// zero operation when there is none to use. A message that cannot be read
// counts as absent, so the caller falls back on the refusal that shipped
// before passthrough rather than inventing a new one.
func (a *App) preparedMessage(ctx context.Context, st git.State) (string, git.Operation) {
	if !a.cfg.PreparedMessage || !st.HasPreparedMessage() {
		return "", git.OpNone
	}
	msg, err := a.repo.PreparedMessage(ctx, st.Op)
	if err != nil || msg == "" {
		return "", git.OpNone
	}
	return msg, st.Op
}

// requireResolved refuses to commit while conflicts are open. It runs before
// staging on purpose: `--all` would otherwise commit the markers.
func (a *App) requireResolved(ctx context.Context) error {
	unmerged, err := a.repo.Unmerged(ctx)
	if err != nil {
		return err
	}
	if len(unmerged) == 0 {
		return nil
	}
	return &git.StateError{Reason: fmt.Sprintf(
		"resolve the conflicts first, then stage them: %s", strings.Join(unmerged, ", "))}
}

func (a *App) checkProtected(branch git.Branch, req CommitRequest) error {
	if (!req.Agent && (req.CLI || req.Force)) || branch.Detached || !validate.IsProtected(branch.Name, a.cfg.ProtectedBranches) {
		return nil
	}
	if !req.Agent {
		return &ProtectedBranchError{
			Branch: branch.Name,
			Hint:   "re-run with --force if that is what you meant",
		}
	}
	if !a.cfg.MCP.AllowProtectedBranch {
		return &ProtectedBranchError{
			Branch: branch.Name,
			Hint: "MCP commits are disabled on this branch. Report this refusal to the user. " +
				"Do not retry or bypass the restriction. Only the user may run `autogit commit` in a terminal " +
				"or `/autogit:commit force` in Claude Code.",
		}
	}
	return nil
}

// stage fills the index, asking what to take when it is empty and the tree is
// not. Outside a terminal the question becomes an error carrying the command
// the user should have typed.
func (a *App) stage(ctx context.Context, req CommitRequest, allowEmpty bool) error {
	if len(req.Exclude) > 0 && (req.Stage == StageAll || req.Stage == StageTracked) {
		return a.repo.StageExcept(ctx, req.Stage == StageTracked, req.Exclude)
	}
	switch req.Stage {
	case StageAll:
		if err := a.repo.StageAll(ctx); err != nil {
			return err
		}
	case StageTracked:
		if err := a.repo.StageTracked(ctx); err != nil {
			return err
		}
	}
	if allowEmpty {
		return nil
	}

	// Re-checked here rather than only on entry: an MCP request can be replayed
	// after a partial `git add`, and a second commit must not fall out of that.
	staged, err := a.repo.HasStaged(ctx)
	if err != nil {
		return err
	}
	if staged {
		return nil
	}

	status, err := a.repo.Status(ctx)
	if err != nil {
		return err
	}
	if !status.ModifiedTracked && !status.Untracked {
		return ErrNothingToCommit
	}

	if !a.prompt.Interactive() {
		return fmt.Errorf("%w: the working tree has changes but the index is empty; "+
			"stage them yourself, or pass --all (everything) or --tracked (tracked files only)",
			ErrNothingToCommit)
	}

	choice, err := a.prompt.Choose("Nothing is staged, but the working tree is dirty. What should I commit?",
		[]ui.Option{
			{Key: "a", Label: "everything, including untracked files (git add -A)"},
			{Key: "t", Label: "tracked files only (git add -u)"},
			{Key: "m", Label: "select files manually"},
			{Key: "c", Label: "cancel"},
		})
	if err != nil {
		return fmt.Errorf("%w: nothing is staged", ErrNothingToCommit)
	}
	switch choice {
	case "m":
		err = a.selectFiles(ctx)
	case "a":
		err = a.repo.StageAll(ctx)
	case "t":
		err = a.repo.StageTracked(ctx)
	default:
		return ErrCanceled
	}
	if err != nil {
		return err
	}

	staged, err = a.repo.HasStaged(ctx)
	if err != nil {
		return err
	}
	if !staged {
		return ErrNothingToCommit
	}
	return nil
}

func (a *App) confirmCommit(message string) error {
	// `confirm` is a terminal courtesy. Honouring it where nobody can answer
	// would let a global `confirm: true` deadlock the agent path.
	if !a.cfg.Confirm || !a.prompt.Interactive() {
		return nil
	}
	ok, err := a.prompt.Confirm("Commit this message?\n\n"+indent(message)+"\n", true)
	if err != nil {
		return err
	}
	if !ok {
		return ErrCanceled
	}
	return nil
}

func indent(s string) string {
	var b strings.Builder
	for line := range strings.SplitSeq(s, "\n") {
		b.WriteString("    ")
		b.WriteString(line)
		b.WriteByte('\n')
	}
	return strings.TrimRight(b.String(), "\n")
}

func (a *App) generateMessage(ctx context.Context, branch git.Branch, diff git.Diff, hint string) (gen.Result, error) {
	format := a.preset.Commit

	var ticket, branchSlug string
	if !branch.Detached {
		ticket = ticketCase(validate.ExtractTicket(branch.Name, format.TicketPattern), format.UppercaseTicket)
		branchSlug = validate.BranchSlugText(branch.Name)
	}

	scope, err := a.scopeVocabulary(ctx)
	if err != nil {
		return gen.Result{}, err
	}

	target := subjectTarget(format.MaxSubject)
	data := prompt.CommitData{
		Ticket:                ticket,
		Language:              a.cfg.Language,
		Branch:                branch.Name,
		Detached:              branch.Detached,
		Files:                 diff.Files,
		Diff:                  diff.Text,
		DiffTruncated:         diff.Truncated,
		Types:                 format.Types,
		MaxSubject:            format.MaxSubject,
		MaxDescAfterTicket:    descBudget(format.MaxSubject, ticket),
		TargetSubject:         target,
		TargetDescAfterTicket: descBudget(target, ticket),
		Scopes:                scope.Hint,
		ScopeMode:             scope.Mode,
		WantBody:              format.WantBody(len(diff.Files), countChangedLines(diff.Text)),
		AllowFooters:          format.Footers,
	}

	tmpl, err := a.preset.CommitPrompt()
	if err != nil {
		return gen.Result{}, err
	}
	system, user, err := tmpl.Render(data)
	if err != nil {
		return gen.Result{}, err
	}

	// WantBody shapes the prompt only. "a body is unnecessary here" is a
	// heuristic, and enforcing it would burn every retry on a legitimate body.
	if lang := strings.TrimSpace(a.cfg.Language); lang != "" {
		system += fmt.Sprintf("\nWrite the description and body in %q. Keep prefixes, scope, tickets and identifiers unchanged.", lang)
	}
	if hint = strings.TrimSpace(hint); hint != "" {
		user += fmt.Sprintf("\n\nAuthor context (use only where supported by the diff): %q", hint)
	}
	rules := format.CommitRules(branchSlug, scope)
	run := *a
	if localized, ok := a.provider.(interface{ WithLanguage(string) gen.Provider }); ok && a.cfg.Language != "" {
		run.provider = localized.WithLanguage(a.cfg.Language)
	}
	return run.generate(ctx, gen.Request{System: system, Prompt: user, Validator: rules})
}

func subjectTarget(limit int) int {
	if limit <= 0 {
		return 0
	}
	return max(limit-10, limit*4/5)
}

func descBudget(maxSubject int, ticket string) int {
	if maxSubject <= 0 || ticket == "" {
		return 0
	}
	return max(maxSubject-len([]rune(ticket+": ")), 0)
}

// scopeVocabulary resolves the scope policy against this repository, mining the
// project's own vocabulary out of history when the policy asks for it. Nothing
// is mined when the history is too thin to be a good example.
func (a *App) scopeVocabulary(ctx context.Context) (preset.ScopeVocabulary, error) {
	policy := a.preset.Commit.Scope
	var mined []string
	if policy.NeedsHistory() {
		depth := policy.HistoryDepth
		if depth <= 0 {
			depth = 500
		}
		subjects, err := a.history(ctx, depth)
		if err != nil {
			return preset.ScopeVocabulary{}, err
		}
		mined = validate.CollectScopes(subjects, policy.Top, policy.MinConventional)
	}
	return policy.Resolve(mined), nil
}

func countChangedLines(diffText string) int {
	n := 0
	for line := range strings.SplitSeq(diffText, "\n") {
		if len(line) == 0 {
			continue
		}
		if (line[0] == '+' || line[0] == '-') && !strings.HasPrefix(line, "+++") && !strings.HasPrefix(line, "---") {
			n++
		}
	}
	return n
}

func (a *App) diffOptions() git.DiffOptions { return DiffOptions(a.cfg.Diff) }

func DiffOptions(d config.Diff) git.DiffOptions {
	return git.DiffOptions{
		MaxBytes:         d.MaxBytes,
		Context:          d.Context,
		IgnoreSubmodules: d.IgnoreSubmodules,
		ExcludePathspecs: d.ExcludePathspecs,
	}
}

// IsNothingToCommit reports whether err is the empty-index case.
func IsNothingToCommit(err error) bool { return errors.Is(err, ErrNothingToCommit) }
