package app_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Conte777/autogit/internal/app"
	"github.com/Conte777/autogit/internal/git"
	"github.com/Conte777/autogit/internal/testgit"
)

func currentBranch(t *testing.T, e *env) string {
	t.Helper()
	return strings.TrimSpace(testgit.Output(t, e.dir, "branch", "--show-current"))
}

func TestBranchFromDescriptionAndTicketAsksTheModelForTheSlug(t *testing.T) {
	e := newEnv(t, "add-user-auth")
	e.cfg.Preset = "ticket"
	e.commitFile("a.txt", "one\n", "init")

	got, err := e.app().Branch(context.Background(), app.BranchRequest{
		Ticket:      "CUS-1234",
		Description: "Add User Auth, now!",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "CUS-1234/add-user-auth" {
		t.Errorf("Name = %q; the slug must come from the model, not from the description", got.Name)
	}
	if e.prov.Sessions != 1 {
		t.Errorf("sessions = %d; the description is a task for the model, not a ready slug", e.prov.Sessions)
	}
	if strings.Contains(systemPromptOf(t, e.prov), "<type> <slug>") {
		t.Error("the model was asked for a type although the ticket already supplies the prefix")
	}
	if currentBranch(t, e) != got.Name {
		t.Errorf("checked out %q, want %q", currentBranch(t, e), got.Name)
	}
}

func TestBranchFromDescriptionAsksForTypeAndSlug(t *testing.T) {
	e := newEnv(t, "fix login-redirect-loop")
	e.commitFile("a.txt", "one\n", "init")

	got, err := e.app().Branch(context.Background(), app.BranchRequest{Description: "fix the login redirect"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "fix/login-redirect-loop" {
		t.Errorf("Name = %q; both halves of the name come from the model", got.Name)
	}
}

func TestBranchKeepsALongSlugWhole(t *testing.T) {
	e := newEnv(t, "fix flaky-retry-logic-in-the-provider")
	e.commitFile("a.txt", "one\n", "init")

	got, err := e.app().Branch(context.Background(), app.BranchRequest{
		Description: "fix the flaky retry logic in provider",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "fix/flaky-retry-logic-in-the-provider" {
		t.Errorf("Name = %q; a slug longer than four words must survive whole", got.Name)
	}
}

func TestBranchFromANonLatinDescription(t *testing.T) {
	e := newEnv(t, "fix crash-on-retry")
	e.commitFile("a.txt", "one\n", "init")

	got, err := e.app().Branch(context.Background(), app.BranchRequest{
		Description: "исправить падение при ретрае",
	})
	if err != nil {
		t.Fatalf("a description outside [a-z0-9] broke branch: %v", err)
	}
	if got.Name != "fix/crash-on-retry" {
		t.Errorf("Name = %q; the model transliterates, the description is never slugged directly", got.Name)
	}
}

func TestBranchJoinsASpacedSlugFromTheModel(t *testing.T) {
	e := newEnv(t, "add retry logic")
	e.cfg.Preset = "ticket"
	e.commitFile("a.txt", "one\n", "init")

	got, err := e.app().Branch(context.Background(), app.BranchRequest{
		Ticket:      "CUS-1",
		Description: "add retry logic",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "CUS-1/add-retry-logic" {
		t.Errorf("Name = %q; a spaced answer is joined, not cut down to its last word", got.Name)
	}
}

func TestBranchFromDiff(t *testing.T) {
	e := newEnv(t, "feat add-user-auth")
	e.commitFile("a.txt", "one\n", "init")
	e.write("auth.go", "package auth\n")
	e.git("add", ".")

	got, err := e.app().Branch(context.Background(), app.BranchRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "feat/add-user-auth" {
		t.Errorf("Name = %q", got.Name)
	}
}

func TestBranchFromDiffOnRepoWithoutCommits(t *testing.T) {
	e := newEnv(t, "feat add-first-file")
	e.write("a.txt", "one\n")
	e.git("add", ".")

	got, err := e.app().Branch(context.Background(), app.BranchRequest{})
	if err != nil {
		t.Fatalf("a repository with no commits broke branch: %v", err)
	}
	if got.Name != "feat/add-first-file" {
		t.Errorf("Name = %q", got.Name)
	}
}

func TestBranchWithTicketDoesNotAskForAType(t *testing.T) {
	e := newEnv(t, "add-user-auth")
	e.cfg.Preset = "ticket"
	e.commitFile("a.txt", "one\n", "init")
	e.write("auth.go", "package auth\n")
	e.git("add", ".")

	got, err := e.app().Branch(context.Background(), app.BranchRequest{Ticket: "CUS-7"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "CUS-7/add-user-auth" {
		t.Errorf("Name = %q", got.Name)
	}
	if strings.Contains(systemPromptOf(t, e.prov), "<type> <slug>") {
		t.Error("the model was asked for a type although the ticket already supplies the prefix")
	}
}

func TestBranchNoDescriptionNoChanges(t *testing.T) {
	e := newEnv(t)
	e.commitFile("a.txt", "one\n", "init")

	_, err := e.app().Branch(context.Background(), app.BranchRequest{})
	if !errors.Is(err, app.ErrNoBranchInput) {
		t.Fatalf("err = %v, want ErrNoBranchInput", err)
	}
}

func TestBranchNameCollision(t *testing.T) {
	e := newEnv(t, "add-user-auth")
	e.cfg.Preset = "ticket"
	e.commitFile("a.txt", "one\n", "init")
	const name = "CUS-1/add-user-auth"
	e.git("branch", name)
	e.commitFile("a.txt", "two\n", "advance main")
	refs := testgit.Output(t, e.dir, "show-ref", "--heads")

	_, err := e.app().Branch(context.Background(), app.BranchRequest{
		Ticket:      "CUS-1",
		Description: "add user auth",
	})
	var state *git.StateError
	if !errors.As(err, &state) || !strings.Contains(err.Error(), name) || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("err = %T %v, want a repository error naming the existing branch", err, err)
	}
	if currentBranch(t, e) != "main" || testgit.Output(t, e.dir, "show-ref", "--heads") != refs {
		t.Error("a name collision changed the checkout or a branch tip")
	}
}

func TestBranchUppercasesANamedTicket(t *testing.T) {
	e := newEnv(t, "add-user-auth")
	e.cfg.Preset = "ticket"
	e.commitFile("a.txt", "one\n", "init")

	got, err := e.app().Branch(context.Background(), app.BranchRequest{
		Ticket:      "cus-1",
		Description: "add user auth",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "CUS-1/add-user-auth" {
		t.Errorf("Name = %q, want CUS-1/add-user-auth", got.Name)
	}
}

func TestBranchKeepsANamedTicketsCaseWhenAsked(t *testing.T) {
	e := newEnv(t, "add-user-auth")
	e.repoConfig(`{"presets": {"conventional": {"branch": {"ticketPattern": "^proj-[0-9]+", "uppercaseTicket": false}}}}`)
	e.commitFile("a.txt", "one\n", "init")

	got, err := e.app().Branch(context.Background(), app.BranchRequest{
		Ticket:      "proj-1",
		Description: "add user auth",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "proj-1/add-user-auth" {
		t.Errorf("Name = %q, want proj-1/add-user-auth", got.Name)
	}
}

func TestBranchRejectsAMalformedTicket(t *testing.T) {
	e := newEnv(t, "add-user-auth")
	e.cfg.Preset = "ticket"
	e.commitFile("a.txt", "one\n", "init")

	_, err := e.app().Branch(context.Background(), app.BranchRequest{
		Ticket:      "not-a-ticket",
		Description: "add user auth",
	})
	if err == nil {
		t.Fatal("a ticket that does not match the preset pattern was accepted")
	}
}

func TestBranchCorrectsAnInvalidSlug(t *testing.T) {
	e := newEnv(t, "feat Add_User_Auth", "feat add-user-auth")
	e.cfg.Attempts = 3
	e.commitFile("a.txt", "one\n", "init")
	e.write("auth.go", "package auth\n")
	e.git("add", ".")

	got, err := e.app().Branch(context.Background(), app.BranchRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "feat/add-user-auth" {
		t.Errorf("Name = %q", got.Name)
	}
	if got.Attempts != 2 {
		t.Errorf("Attempts = %d, want 2", got.Attempts)
	}
	if e.prov.Sessions != 1 {
		t.Errorf("sessions = %d; the correction must reuse the session", e.prov.Sessions)
	}
}

func TestBranchCustomNameTemplate(t *testing.T) {
	e := newEnv(t, "add-user-auth")
	e.commitFile("a.txt", "one\n", "init")

	e.repoConfig(`{"presets": {"conventional": {"branch": {"name": "{{.Ticket}}-{{.Slug}}"}}}}`)

	got, err := e.app().Branch(context.Background(), app.BranchRequest{
		Ticket:      "CUS-9",
		Description: "add user auth",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "CUS-9-add-user-auth" {
		t.Errorf("Name = %q", got.Name)
	}
}

func TestParseBranchArgs(t *testing.T) {
	conventional := newEnv(t).app()

	tk := newEnv(t)
	tk.cfg.Preset = "ticket"
	ticket := tk.app()

	np := newEnv(t)
	np.repoConfig(`{"presets": {"conventional": {"branch": {"ticketPattern": ""}}}}`)
	patternless := np.app()

	lc := newEnv(t)
	lc.repoConfig(`{"presets": {"conventional": {"branch": {"ticketPattern": "^proj-[0-9]+", "uppercaseTicket": false}}}}`)
	lowercase := lc.app()

	tests := []struct {
		name string
		args []string
		a    *app.App
		want app.BranchRequest
	}{
		{
			name: "description shaped like a ticket stays a description",
			args: []string{"a-1", "fix", "login"},
			a:    conventional,
			want: app.BranchRequest{Description: "a-1 fix login"},
		},
		{
			name: "ticket matching the preset becomes the prefix",
			args: []string{"AG-12", "fix", "login"},
			a:    conventional,
			want: app.BranchRequest{Ticket: "AG-12", Description: "fix login"},
		},
		{
			name: "a lowercase ticket is description text under a case-sensitive pattern",
			args: []string{"cus-9", "fix"},
			a:    ticket,
			want: app.BranchRequest{Description: "cus-9 fix"},
		},
		{
			name: "a ticket keeps its case when the preset does not upper-case it",
			args: []string{"proj-1", "fix"},
			a:    lowercase,
			want: app.BranchRequest{Ticket: "proj-1", Description: "fix"},
		},
		{
			name: "an acronym with a number is description text",
			args: []string{"utf-8", "support"},
			a:    conventional,
			want: app.BranchRequest{Description: "utf-8 support"},
		},
		{
			name: "a ticket from another preset is description text",
			args: []string{"AG-12", "fix", "login"},
			a:    ticket,
			want: app.BranchRequest{Description: "AG-12 fix login"},
		},
		{
			name: "a preset without a pattern guesses no ticket at all",
			args: []string{"AG-12", "fix", "login"},
			a:    patternless,
			want: app.BranchRequest{Description: "AG-12 fix login"},
		},
		{
			name: "an empty leading argument is not a ticket",
			args: []string{"", "CUS-9", "fix"},
			a:    ticket,
			want: app.BranchRequest{Description: " CUS-9 fix"},
		},
		{
			name: "a ticket in only part of the word is a description",
			args: []string{"AG-12-and-more", "fix"},
			a:    conventional,
			want: app.BranchRequest{Description: "AG-12-and-more fix"},
		},
		{
			name: "no args at all",
			args: nil,
			a:    conventional,
			want: app.BranchRequest{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.a.ParseBranchArgs(tt.args)
			if got != tt.want {
				t.Errorf("ParseBranchArgs(%q) = %+v, want %+v", tt.args, got, tt.want)
			}
		})
	}
}
