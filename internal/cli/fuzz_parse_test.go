package cli

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// fromGit lists the arguments pushedPaths itself adds; anything else it passes to git came from stdin.
var fromGit = []string{"cat-file", "-e", "log", "--format=", "--name-only", "--no-renames", "-z", "--not", "--remotes"}

var objectArg = regexp.MustCompile(`^\^?([0-9a-f]{40}|[0-9a-f]{64})(\^\{commit\})?$`)

// FuzzPushInput feeds any text to the pre-push stdin parser. Only object names may reach git from it, so a
// crafted line can never pass git an option or a revision range.
func FuzzPushInput(f *testing.F) {
	sha := strings.Repeat("a", 40)
	for _, s := range []string{
		"refs/heads/main " + sha + " refs/heads/main " + strings.Repeat("b", 40) + "\n",
		"refs/heads/x " + sha + " refs/heads/x " + strings.Repeat("0", 40) + "\n",
		"(delete) " + strings.Repeat("0", 40) + " refs/heads/x " + sha + "\n",
		"a --output=/tmp/x b " + sha + "\n",
		"a HEAD~3..HEAD b c\n",
		"a " + sha + " b --all\n",
		"a " + strings.Repeat("A", 40) + " b c\n",
		"\n\n a b c d e\n",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, input string) {
		var calls [][]string
		r := &runner{ctx: context.Background(), Env: Env{Stdout: io.Discard, Stderr: io.Discard,
			Getenv: func(string) string { return "" },
			Git: func(_ context.Context, args ...string) (string, error) {
				calls = append(calls, args)
				if args[0] == "cat-file" && len(calls)%2 == 0 {
					return "", os.ErrNotExist // the remote tip is unknown here
				}
				return "src/a.go\x00", nil
			},
		}}
		r.pushedPaths(strings.NewReader(input))
		for _, args := range calls {
			for _, a := range args {
				if !slices.Contains(fromGit, a) && !objectArg.MatchString(a) {
					t.Fatalf("input %q reached git as %q in %q", input, a, args)
				}
			}
		}
	})
}

// FuzzToolInput feeds Claude Code hook inputs with any file path and cwd to the --tool check. A path it
// returns must be clean, relative and inside the project's repository.
func FuzzToolInput(f *testing.F) {
	repo := f.TempDir()
	if b, err := exec.Command("git", "init", "-q", repo).CombinedOutput(); err != nil {
		f.Fatalf("git init: %v %s", err, b)
	}
	os.MkdirAll(filepath.Join(repo, "src", "ui"), 0o755)
	os.Symlink("/", filepath.Join(repo, "root"))
	for _, s := range []struct {
		path, cwd string
		notebook  bool
	}{
		{repo + "/src/ui/cart.tsx", repo, false},
		{"src/ui/new/x.go", repo, false},
		{repo + "/../x", repo, false},
		{repo + "/root/etc/passwd", repo, false},
		{"../../etc/passwd", repo + "/src", true},
		{"", repo, false},
		{repo + "/.git/config", repo, false},
		{repo + "/src/ui/\x00x", repo, false},
		{"-C", "-q", false},
	} {
		f.Add(s.path, s.cwd, s.notebook)
	}
	f.Fuzz(func(t *testing.T, path, cwd string, notebook bool) {
		key := "file_path"
		if notebook {
			key = "notebook_path"
		}
		in, _ := json.Marshal(map[string]any{"hook_event_name": "PreToolUse", "cwd": cwd, "tool_input": map[string]string{key: path}})
		r := &runner{ctx: context.Background(), Env: Env{Stdout: io.Discard, Stderr: io.Discard,
			Getenv: func(k string) string {
				if k == "CLAUDE_PROJECT_DIR" {
					return repo
				}
				return ""
			},
			Git: func(ctx context.Context, args ...string) (string, error) {
				b, err := exec.CommandContext(ctx, "git", args...).Output()
				return string(b), err
			},
		}}
		paths, err := r.toolPaths(strings.NewReader(string(in)))
		if err != nil {
			return
		}
		for _, p := range paths {
			if p == "" || filepath.IsAbs(p) || filepath.Clean(p) != p || p == ".." || strings.HasPrefix(p, "../") {
				t.Fatalf("path %q (cwd %q) gave %q", path, cwd, p)
			}
		}
	})
}
