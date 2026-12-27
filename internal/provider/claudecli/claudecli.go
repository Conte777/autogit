// Package claudecli drives the user's own `claude` binary over stream-json.
// This is the only legitimate route to a Claude subscription — Anthropic does
// not permit third-party tools to hold Free/Pro/Max credentials — so autogit
// talks to the already-installed, already-logged-in client.
package claudecli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/Conte777/autogit/internal/gen"
	"github.com/Conte777/autogit/internal/proc"
)

const (
	defaultBinary = "claude"
	closeGrace    = 3 * time.Second
	stderrGrace   = 3 * time.Second
	// stdout is NDJSON; a single line can carry a whole assistant turn.
	maxLine = 8 << 20
)

// Provider starts one `claude` process per session.
type Provider struct {
	Language string
	Binary   string
	Model    string
	// ExtraArgs is appended verbatim, for flags autogit does not model.
	ExtraArgs []string
	// Thinking lets the child deliberate before it answers. Off by default,
	// and off is the only setting autogit can hold the child to: the amount a
	// thinking model spends is the CLI's business, not a number to pass it.
	Thinking bool
}

func (p Provider) WithLanguage(language string) gen.Provider {
	p.Language = language
	return &p
}

func (p *Provider) Name() string { return "claude-cli" }

func (p *Provider) binary() string {
	if p.Binary != "" {
		return p.Binary
	}
	return defaultBinary
}

func (p *Provider) args(system string) []string {
	args := []string{
		"-p",
		"--input-format", "stream-json",
		"--output-format", "stream-json",
		"--verbose",
		// Empty value, not omitted: this is what isolates the child from
		// CLAUDE.md, skills, commands, hooks and file-configured MCP servers.
		"--setting-sources=",
		// The SDK omits this flag when the tool list is empty, which silently
		// leaves Bash and Read available to a message generator.
		"--tools", "",
		// Without it every call leaves a transcript that shows up in /resume.
		"--no-session-persistence",
		// --setting-sources= does not reach claude.ai connectors; this does.
		"--strict-mcp-config",
		"--system-prompt", system,
	}
	if p.Model != "" {
		args = append(args, "--model", p.Model)
	}
	if p.Language != "" {
		settings, _ := json.Marshal(map[string]string{"language": p.Language})
		args = append(args, "--settings", string(settings))
	}
	return append(args, p.ExtraArgs...)
}

// Start launches the process and begins draining its pipes.
func (p *Provider) Start(ctx context.Context, system string) (gen.Session, error) {
	cmd := exec.Command(p.binary(), p.args(system)...) //nolint:noctx // ctx drives Send/Close, not the process lifetime
	cmd.Env = p.childEnv()
	proc.Isolate(cmd)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("cannot start %s: %w", p.binary(), err)
	}

	s := &session{
		cmd:        cmd,
		stdin:      stdin,
		events:     make(chan event, 64),
		gone:       make(chan struct{}),
		stderrDone: make(chan struct{}),
	}
	go s.readStdout(stdout)
	go s.readStderr(stderr)
	return s, nil
}

// childEnv guards against the child re-entering autogit through the user's own
// UserPromptSubmit hook, and switches thinking off rather than inheriting a
// budget the environment happens to carry. That budget was chosen for
// somebody's interactive session, and here it is spent on a single-shot
// rewrite of a diff that is already in the context. Thinking on is the
// environment's own affair again, deliberately: how long a model deliberates
// is not something autogit can dictate from out here.
func (p *Provider) childEnv() []string {
	env := append(os.Environ(), "AUTOGIT_ACTIVE=1", "CLAUDE_CODE_ENTRYPOINT=autogit")
	if !p.Thinking {
		env = append(env, "MAX_THINKING_TOKENS=0")
	}
	return env
}

type event struct {
	Type    string `json:"type"`
	Subtype string `json:"subtype"`
	IsError bool   `json:"is_error"`
	Message struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	} `json:"message"`
	Result string `json:"result"`
}

type session struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	events chan event
	// gone is closed once nobody will read events again.
	gone     chan struct{}
	goneOnce sync.Once

	stderrMu   sync.Mutex
	stderr     []string
	stderrDone chan struct{}

	closeOnce sync.Once
	closeErr  error
}

// Send posts one turn and reads events until the process reports a result.
func (s *session) Send(ctx context.Context, text string) (string, error) {
	line, err := json.Marshal(map[string]any{
		"type": "user",
		"message": map[string]any{
			"role":    "user",
			"content": []map[string]string{{"type": "text", "text": text}},
		},
	})
	if err != nil {
		return "", err
	}

	// A full pipe can block Write before we reach the event loop. Join the
	// cancellation callback before Close can reap the process.
	killed := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		s.kill()
		_ = s.stdin.Close()
		close(killed)
	})
	_, err = s.stdin.Write(append(line, '\n'))
	if !stop() {
		<-killed
		return "", ctx.Err()
	}
	if err != nil {
		return "", fmt.Errorf("claude stdin closed: %w%s", err, s.stderrReason())
	}

	var reply strings.Builder
	for {
		select {
		case <-ctx.Done():
			s.kill()
			return "", ctx.Err()
		case ev, ok := <-s.events:
			if !ok {
				return "", proc.ProviderFailure(fmt.Errorf("claude exited before answering%s", s.stderrReason()))
			}
			switch ev.Type {
			case "assistant":
				for _, block := range ev.Message.Content {
					if block.Type == "text" {
						reply.WriteString(block.Text)
					}
				}
			case "result":
				if ev.IsError || (ev.Subtype != "" && ev.Subtype != "success") {
					return reply.String(), proc.ProviderFailure(fmt.Errorf("claude returned %s: %s%s", ev.Subtype, ev.Result, s.stderrTail()))
				}
				if reply.Len() == 0 {
					// Some builds carry the whole answer only in the result event.
					reply.WriteString(ev.Result)
				}
				return reply.String(), nil
			}
		}
	}
}

func (s *session) readStdout(r io.Reader) {
	defer close(s.events)
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), maxLine)
	for sc.Scan() {
		var ev event
		// A non-JSON line is a banner or a warning, not a protocol error.
		if err := json.Unmarshal(sc.Bytes(), &ev); err != nil {
			continue
		}
		select {
		case s.events <- ev:
		case <-s.gone:
			return
		}
	}
	if err := sc.Err(); err != nil {
		s.note("autogit: cannot read claude stdout: " + err.Error())
	}
}

func (s *session) readStderr(r io.Reader) {
	defer close(s.stderrDone)
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 8*1024), 1<<20)
	for sc.Scan() {
		s.note(sc.Text())
	}
}

func (s *session) note(line string) {
	s.stderrMu.Lock()
	defer s.stderrMu.Unlock()
	s.stderr = append(s.stderr, line)
	if len(s.stderr) > 20 {
		s.stderr = s.stderr[len(s.stderr)-20:]
	}
}

// stderrReason is stderrTail for the paths where the process is already gone.
// The two pipes close independently, so the line that explains the death can
// still be in flight when stdout hits EOF; without the wait the diagnostic is
// lost to a race.
func (s *session) stderrReason() string {
	select {
	case <-s.stderrDone:
	case <-time.After(stderrGrace):
	}
	return s.stderrTail()
}

// stderrTail is the only diagnostic there is when the process dies.
func (s *session) stderrTail() string {
	s.stderrMu.Lock()
	defer s.stderrMu.Unlock()
	if len(s.stderr) == 0 {
		return ""
	}
	return "\nclaude stderr:\n  " + strings.Join(s.stderr, "\n  ")
}

// Close shuts stdin, waits briefly, then kills the whole process group.
func (s *session) Close() error {
	s.closeOnce.Do(func() {
		_ = s.stdin.Close()

		done := make(chan error, 1)
		go func() { done <- s.cmd.Wait() }()

		select {
		case err := <-done:
			var xe *exec.ExitError
			if err != nil && !errors.As(err, &xe) {
				s.closeErr = err
			}
		case <-time.After(closeGrace):
			s.kill()
			<-done
		}
		s.release()
	})
	return s.closeErr
}

func (s *session) kill() {
	s.release()
	_ = proc.Kill(s.cmd)
}

// release unblocks the stdout reader, whose events nobody will read again.
func (s *session) release() {
	s.goneOnce.Do(func() { close(s.gone) })
}
