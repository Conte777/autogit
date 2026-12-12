package cli

import (
	"bufio"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/Conte777/autogit/internal/ui"
	"github.com/spf13/cobra"
)

type sample struct {
	Provider string
	Elapsed  time.Duration
	Rejected int
	Success  bool
}

func statsPath() (string, error) {
	dir, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "autogit", "stats.jsonl"), nil
}

// A single append per generation lets independent CLI and MCP processes
// share the log. A cache failure must never prevent a commit.
func recordStats(provider string, elapsed time.Duration, rejected int, success bool) {
	path, err := statsPath()
	if err != nil || os.MkdirAll(filepath.Dir(path), 0o700) != nil {
		return
	}
	f, err := os.OpenFile(filepath.Clean(path), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	_ = json.NewEncoder(f).Encode(sample{provider, elapsed, rejected, success})
	_ = f.Close()
}

func statsCmd(out *ui.UI) *cobra.Command {
	return &cobra.Command{Use: "stats", Short: "Summarize local generation statistics", Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error {
		path, err := statsPath()
		if err != nil {
			return err
		}
		f, err := os.Open(filepath.Clean(path))
		if errors.Is(err, os.ErrNotExist) {
			out.Print("No data. Enable \"stats\": true in global config.")
			return nil
		}
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		type total struct {
			calls, success, rejected int
			elapsed                  time.Duration
		}
		totals := map[string]total{}
		lines := bufio.NewScanner(f)
		for lines.Scan() {
			var s sample
			if json.Unmarshal(lines.Bytes(), &s) != nil {
				continue
			}
			t := totals[s.Provider]
			t.calls++
			if s.Success {
				t.success++
			}
			t.elapsed += s.Elapsed
			t.rejected += s.Rejected
			totals[s.Provider] = t
		}
		if err = lines.Err(); err != nil {
			return err
		}
		for _, name := range slices.Sorted(maps.Keys(totals)) {
			t := totals[name]
			out.Print("%s  calls=%d  successful=%d  candidates=%d  rejected=%d  avg=%s", name, t.calls, t.success, t.rejected+t.success, t.rejected, (t.elapsed / time.Duration(t.calls)).Round(time.Millisecond))
		}
		return nil
	}}
}
