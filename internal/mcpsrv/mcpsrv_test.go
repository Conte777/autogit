package mcpsrv_test

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Conte777/autogit/internal/app"
	"github.com/Conte777/autogit/internal/config"
	"github.com/Conte777/autogit/internal/git"
	"github.com/Conte777/autogit/internal/mcpsrv"
	"github.com/Conte777/autogit/internal/provider/mock"
	"github.com/Conte777/autogit/internal/ui"
)

// connect wires a real client to a real server over in-memory transports, so
// the tests exercise the protocol rather than the handler functions.
func connect(t *testing.T, build mcpsrv.Builder) *mcp.ClientSession {
	t.Helper()
	server := mcp.NewServer(&mcp.Implementation{Name: "autogit", Version: "test"}, nil)
	mcpsrv.New(build).Register(server)

	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	ctx := context.Background()
	if _, err := server.Connect(ctx, serverTransport, nil); err != nil {
		t.Fatal(err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "test"}, nil)
	session, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

func protectedMain(t *testing.T, prov *mock.Provider) (string, mcpsrv.Builder) {
	t.Helper()
	dir := repo(t)
	run(t, dir, "branch", "-m", "main")
	return dir, builder(t, prov, func(c *config.Config) {
		c.ProtectedBranches = []string{"main"}
		c.MCP.AllowProtectedBranch = true
	})
}

func TestCommitToolCommitsOnAProtectedBranchWhenConfigured(t *testing.T) {
	prov := &mock.Provider{Replies: []string{"feat: add the greeting file"}}
	dir, build := protectedMain(t, prov)
	s := connect(t, build)

	result := call(t, s, "commit", map[string]any{"repoPath": dir})
	if result.IsError {
		t.Fatalf("mcp.allowProtectedBranch did not let the commit through: %s", text(t, result))
	}
	if got := strings.TrimSpace(run(t, dir, "log", "-1", "--format=%s")); got != "feat: add the greeting file" {
		t.Errorf("git log says %q", got)
	}
}

func TestCommitToolRefusesAProtectedBranchWhileTheConfigForbidsIt(t *testing.T) {
	dir := repo(t)
	run(t, dir, "branch", "-m", "main")
	prov := &mock.Provider{Replies: []string{"feat: add the greeting file"}}
	s := connect(t, builder(t, prov, func(c *config.Config) {
		c.ProtectedBranches = []string{"main"}
	}))

	result := call(t, s, "commit", map[string]any{"repoPath": dir})
	if !result.IsError {
		t.Fatal("the model committed on main while mcp.allowProtectedBranch was off")
	}
	for _, want := range []string{"/autogit:commit force", "autogit commit"} {
		if !strings.Contains(text(t, result), want) {
			t.Errorf("result = %q, want the human path %q spelled out", text(t, result), want)
		}
	}
	if cmd := exec.Command("git", "-C", dir, "rev-parse", "HEAD"); cmd.Run() == nil {
		t.Error("a refusal still created a commit")
	}
}

// TestCommitToolDescriptionTellsTheAgentToAsk guards the only thing left that
// stands between a model and `main` when the key is on: the instruction.
func TestCommitToolDescriptionTellsTheAgentToAsk(t *testing.T) {
	s := connect(t, builder(t, &mock.Provider{}, nil))

	tools, err := s.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var description string
	for _, tool := range tools.Tools {
		if tool.Name == "commit" || tool.Name == "branch" {
			if !strings.Contains(tool.Description, "without separate approval") {
				t.Errorf("%s does not permit task-authorized use without separate approval", tool.Name)
			}
			if strings.Contains(tool.Description, "Use ONLY when the user explicitly asks") {
				t.Errorf("%s still requires a separate explicit request", tool.Name)
			}
		}
		if tool.Name == "commit" {
			description = tool.Description
		}
	}
	if description == "" {
		t.Fatal("no commit tool")
	}
	for _, want := range []string{"protected", "commit directly to main", "do not ask again", "ask them directly", "before calling this tool", "final"} {
		if !strings.Contains(strings.ToLower(description), strings.ToLower(want)) {
			t.Errorf("the description does not mention %q:\n%s", want, description)
		}
	}
}

func call(t *testing.T, s *mcp.ClientSession, name string, args any) *mcp.CallToolResult {
	t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	result, err := s.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      name,
		Arguments: json.RawMessage(raw),
	})
	if err != nil {
		t.Fatalf("CallTool(%s): %v", name, err)
	}
	return result
}

func text(t *testing.T, result *mcp.CallToolResult) string {
	t.Helper()
	var b strings.Builder
	for _, c := range result.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String()
}

// repo builds a working tree with something staged.
func repo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, args := range [][]string{
		{"init", "-b", "work"},
		{"config", "user.email", "test@example.com"},
		{"config", "user.name", "Test"},
		{"config", "commit.gpgsign", "false"},
	} {
		run(t, dir, args...)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(t, dir, "add", ".")
	return dir
}

func run(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "LC_ALL=C", "GIT_TERMINAL_PROMPT=0")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return string(out)
}

func builder(t *testing.T, prov *mock.Provider, tweak func(*config.Config)) mcpsrv.Builder {
	t.Helper()
	return func(ctx context.Context, repoPath string) (*app.App, error) {
		r, err := git.Open(ctx, repoPath, git.Options{})
		if err != nil {
			return nil, err
		}
		cfg := config.Default()
		cfg.ProtectedBranches = nil
		if tweak != nil {
			tweak(&cfg)
		}
		return app.New(r, &cfg, prov, ui.Noop{}, ui.Noop{})
	}
}

func TestCommitTool(t *testing.T) {
	dir := repo(t)
	prov := &mock.Provider{Replies: []string{"feat: add the greeting file"}}
	s := connect(t, builder(t, prov, nil))

	result := call(t, s, "commit", map[string]any{"repoPath": dir})
	if result.IsError {
		t.Fatalf("commit failed: %s", text(t, result))
	}
	if !strings.Contains(text(t, result), "feat: add the greeting file") {
		t.Errorf("result = %q", text(t, result))
	}
	if got := strings.TrimSpace(run(t, dir, "log", "-1", "--format=%s")); got != "feat: add the greeting file" {
		t.Errorf("git log says %q", got)
	}
}

func TestCommitToolHasNoProtectedBranchEscape(t *testing.T) {
	dir := repo(t)
	run(t, dir, "branch", "-m", "main")

	prov := &mock.Provider{Replies: []string{"feat: add the greeting file"}}
	s := connect(t, builder(t, prov, func(c *config.Config) {
		c.ProtectedBranches = []string{"main"}
	}))

	result := call(t, s, "commit", map[string]any{"repoPath": dir})
	if !result.IsError {
		t.Fatal("the model committed on a protected branch")
	}
	if !strings.Contains(text(t, result), "protected") {
		t.Errorf("result = %q", text(t, result))
	}

	// No parameter may exist through which a model authorises itself, whatever
	// it is called — `allowProtectedBranch`, `force`, `confirmed`. Pinning the
	// whole property set rather than searching it for a word is what makes that
	// an invariant instead of a spelling check.
	want := map[string]map[string]bool{
		"commit": {"repoPath": true, "stageMode": true, "dryRun": true, "hint": true},
		"branch": {"repoPath": true, "ticket": true, "description": true},
	}
	tools, err := s.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools.Tools {
		expected, ok := want[tool.Name]
		if !ok {
			t.Errorf("unexpected tool %s; add its parameters to this test", tool.Name)
			continue
		}
		schema, err := json.Marshal(tool.InputSchema)
		if err != nil {
			t.Fatal(err)
		}
		var decoded struct {
			Properties map[string]json.RawMessage `json:"properties"`
		}
		if err := json.Unmarshal(schema, &decoded); err != nil {
			t.Fatal(err)
		}
		for name := range decoded.Properties {
			if !expected[name] {
				t.Errorf("tool %s exposes an unreviewed parameter %q: %s", tool.Name, name, schema)
			}
		}
		if got, expect := len(decoded.Properties), len(expected); got != expect {
			t.Errorf("tool %s has %d parameters, want %d: %s", tool.Name, got, expect, schema)
		}
	}
}

func TestReplayedCommitDoesNotCommitTwice(t *testing.T) {
	dir := repo(t)
	prov := &mock.Provider{Replies: []string{"feat: add the greeting file", "feat: add it again"}}
	s := connect(t, builder(t, prov, nil))

	if result := call(t, s, "commit", map[string]any{"repoPath": dir}); result.IsError {
		t.Fatalf("first commit failed: %s", text(t, result))
	}
	second := call(t, s, "commit", map[string]any{"repoPath": dir})
	if !second.IsError {
		t.Fatalf("a replayed call created a second commit: %s", text(t, second))
	}
	if got := strings.Count(run(t, dir, "log", "--format=%s"), "\n"); got != 1 {
		t.Errorf("%d commits in the log, want 1", got)
	}
}

func TestConcurrentCommitsOnOneRepoAreSerialised(t *testing.T) {
	dir := repo(t)
	testSerialisation(t, dir, dir)
}

func TestConcurrentCommitsSpellingTheRepoDifferentlyAreSerialised(t *testing.T) {
	dir := repo(t)
	sub := filepath.Join(dir, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	testSerialisation(t, dir, sub)
}

func testSerialisation(t *testing.T, dir, secondSpelling string) {
	t.Helper()

	var inFlight, maxInFlight atomic.Int32
	prov := &mock.Provider{
		Replies: []string{"feat: add the greeting file", "feat: add the greeting file"},
		Hook: func(int, string) {
			n := inFlight.Add(1)
			for {
				peak := maxInFlight.Load()
				if n <= peak || maxInFlight.CompareAndSwap(peak, n) {
					break
				}
			}
			time.Sleep(50 * time.Millisecond)
			inFlight.Add(-1)
		},
	}
	s := connect(t, builder(t, prov, nil))

	var wg sync.WaitGroup
	for _, path := range []string{dir, secondSpelling} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			call(t, s, "commit", map[string]any{"repoPath": path})
		}()
	}
	wg.Wait()

	if maxInFlight.Load() > 1 {
		t.Errorf("%d handlers ran at once on the same repository", maxInFlight.Load())
	}
	if got := strings.Count(run(t, dir, "log", "--format=%s"), "\n"); got != 1 {
		t.Errorf("%d commits, want 1: the second call should have found an empty index", got)
	}
}

func TestPanicBecomesAToolErrorAndKeepsTheSessionAlive(t *testing.T) {
	dir := repo(t)
	panicked := false
	build := builder(t, &mock.Provider{Replies: []string{"feat: add the greeting file"}}, nil)
	s := connect(t, func(ctx context.Context, repoPath string) (*app.App, error) {
		if !panicked {
			panicked = true
			panic("boom")
		}
		return build(ctx, repoPath)
	})

	result := call(t, s, "commit", map[string]any{"repoPath": dir})
	if !result.IsError {
		t.Fatal("the panic did not become a tool error")
	}
	if !strings.Contains(text(t, result), "internal error") {
		t.Errorf("result = %q", text(t, result))
	}

	// A dead process would fail here; Claude Code never restarts stdio servers.
	if result := call(t, s, "commit", map[string]any{"repoPath": dir}); result.IsError {
		t.Fatalf("the session did not survive the panic: %s", text(t, result))
	}
}

func TestCancellationReachesGit(t *testing.T) {
	dir := repo(t)
	started := make(chan struct{})
	prov := &mock.Provider{
		Replies: []string{"feat: add the greeting file"},
		Hook: func(int, string) {
			close(started)
			time.Sleep(5 * time.Second)
		},
	}
	s := connect(t, builder(t, prov, nil))

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = s.CallTool(ctx, &mcp.CallToolParams{
			Name:      "commit",
			Arguments: json.RawMessage(`{"repoPath":` + quote(dir) + `}`),
		})
	}()

	<-started
	cancel()

	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("cancellation never reached the handler")
	}
	// The repository has no commits, so a successful commit is the only way
	// HEAD could resolve at all.
	if cmd := exec.Command("git", "-C", dir, "rev-parse", "HEAD"); cmd.Run() == nil {
		t.Error("a cancelled call still committed")
	}
	// Cancelling between `git add` and `git commit` leaves the index staged on
	// purpose: it is the same rule as the CLI, nothing rolls the index back.
	if out := run(t, dir, "diff", "--cached", "--name-only"); !strings.Contains(out, "a.txt") {
		t.Error("the staged index was rolled back; it must be left as it was")
	}
}

func TestBranchTool(t *testing.T) {
	dir := repo(t)
	run(t, dir, "commit", "-m", "init")
	if err := os.WriteFile(filepath.Join(dir, "b.txt"), []byte("two\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	prov := &mock.Provider{Replies: []string{"feat add-user-auth"}}
	s := connect(t, builder(t, prov, nil))

	result := call(t, s, "branch", map[string]any{"repoPath": dir, "description": "add user auth"})
	if result.IsError {
		t.Fatalf("branch failed: %s", text(t, result))
	}
	if got := strings.TrimSpace(run(t, dir, "branch", "--show-current")); got != "feat/add-user-auth" {
		t.Errorf("current branch = %q", got)
	}
}

func TestMissingRepoPathIsAToolError(t *testing.T) {
	s := connect(t, builder(t, &mock.Provider{}, nil))
	result := call(t, s, "commit", map[string]any{})
	if !result.IsError || !strings.Contains(text(t, result), "repoPath") {
		t.Fatalf("result = %+v", result)
	}
}

func quote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func TestValidationFailureCarriesTheLastRejectedCandidate(t *testing.T) {
	dir := repo(t)
	prov := &mock.Provider{Replies: []string{"Feat: Add Thing", "Feat: Add Thing", "Feat: Add Thing"}}
	s := connect(t, builder(t, prov, nil))

	result := call(t, s, "commit", map[string]any{"repoPath": dir})
	if !result.IsError {
		t.Fatalf("an invalid message committed: %s", text(t, result))
	}
	if !strings.Contains(text(t, result), "Feat: Add Thing") {
		t.Errorf("result = %q, want the rejected candidate", text(t, result))
	}
}
