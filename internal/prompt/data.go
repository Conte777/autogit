package prompt

import "github.com/Conte777/autogit/internal/validate"

// CommitData is the template contract of a commit prompt. Every field a
// template may reference lives here; anything else fails at load time.
type CommitData struct {
	Language              string
	Ticket                string // "" when the branch carries none — never invent one
	Branch                string
	Detached              bool
	Files                 []string
	Diff                  string
	DiffTruncated         bool
	Types                 []string
	MaxSubject            int
	MaxDescAfterTicket    int
	TargetSubject         int
	TargetDescAfterTicket int
	Scopes                []string // history vocabulary; empty means "say nothing about scopes"
	// ScopeMode is typed here but reaches a preset template as a bare string:
	// `{{if eq .ScopeMode "off"}}` in a user-authored .md has no compiler behind
	// it, and cannot have one.
	ScopeMode    validate.ScopeMode
	WantBody     bool
	AllowFooters bool
}

// BranchData is the template contract of a branch prompt.
type BranchData struct {
	Ticket        string
	Description   string // free text from the user; "" when inferred from the diff
	Files         []string
	Diff          string
	DiffTruncated bool
	Types         []string
	MaxSlugLen    int
	NeedType      bool // no ticket, so the model has to pick a type as well
}
