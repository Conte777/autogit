package cli

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Conte777/autogit/internal/preset"
	"github.com/Conte777/autogit/internal/ui"
	"github.com/Conte777/autogit/internal/validate"
)

type conventions struct{ preset, language string }

func detectConventions(ctx context.Context, g *globals, out *ui.UI) (conventions, error) {
	var suggestion conventions
	repo, err := openRepo(ctx, g.repo, ui.Noop{})
	if err != nil {
		return suggestion, err
	}
	subjects, err := repo.Subjects(ctx, 200)
	if err != nil {
		return suggestion, err
	}
	if len(subjects) == 0 {
		out.Print("No non-merge commits to analyze.")
		return suggestion, nil
	}
	conventional, _ := preset.Builtin("conventional")
	ticket, _ := preset.Builtin("ticket")
	pattern := regexp.MustCompile(ticket.Commit.TicketPattern)
	var lengths []int
	var typed, tickets, cyrillic, latin int
	for _, subject := range subjects {
		lengths = append(lengths, utf8.RuneCountInString(subject))
		c, parseErr := validate.ParseCommit(subject)
		if parseErr != nil {
			continue
		}
		if slices.Contains(conventional.Commit.Types, c.Prefix) {
			typed++
		}
		if pattern.FindString(c.Prefix) == c.Prefix {
			tickets++
		}
		if strings.ContainsFunc(c.Desc, func(r rune) bool { return unicode.Is(unicode.Cyrillic, r) }) {
			cyrillic++
		} else if strings.ContainsFunc(c.Desc, func(r rune) bool { return unicode.Is(unicode.Latin, r) }) {
			latin++
		}
	}
	n := len(subjects)
	if typed > n/2 {
		suggestion.preset = "conventional"
	}
	if tickets > n/2 {
		suggestion.preset = "ticket"
	}
	if cyrillic > n/2 {
		suggestion.language = "Russian"
	}
	if latin > n/2 {
		suggestion.language = "English"
	}
	slices.Sort(lengths)
	out.Print("%d subjects: conventional=%d ticket=%d p95=%d characters", n, typed, tickets, lengths[(95*n-1)/100])
	out.Print("Common scopes: %q", validate.CollectScopes(subjects, 10, 1))
	if suggestion.preset != "" {
		out.Print("Suggested preset: %s", suggestion.preset)
	}
	if suggestion.language != "" {
		out.Print("Suggested language (script heuristic): %s", suggestion.language)
	}
	return suggestion, nil
}
