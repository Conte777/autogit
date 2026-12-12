package proc

import "strings"

type temporary struct{ error }

func (*temporary) Retryable() bool { return true }
func (e *temporary) Unwrap() error { return e.error }

// CLI providers expose diagnostic text rather than HTTP status codes.
func ProviderFailure(err error) error {
	text := strings.ToLower(err.Error())
	for _, reason := range []string{"unauthorized", "invalid api key", "invalid credentials", "authentication", "permission denied", "forbidden"} {
		if strings.Contains(text, reason) {
			return err
		}
	}
	for _, reason := range []string{"rate limit", "rate_limit", "usage limit", "overloaded", "too many requests", "connection reset", "temporarily unavailable", "timed out"} {
		if strings.Contains(text, reason) {
			return &temporary{err}
		}
	}
	return err
}
