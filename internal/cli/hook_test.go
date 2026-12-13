package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/progamesigner/maestro/internal/hc"
	"github.com/progamesigner/maestro/internal/hctest"
)

// runIn runs baton with the given standard input.
func (h *harness) runIn(input string, args ...string) (string, string, int) {
	h.t.Helper()
	old := stdin
	stdin = strings.NewReader(input)
	defer func() { stdin = old }()
	return h.run(args...)
}

func (h *harness) gitOut(args ...string) string {
	h.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = h.dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	b, err := cmd.Output()
	if err != nil {
		h.t.Fatalf("git %v: %v", args, err)
	}
	return strings.TrimSpace(string(b))
}

func (h *harness) write(name, body string) {
	h.t.Helper()
	p := filepath.Join(h.dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		h.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) commit(msg string, files ...string) {
	h.t.Helper()
	for _, f := range files {
		h.write(f, msg)
	}
	h.git("add", ".")
	h.git("commit", "-q", "--no-verify", "-m", msg)
}

// pushRepo makes a git repository at h.dir with one pushed commit on main, and a bare remote beside it.
func (h *harness) pushRepo() string {
	h.t.Helper()
	remote := filepath.Join(h.t.TempDir(), "remote.git")
	h.git("init", "-q", "--bare", "-b", "main", remote)
	h.git("init", "-q", "-b", "main")
	h.git("config", "user.name", "test")
	h.git("config", "user.email", "test@example.invalid")
	h.git("config", "commit.gpgsign", "false")
	h.git("remote", "add", "origin", remote)
	h.commit("start", "README.md")
	h.git("push", "-q", "origin", "main")
	return remote
}

func TestHookInstallAddsPrePush(t *testing.T) {
	h := newHarness(t)
	h.git("init", "-q")
	hooks := filepath.Join(h.dir, ".git", "hooks")
	os.MkdirAll(hooks, 0o755)
	mine := "#!/bin/sh\necho mine\n"
	os.WriteFile(filepath.Join(hooks, "pre-push"), []byte(mine), 0o755)

	out := h.ok("hook", "install")
	if !strings.Contains(out, "Kept your pre-push hook as pre-push.maestro-prev") || strings.Contains(out, "Kept your pre-commit") {
		t.Fatalf("install said %q", out)
	}
	script, _ := os.ReadFile(filepath.Join(hooks, "pre-push"))
	if !strings.Contains(string(script), "lease check --push") || !strings.Contains(string(script), "pre-push.maestro-prev") {
		t.Fatalf("pre-push = %s", script)
	}
	if _, err := os.Stat(filepath.Join(hooks, "pre-commit")); err != nil {
		t.Fatal("no pre-commit hook beside it")
	}
	h.ok("hook", "uninstall")
	if got, _ := os.ReadFile(filepath.Join(hooks, "pre-push")); string(got) != mine {
		t.Fatalf("restored pre-push = %q", got)
	}
	if _, err := os.Stat(filepath.Join(hooks, "pre-commit")); err == nil {
		t.Fatal("uninstall left the pre-commit hook")
	}
}

func TestHooksPathPrintsBothLines(t *testing.T) {
	h := newHarness(t)
	h.git("init", "-q")
	h.git("config", "core.hooksPath", ".husky")
	out := h.ok("hook", "install")
	if !strings.Contains(out, "pre-push:  '/opt/maestro/bin/baton' lease check --push || exit 1") {
		t.Fatalf("install said %q", out)
	}
}

// A real git push runs the previous pre-push hook and then baton, each with the refs on stdin.
func TestPrePushHookChainsAndPassesRefs(t *testing.T) {
	h := newHarness(t)
	h.pushRepo()
	hooks := filepath.Join(h.dir, ".git", "hooks")
	prevLog, batonLog := filepath.Join(h.dir, "..prev"), filepath.Join(h.dir, "..baton")
	os.WriteFile(filepath.Join(hooks, "pre-push"), []byte("#!/bin/sh\necho \"$1\" > "+prevLog+"\ncat >> "+prevLog+"\n"), 0o755)
	fake := filepath.Join(t.TempDir(), "baton")
	os.WriteFile(fake, []byte("#!/bin/sh\necho \"baton $*\" > "+batonLog+"\ncat >> "+batonLog+"\nexit 1\n"), 0o755)
	h.ok("hook", "install")
	script := filepath.Join(hooks, "pre-push")
	b, _ := os.ReadFile(script)
	os.WriteFile(script, []byte(strings.Replace(string(b), "'/opt/maestro/bin/baton'", shellQuote(fake), 1)), 0o755)

	h.commit("cart", "src/ui/cart.tsx")
	sha := h.gitOut("rev-parse", "HEAD")
	cmd := exec.Command("git", "push", "-q", "origin", "main")
	cmd.Dir = h.dir
	if err := cmd.Run(); err == nil {
		t.Fatal("push went through although baton refused it")
	}
	refs := "refs/heads/main " + sha + " refs/heads/main " + h.gitOut("rev-parse", "origin/main") + "\n"
	if got, _ := os.ReadFile(prevLog); string(got) != "origin\n"+refs {
		t.Fatalf("previous hook got %q", got)
	}
	if got, _ := os.ReadFile(batonLog); string(got) != "baton lease check --push\n"+refs {
		t.Fatalf("baton got %q", got)
	}
}

func TestLeaseBlocksPush(t *testing.T) {
	h := newHarness(t)
	h.crew()
	h.pushRepo()
	base := h.gitOut("rev-parse", "HEAD")
	h.commit("cart", "src/ui/cart.tsx")
	h.commit("docs", "docs/a.md")
	h.commit("cart again", "README.md")
	tip := h.gitOut("rev-parse", "HEAD")
	h.env["HC_TERMINAL_ID"] = "t2"
	h.ok("lease", "src/ui/**", "--ttl", "2h")
	h.ok("lease", "README.md", "--ttl", "2h")

	update := "refs/heads/main " + tip + " refs/heads/main " + base + "\n"
	if _, errs, code := h.runIn(update, "lease", "check", "--push"); code != 0 {
		t.Fatalf("the holder was blocked: %s", errs)
	}
	h.env["HC_TERMINAL_ID"] = "t1"
	_, errs, code := h.runIn(update, "lease", "check", "--push")
	if code != 1 || !strings.Contains(errs, "pm cannot push commits that change") ||
		!strings.Contains(errs, "src/ui/cart.tsx  (engineer holds src/ui/**") || !strings.Contains(errs, "README.md  (engineer holds README.md") ||
		strings.Contains(errs, "docs/a.md") {
		t.Fatalf("pm push: %d %s", code, errs)
	}
	// README.md changed in a pushed commit, but the commit that was already on the remote is not checked again.
	h.git("push", "-q", "--no-verify", "origin", "main")
	h.commit("docs only", "docs/b.md")
	again := "refs/heads/main " + h.gitOut("rev-parse", "HEAD") + " refs/heads/main " + tip + "\n"
	if _, errs, code := h.runIn(again, "lease", "check", "--push"); code != 0 {
		t.Fatalf("blocked a push of unleased files: %s", errs)
	}

	// A new branch pushes only the commits no remote branch has.
	h.git("checkout", "-q", "-b", "feature")
	h.commit("feature", "src/ui/feature.tsx")
	zero := strings.Repeat("0", 40)
	newBranch := "refs/heads/feature " + h.gitOut("rev-parse", "HEAD") + " refs/heads/feature " + zero + "\n"
	_, errs, code = h.runIn(newBranch, "lease", "check", "--push")
	if code != 1 || !strings.Contains(errs, "src/ui/feature.tsx") || strings.Contains(errs, "cart.tsx") {
		t.Fatalf("new branch: %d %s", code, errs)
	}
	// A remote tip we never fetched falls back to what no remote branch has.
	unknown := "refs/heads/feature " + h.gitOut("rev-parse", "HEAD") + " refs/heads/feature " + strings.Repeat("ab", 20) + "\n"
	if _, errs, code = h.runIn(unknown, "lease", "check", "--push"); code != 1 || strings.Contains(errs, "cart.tsx") {
		t.Fatalf("unknown remote tip: %d %s", code, errs)
	}
	// Deleting a branch pushes nothing.
	del := "(delete) " + zero + " refs/heads/feature " + tip + "\n"
	if _, errs, code := h.runIn(del, "lease", "check", "--push"); code != 0 {
		t.Fatalf("deletion was blocked: %s", errs)
	}
	// Outside the crew, nothing is checked.
	h.env["HC_TERMINAL_ID"] = "t9"
	if _, _, code := h.runIn(update, "lease", "check", "--push"); code != 0 {
		t.Fatal("blocked a terminal outside the crew")
	}
}

func toolInput(tool, key, path, cwd string) string {
	b, _ := json.Marshal(map[string]any{
		"hook_event_name": "PreToolUse", "tool_name": tool, "cwd": cwd,
		"tool_input": map[string]any{key: path, "content": "x"},
	})
	return string(b)
}

func TestLeaseBlocksClaudeEdit(t *testing.T) {
	h := newHarness(t)
	h.crew()
	h.pushRepo()
	h.write("src/ui/cart.tsx", "x")
	h.env["CLAUDE_PROJECT_DIR"] = h.dir
	h.env["HC_TERMINAL_ID"] = "t2"
	h.ok("lease", "src/ui/**", "--ttl", "2h")
	cart := filepath.Join(h.dir, "src/ui/cart.tsx")
	if _, errs, code := h.runIn(toolInput("Edit", "file_path", cart, h.dir), "lease", "check", "--tool"); code != 0 {
		t.Fatalf("the holder was blocked: %s", errs)
	}

	h.env["HC_TERMINAL_ID"] = "t1"
	_, errs, code := h.runIn(toolInput("Edit", "file_path", cart, h.dir), "lease", "check", "--tool")
	if code != 2 || !strings.Contains(errs, "pm cannot edit files that other members hold") || !strings.Contains(errs, "src/ui/cart.tsx  (engineer holds src/ui/**") {
		t.Fatalf("pm edit: %d %s", code, errs)
	}
	link := filepath.Join(t.TempDir(), "link")
	os.Symlink(h.dir, link)
	blocked := []struct{ name, tool, key, path, cwd string }{
		{"new file in a new folder", "Write", "file_path", filepath.Join(h.dir, "src/ui/new/thing.tsx"), "/"},
		{"notebook", "NotebookEdit", "notebook_path", filepath.Join(h.dir, "src/ui/n.ipynb"), "/"},
		{"relative to cwd", "MultiEdit", "file_path", "ui/cart.tsx", filepath.Join(h.dir, "src")},
		{"through a symlink", "Edit", "file_path", filepath.Join(link, "src/ui/cart.tsx"), "/"},
	}
	for _, c := range blocked {
		if _, errs, code := h.runIn(toolInput(c.tool, c.key, c.path, c.cwd), "lease", "check", "--tool"); code != 2 {
			t.Errorf("%s: exit %d %s", c.name, code, errs)
		}
	}
	other := filepath.Join(t.TempDir(), "other")
	os.MkdirAll(filepath.Join(other, "src/ui"), 0o755)
	if b, err := exec.Command("git", "init", "-q", other).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, b)
	}
	allowed := map[string]string{
		"another repository":  toolInput("Edit", "file_path", filepath.Join(other, "src/ui/cart.tsx"), h.dir),
		"unleased file":       toolInput("Edit", "file_path", filepath.Join(h.dir, "README.md"), h.dir),
		"outside the repo":    toolInput("Write", "file_path", filepath.Join(t.TempDir(), "src/ui/cart.tsx"), "/"),
		"no path":             `{"tool_name":"Edit","tool_input":{}}`,
		"input it can't read": `not json`,
	}
	for name, in := range allowed {
		if _, errs, code := h.runIn(in, "lease", "check", "--tool"); code != 0 {
			t.Errorf("%s: exit %d %s", name, code, errs)
		}
	}
}

func readJSON(t *testing.T, path string) any {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatalf("%s: %v\n%s", path, err, b)
	}
	return v
}

func TestClaudeHookMergesSettings(t *testing.T) {
	h := newHarness(t)
	h.git("init", "-q")
	mine := `{
  "permissions": {"allow": ["Bash(go test:*)", "Bash(make && make test)", "Bash(echo <x> > y)"]},
  "hooks": {
    "PreToolUse": [
      {"matcher": "Bash", "hooks": [{"type": "command", "command": "check-bash"}]},
      {"matcher": "Edit", "hooks": [{"type": "command", "command": "fmt-check", "timeout": 5}]}
    ],
    "Stop": [{"hooks": [{"type": "command", "command": "notify"}]}]
  },
  "model": "opus"
}
`
	h.write(".claude/settings.local.json", mine)
	file := filepath.Join(h.dir, ".claude/settings.local.json")

	if out := h.ok("hook", "install", "--claude"); !strings.Contains(out, "Edit, Write, MultiEdit, NotebookEdit") {
		t.Fatalf("install said %q", out)
	}
	// Reinstalling replaces an entry that points at an older baton.
	b, _ := os.ReadFile(file)
	os.WriteFile(file, []byte(strings.Replace(string(b), "/opt/maestro/bin/baton", "/old/baton", 1)), 0o644)
	h.ok("hook", "install", "--claude")
	b, _ = os.ReadFile(file)
	got := string(b)
	if strings.Count(got, "lease check --tool") != 1 || !strings.Contains(got, `"command": "'/opt/maestro/bin/baton' lease check --tool"`) ||
		!strings.Contains(got, `"matcher": "Edit|Write|MultiEdit|NotebookEdit"`) {
		t.Fatalf("settings after two installs:\n%s", got)
	}
	if !strings.Contains(got, `"Bash(make && make test)"`) || !strings.Contains(got, `"Bash(echo <x> > y)"`) {
		t.Fatalf("escaped the user's strings:\n%s", got)
	}
	if p, m := strings.Index(got, `"permissions"`), strings.Index(got, `"model"`); p < 0 || m < p {
		t.Fatalf("keys moved:\n%s", got)
	}
	if _, err := os.Stat(filepath.Join(h.dir, ".claude/settings.json")); err == nil {
		t.Fatal("wrote settings.json")
	}
	pre := readJSON(t, file).(map[string]any)["hooks"].(map[string]any)["PreToolUse"].([]any)
	if len(pre) != 3 {
		t.Fatalf("PreToolUse = %v", pre)
	}

	h.ok("hook", "uninstall", "--claude")
	var want any
	json.Unmarshal([]byte(mine), &want)
	if got := readJSON(t, file); !reflect.DeepEqual(got, want) {
		t.Fatalf("uninstall left %v", got)
	}
	if out := h.ok("hook", "uninstall", "--claude"); !strings.Contains(out, "No Maestro Claude Code hook") {
		t.Fatalf("second uninstall said %q", out)
	}
}

func TestClaudeHookCreatesAndRemovesItsFile(t *testing.T) {
	h := newHarness(t)
	h.git("init", "-q")
	h.git("config", "core.excludesFile", "/dev/null") // the global one may already ignore the file
	h.ok("hook", "install", "--claude")
	file := filepath.Join(h.dir, ".claude/settings.local.json")
	want := map[string]any{"hooks": map[string]any{"PreToolUse": []any{map[string]any{
		"matcher": "Edit|Write|MultiEdit|NotebookEdit",
		"hooks":   []any{map[string]any{"type": "command", "command": "'/opt/maestro/bin/baton' lease check --tool", "timeout": float64(10)}},
	}}}}
	if got := readJSON(t, file); !reflect.DeepEqual(got, any(want)) {
		t.Fatalf("settings = %v", got)
	}
	if _, err := os.Stat(filepath.Join(h.dir, ".git/hooks/pre-commit")); err == nil {
		t.Fatal("--claude also installed the git hooks")
	}
	if st := h.gitOut("status", "--porcelain", "--untracked-files=all"); st != "" {
		t.Fatalf("git sees the settings file: %q", st)
	}
	h.ok("hook", "install", "--claude")
	if b, _ := os.ReadFile(filepath.Join(h.dir, ".git/info/exclude")); strings.Count(string(b), "/.claude/settings.local.json") != 1 {
		t.Fatalf("exclude = %q", b)
	}
	h.ok("hook", "uninstall", "--claude")
	if b, _ := os.ReadFile(file); string(b) != "{}\n" {
		t.Fatalf("after uninstall the file holds %q", b)
	}
	h.write(".claude/settings.local.json", "[1]")
	if _, errs, code := h.run("hook", "install", "--claude"); code != 1 || !strings.Contains(errs, "not a JSON object") {
		t.Fatalf("broken settings: %d %s", code, errs)
	}
}

// hungCore answers nothing until the caller gives up, like a wedged core or an SSH hub that never replies.
type hungCore struct{ *hctest.Core }

func (hungCore) DocGet(ctx context.Context, _ string) (hc.Doc, error) {
	<-ctx.Done()
	return hc.Doc{}, ctx.Err()
}

func TestLeaseCheckGivesUpOnAHungCore(t *testing.T) {
	h := newHarness(t)
	h.pushRepo()
	h.write("src/ui/cart.tsx", "x")
	h.git("add", ".")
	h.env["HC_TERMINAL_ID"] = "t1"
	old := leaseTimeout
	leaseTimeout = 50 * time.Millisecond
	defer func() { leaseTimeout = old }()
	dials := map[string]func(ctx context.Context, on string) (hc.Full, func(), error){
		"dial hangs": func(ctx context.Context, _ string) (hc.Full, func(), error) {
			<-ctx.Done()
			return nil, nil, ctx.Err()
		},
		"dial never returns": func(context.Context, string) (hc.Full, func(), error) {
			select {}
		},
		"reads hang": func(context.Context, string) (hc.Full, func(), error) {
			return hungCore{h.core}, func() {}, nil
		},
	}
	for name, dial := range dials {
		var out, errb bytes.Buffer
		e := Env{
			Getenv: func(k string) string { return h.env[k] }, Stdout: &out, Stderr: &errb,
			Executable: "/opt/maestro/bin/baton", Now: time.Now, Dial: dial,
			Git: func(ctx context.Context, args ...string) (string, error) {
				cmd := exec.CommandContext(ctx, "git", args...)
				cmd.Dir = h.dir
				b, err := cmd.Output()
				return string(b), err
			},
		}
		start := time.Now()
		code := Run(context.Background(), e, []string{"lease", "check", "--staged"})
		if code != 0 || !strings.Contains(errb.String(), "did not answer within 50ms") || time.Since(start) > 5*time.Second {
			t.Errorf("%s: exit %d after %s: %s", name, code, time.Since(start), errb.String())
		}
	}
}

func TestHookUninstallUnderHooksPath(t *testing.T) {
	h := newHarness(t)
	h.git("init", "-q")
	h.ok("hook", "install")
	h.git("config", "core.hooksPath", ".husky")
	out := h.ok("hook", "uninstall")
	if !strings.Contains(out, "Removed the Maestro pre-commit hook") || !strings.Contains(out, "lines from the hooks in .husky") {
		t.Fatalf("uninstall said %q", out)
	}
	for _, name := range []string{"pre-commit", "pre-push"} {
		if _, err := os.Stat(filepath.Join(h.dir, ".git/hooks", name)); err == nil {
			t.Errorf("%s is still installed", name)
		}
	}
}

func TestPreCommitChainKeepsStdinEmpty(t *testing.T) {
	h := newHarness(t)
	h.git("init", "-q")
	hooks := filepath.Join(h.dir, ".git", "hooks")
	os.MkdirAll(hooks, 0o755)
	log := filepath.Join(h.dir, "ran")
	os.WriteFile(filepath.Join(hooks, "pre-commit"), []byte("#!/bin/sh\nwc -c > "+log+"\n"), 0o755)
	h.ok("hook", "install")
	script := filepath.Join(hooks, "pre-commit")
	b, _ := os.ReadFile(script)
	os.WriteFile(script, []byte(strings.Replace(string(b), "'/opt/maestro/bin/baton'", "/bin/true", 1)), 0o755)
	cmd := exec.Command(script)
	cmd.Stdin = strings.NewReader("")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(log); strings.TrimSpace(string(got)) != "0" {
		t.Fatalf("the previous hook read %q bytes", got)
	}
}

func TestClaudeHookWritesThroughSymlinkAndKeepsMode(t *testing.T) {
	h := newHarness(t)
	h.git("init", "-q")
	shared := filepath.Join(h.dir, "config", "shared.json")
	os.MkdirAll(filepath.Dir(shared), 0o755)
	os.WriteFile(shared, []byte("{}\n"), 0o600)
	os.MkdirAll(filepath.Join(h.dir, ".claude"), 0o755)
	file := filepath.Join(h.dir, ".claude/settings.local.json")
	os.Symlink(shared, file)

	if out := h.ok("hook", "install", "--claude"); strings.Contains(out, "exclude") {
		t.Fatalf("touched the excludes for a file baton did not create: %q", out)
	}
	if info, err := os.Lstat(file); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("replaced the symlink")
	}
	if info, _ := os.Stat(shared); info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v", info.Mode())
	}
	if b, _ := os.ReadFile(shared); !strings.Contains(string(b), "lease check --tool") {
		t.Fatalf("target = %s", b)
	}
	h.ok("hook", "uninstall", "--claude")
	if b, err := os.ReadFile(shared); err != nil || string(b) != "{}\n" {
		t.Fatalf("after uninstall: %q %v", b, err)
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(shared), ".settings.local.json.*")); len(left) > 0 {
		t.Fatalf("left temp files %v", left)
	}
}

func TestClaudeHookCreatesTheTargetOfADanglingSymlink(t *testing.T) {
	h := newHarness(t)
	h.git("init", "-q")
	h.git("config", "core.excludesFile", "/dev/null")
	target := filepath.Join(h.dir, "config", "settings.json")
	os.MkdirAll(filepath.Join(h.dir, ".claude"), 0o755)
	file := filepath.Join(h.dir, ".claude/settings.local.json")
	os.Symlink(target, file)

	if out := h.ok("hook", "install", "--claude"); strings.Contains(out, "exclude") {
		t.Fatalf("excluded a file the user linked: %q", out)
	}
	if info, err := os.Lstat(file); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("replaced the symlink")
	}
	if b, _ := os.ReadFile(target); !strings.Contains(string(b), "lease check --tool") {
		t.Fatalf("target = %q", b)
	}
}
