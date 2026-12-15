package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/progamesigner/maestro/internal/ensemble"
	"github.com/progamesigner/maestro/internal/hc"
	"github.com/progamesigner/maestro/internal/hctest"
)

type harness struct {
	t     *testing.T
	core  *hctest.Core
	env   map[string]string
	dir   string
	getwd string // what Getwd returns; empty fails
	// answer replies to a prompt; nil means nobody can answer, as when stdin is not a terminal
	answer func(question string) bool
	asked  []string
	// conn wraps each connection Dial makes; dialErr, when set, may fail a dial instead.
	conn    func(hc.Full) hc.Full
	dialErr func() error
}

func newHarness(t *testing.T) *harness {
	return &harness{t: t, core: hctest.New(), env: map[string]string{}, dir: t.TempDir()}
}

func (h *harness) run(args ...string) (string, string, int) {
	h.t.Helper()
	var out, errb bytes.Buffer
	code := Run(context.Background(), h.with(&out, &errb), args)
	return out.String(), errb.String(), code
}

// with returns the Env of a test run that writes to stdout and stderr.
func (h *harness) with(stdout, stderr io.Writer) Env {
	return Env{
		Getenv: func(k string) string { return h.env[k] },
		Stdout: stdout, Stderr: stderr, Executable: "/opt/maestro/bin/baton",
		Now: func() time.Time { return time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC) },
		Dial: func(context.Context) (hc.Full, func(), error) {
			if h.dialErr != nil {
				if err := h.dialErr(); err != nil {
					return nil, nil, err
				}
			}
			var f hc.Full = h.core
			if h.conn != nil {
				f = h.conn(f)
			}
			return f, func() {}, nil
		},
		Confirm: func(q string) (bool, error) {
			h.asked = append(h.asked, q)
			if h.answer == nil {
				return false, errNoPrompt
			}
			return h.answer(q), nil
		},
		Getwd: func() (string, error) {
			if h.getwd == "" {
				return "", errors.New("no current folder in this test")
			}
			return h.getwd, nil
		},
		Git: func(ctx context.Context, args ...string) (string, error) {
			cmd := exec.CommandContext(ctx, "git", args...)
			cmd.Dir = h.dir
			b, err := cmd.Output()
			return string(b), err
		},
	}
}

func (h *harness) ok(args ...string) string {
	h.t.Helper()
	out, errs, code := h.run(args...)
	if code != 0 {
		h.t.Fatalf("baton %s: exit %d: %s", strings.Join(args, " "), code, errs)
	}
	return out
}

func (h *harness) git(args ...string) {
	h.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = h.dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	if b, err := cmd.CombinedOutput(); err != nil {
		h.t.Fatalf("git %v: %v\n%s", args, err, b)
	}
}

// ensemble starts an ensemble conducted by pm at t1, with engineer at t2, and no courier.
func (h *harness) ensemble() string { return h.ensembleWith("--no-courier") }

// ensembleWith starts the ensemble of h.ensemble with more init flags.
func (h *harness) ensembleWith(flags ...string) string {
	h.env["HC_TERMINAL_ID"] = "t1"
	h.core.AddTerminal("t1", nil)
	out := h.ok(append([]string{"init", "--title", "Checkout", "--conduct-here", "--name", "pm", "--agent", "claude"}, flags...)...)
	id := regexp.MustCompile(`Ensemble ([a-z0-9]{6})`).FindStringSubmatch(out)
	if id == nil {
		h.t.Fatalf("init said %q", out)
	}
	h.core.AddTerminal("t2", nil)
	h.ok("add", "engineer", "--agent", "codex", "--terminal", "t2")
	h.core.Statuses = map[string]string{"t1": "working", "t2": "idle"}
	return id[1]
}

func TestCueReadAndStatus(t *testing.T) {
	h := newHarness(t)
	h.ensemble()
	out := h.ok("cue", "@engineer", "the", "cart", "is", "yours")
	if out != "Posted #1. Delivered to engineer.\n" {
		t.Fatalf("cue said %q", out)
	}
	if sent := h.core.SentTo("t2"); len(sent) != 1 || sent[0] != "[maestro #1 from pm] @engineer the cart is yours" {
		t.Fatalf("typed %q", sent)
	}
	h.env["HC_TERMINAL_ID"] = "t2"
	if out := h.ok("tutti", "done with the cart"); !strings.Contains(out, "Queued until idle: pm (working)") {
		t.Fatalf("tutti said %q", out)
	}
	list := h.ok("read")
	if !strings.Contains(list, "#1 from pm") || !strings.Contains(list, "#2 from engineer via t2] @all done") {
		t.Fatalf("read = %q", list)
	}
	st := h.ok("status")
	for _, want := range []string{"Checkout (ensemble ", "conducted by pm", "NAME      AGENT", "engineer  codex", "idle", "undelivered  <- conductor", "Next: baton log"} {
		if !strings.Contains(st, want) {
			t.Errorf("status lacks %q:\n%s", want, st)
		}
	}
}

func TestJoiningLabelsTheTerminal(t *testing.T) {
	h := newHarness(t)
	id := h.ensemble()
	for _, term := range []string{"t1", "t2"} {
		got, _ := h.core.Get(context.Background(), term)
		if got.Labels["maestro.ensemble"] != id || got.Labels["maestro.player"] == "" {
			t.Errorf("%s labels = %v", term, got.Labels)
		}
	}
}

func TestTokenMovesWithStatusAndPosts(t *testing.T) {
	h := newHarness(t)
	id := h.ensemble()
	st := &ensemble.Store{Core: h.core}
	ctx := context.Background()
	c, _ := st.Load(ctx, id)
	a, _ := st.Token(ctx, c)
	h.core.SetStatus("t2", "working")
	b, _ := st.Token(ctx, c)
	h.ok("cue", "@engineer hi")
	c2, _ := st.Load(ctx, id)
	d, _ := st.Token(ctx, c2)
	if a == b || b == d || a == "" {
		t.Fatalf("tokens %s %s %s", a, b, d)
	}
	if again, _ := st.Token(ctx, c2); again != d {
		t.Fatal("token changed with nothing else changing")
	}
}

func TestLongPostReadsByNumber(t *testing.T) {
	h := newHarness(t)
	h.ensemble()
	body := "@engineer plan\n" + strings.Repeat("x", 800)
	h.ok("cue", body)
	typed := h.core.SentTo("t2")[0]
	if strings.Contains(typed, "xxxx") || !strings.Contains(typed, "Read it: baton read 1") {
		t.Fatalf("typed %q", typed)
	}
	if out := h.ok("read", "1"); !strings.HasSuffix(out, "\n  | @engineer plan\n  | "+strings.Repeat("x", 800)+"\n") {
		t.Fatalf("read 1 = %q", out)
	}
}

func TestPassNotifiesTheNewConductor(t *testing.T) {
	h := newHarness(t)
	h.ensemble()
	h.env["HC_TERMINAL_ID"] = "t2"
	if _, errs, code := h.run("pass", "engineer"); code == 0 || !strings.Contains(errs, "only the conductor") {
		t.Fatalf("engineer took the baton: %d %s", code, errs)
	}
	h.env["HC_TERMINAL_ID"] = "t1"
	if out := h.ok("pass", "engineer"); out != "engineer now conducts ensemble "+strings.Fields(h.ok("status"))[2][:6]+". Told engineer in #1.\n" {
		t.Fatalf("pass said %q", out)
	}
	if sent := h.core.SentTo("t2"); len(sent) != 1 || !strings.Contains(sent[0], "You conduct this ensemble now") {
		t.Fatalf("new conductor got %q", sent)
	}
	if sent := h.core.SentTo("t1"); len(sent) != 0 {
		t.Fatalf("pm passed the baton itself, yet got %q", sent)
	}
}

func TestPassByThePersonTellsTheOldConductor(t *testing.T) {
	h := newHarness(t)
	h.ensemble()
	h.core.Statuses["t1"] = "idle"
	h.env["HC_TERMINAL_ID"] = "t9"
	h.core.AddTerminal("t9", nil)
	out := h.ok("pass", "engineer")
	if !strings.Contains(out, "Told engineer in #1. Told pm in #2.") {
		t.Fatalf("pass said %q", out)
	}
	if sent := h.core.SentTo("t1"); len(sent) != 1 || !strings.Contains(sent[0], "@pm You no longer conduct this ensemble; @engineer does.") {
		t.Fatalf("old conductor got %q", sent)
	}
	h.env["HC_TERMINAL_ID"] = "t9"
	if out := h.ok("pass", "you"); out != "You conduct ensemble "+strings.Fields(h.ok("status"))[2][:6]+" now. Told engineer in #3.\n" {
		t.Fatalf("pass to you said %q", out)
	}
	if sent := h.core.SentTo("t2"); len(sent) != 2 || !strings.Contains(sent[1], "@engineer You no longer conduct this ensemble; @you does.") {
		t.Fatalf("engineer got %q", sent)
	}
}

func TestLeaseBlocksStagedCommit(t *testing.T) {
	h := newHarness(t)
	h.ensemble()
	h.git("init", "-q")
	os.MkdirAll(filepath.Join(h.dir, "src/ui"), 0o755)
	os.WriteFile(filepath.Join(h.dir, "src/ui/cart.tsx"), []byte("x"), 0o644)
	os.WriteFile(filepath.Join(h.dir, "README.md"), []byte("x"), 0o644)
	h.git("add", ".")

	h.env["HC_TERMINAL_ID"] = "t2"
	h.ok("lease", "src/ui/**", "--ttl", "2h")
	if _, _, code := h.run("lease", "check", "--staged"); code != 0 {
		t.Fatal("the holder was blocked")
	}
	h.env["HC_TERMINAL_ID"] = "t1"
	_, errs, code := h.run("lease", "check", "--staged")
	if code != 1 || !strings.Contains(errs, "src/ui/cart.tsx  (engineer holds src/ui/** until") || strings.Contains(errs, "README.md") {
		t.Fatalf("pm check: %d %s", code, errs)
	}
	// A terminal outside the ensemble, or no herdr at all, is never blocked.
	h.env["HC_TERMINAL_ID"] = "t9"
	if _, _, code := h.run("lease", "check", "--staged"); code != 0 {
		t.Fatal("blocked a terminal outside the ensemble")
	}
	delete(h.env, "HC_TERMINAL_ID")
	if _, _, code := h.run("lease", "check", "--staged"); code != 0 {
		t.Fatal("blocked a commit outside herdr")
	}
	// Moving a leased file away changes it too.
	h.git("-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-qm", "start")
	h.git("mv", "src/ui/cart.tsx", "cart.tsx")
	h.env["HC_TERMINAL_ID"] = "t1"
	if _, errs, code := h.run("lease", "check", "--staged"); code != 1 || !strings.Contains(errs, "src/ui/cart.tsx") {
		t.Fatalf("moving the leased file out: %d %s", code, errs)
	}
	h.env["HC_TERMINAL_ID"] = "t2"
	if out := h.ok("unlease"); out != "Dropped 1 lease(s).\n" {
		t.Fatalf("unlease said %q", out)
	}
	h.env["HC_TERMINAL_ID"] = "t1"
	if _, _, code := h.run("lease", "check", "--staged"); code != 0 {
		t.Fatal("blocked after the lease was dropped")
	}
}

func TestHookInstallKeepsExistingHook(t *testing.T) {
	h := newHarness(t)
	h.git("init", "-q")
	hooks := filepath.Join(h.dir, ".git", "hooks")
	os.MkdirAll(hooks, 0o755)
	mine := "#!/bin/sh\necho mine\n"
	os.WriteFile(filepath.Join(hooks, "pre-commit"), []byte(mine), 0o755)

	out := h.ok("hook", "install")
	if !strings.Contains(out, "Kept your pre-commit hook") {
		t.Fatalf("install said %q", out)
	}
	script, _ := os.ReadFile(filepath.Join(hooks, "pre-commit"))
	if !strings.Contains(string(script), "baton='/opt/maestro/bin/baton'") || !strings.Contains(string(script), "pre-commit.maestro-prev") {
		t.Fatalf("hook = %s", script)
	}
	if info, _ := os.Stat(filepath.Join(hooks, "pre-commit")); info.Mode()&0o100 == 0 {
		t.Fatal("hook is not executable")
	}
	if out := h.ok("hook", "install"); strings.Contains(out, "Kept") {
		t.Fatal("reinstall moved its own hook aside")
	}
	h.ok("hook", "uninstall")
	if got, _ := os.ReadFile(filepath.Join(hooks, "pre-commit")); string(got) != mine {
		t.Fatalf("restored hook = %q", got)
	}
}

func TestHookRunsTheCheckAndChains(t *testing.T) {
	h := newHarness(t)
	h.git("init", "-q")
	hooks := filepath.Join(h.dir, ".git", "hooks")
	os.MkdirAll(hooks, 0o755)
	log := filepath.Join(h.dir, "ran")
	os.WriteFile(filepath.Join(hooks, "pre-commit"), []byte("#!/bin/sh\necho prev >> "+log+"\n"), 0o755)
	// A stand-in baton that records how the hook called it.
	fake := filepath.Join(h.dir, "baton")
	os.WriteFile(fake, []byte("#!/bin/sh\necho \"baton $*\" >> "+log+"\nexit 1\n"), 0o755)
	h.ok("hook", "install")
	script := filepath.Join(hooks, "pre-commit")
	b, _ := os.ReadFile(script)
	os.WriteFile(script, []byte(strings.Replace(string(b), "'/opt/maestro/bin/baton'", shellQuote(fake), 1)), 0o755)

	err := exec.Command(script).Run()
	got, _ := os.ReadFile(log)
	if err == nil || string(got) != "prev\nbaton lease check --staged\n" {
		t.Fatalf("hook err = %v, ran:\n%s", err, got)
	}
}

func TestHookRespectsHooksPath(t *testing.T) {
	h := newHarness(t)
	h.git("init", "-q")
	h.git("config", "core.hooksPath", ".husky")
	out := h.ok("hook", "install")
	if !strings.Contains(out, ".husky") || !strings.Contains(out, "'/opt/maestro/bin/baton' lease check --staged || exit 1") {
		t.Fatalf("install said %q", out)
	}
	if _, err := os.Stat(filepath.Join(h.dir, ".git", "hooks", "pre-commit")); err == nil {
		t.Fatal("wrote a hook git will not run")
	}
}

func TestUnknownCommandAndHelp(t *testing.T) {
	h := newHarness(t)
	if _, _, code := h.run("frobnicate"); code != 2 {
		t.Fatal("unknown command did not exit 2")
	}
	if out := h.ok("help"); !strings.Contains(out, "baton cue") {
		t.Fatal("help lacks commands")
	}
	if _, errs, code := h.run("status"); code != 1 || !strings.Contains(errs, "no ensemble is open") {
		t.Fatalf("status without an ensemble: %d %s", code, errs)
	}
}

// started lists the programs Run started, leaving out couriers.
func (h *harness) started() []hctest.Started {
	var out []hctest.Started
	for _, r := range h.core.Runs {
		if r.Spec.Labels[ensemble.LabelKind] != "courier" {
			out = append(out, r)
		}
	}
	return out
}

func TestEnsembleFlagAndEnvironment(t *testing.T) {
	h := newHarness(t)
	id := h.ensemble()
	h.env["HC_TERMINAL_ID"] = "t9"
	h.core.AddTerminal("t9", nil)
	out, errs, code := h.run("status", "--ensemble", id)
	if code != 0 || !strings.Contains(out, id) || errs != "" {
		t.Fatalf("--ensemble: %d %q %q", code, out, errs)
	}
	// Unknown flags fail, while unrelated environment variables have no effect.
	if _, errs, code = h.run("status", "--unknown", id); code == 0 || !strings.Contains(errs, "flag provided but not defined: -unknown") {
		t.Fatalf("--unknown: %d %q", code, errs)
	}
	h.env["MAESTRO_UNKNOWN"] = "nosuch"
	if out, errs, code = h.run("status"); code != 0 || !strings.Contains(out, id) || errs != "" {
		t.Fatalf("MAESTRO_UNKNOWN was read: %d %q %q", code, out, errs)
	}
	h.env["MAESTRO_ENSEMBLE"] = "nosuch"
	if _, _, code = h.run("status"); code == 0 {
		t.Fatal("MAESTRO_ENSEMBLE was not read")
	}
}

func TestPlayerEnvironment(t *testing.T) {
	h := newHarness(t)
	h.ensemble()
	delete(h.env, "HC_TERMINAL_ID")
	h.env["MAESTRO_PLAYER"] = "engineer"
	if out := h.ok("cue", "@pm", "hi"); !strings.Contains(out, "Posted #1") {
		t.Fatalf("cue said %q", out)
	}
	if got := h.ok("read", "1"); !strings.Contains(got, "from engineer") {
		t.Fatalf("read 1 = %q", got)
	}
	delete(h.env, "MAESTRO_PLAYER")
	h.env["MAESTRO_OTHER"] = "engineer" // an unrelated variable is not read: this posts as you
	if _, errs, code := h.run("cue", "@pm", "again"); code != 0 || errs != "" {
		t.Fatalf("MAESTRO_OTHER: %d %q", code, errs)
	}
	if got := h.ok("read", "2"); !strings.Contains(got, "from you") {
		t.Fatalf("read 2 = %q", got)
	}
	h.env["MAESTRO_PLAYER"] = "pm"
	h.ok("cue", "@engineer", "from pm")
	if got := h.ok("read", "3"); !strings.Contains(got, "from pm") {
		t.Fatalf("read 3 = %q", got)
	}
}

func TestRefusedLeaseTellsTheHolderOnce(t *testing.T) {
	h := newHarness(t)
	h.ensemble()
	h.git("init", "-q")
	os.MkdirAll(filepath.Join(h.dir, "src/ui"), 0o755)
	os.WriteFile(filepath.Join(h.dir, "src/ui/cart.tsx"), []byte("x"), 0o644)
	h.git("add", ".")
	h.env["HC_TERMINAL_ID"] = "t2"
	h.ok("lease", "src/ui/**")
	h.env["HC_TERMINAL_ID"] = "t1"
	for i := 0; i < 2; i++ {
		_, errs, code := h.run("lease", "check", "--staged")
		if code != 1 || (i == 0) != strings.Contains(errs, "Told engineer in #") {
			t.Fatalf("check %d: %d %s", i, code, errs)
		}
	}
	log := h.ok("log", "-n", "0")
	if strings.Count(log, "I could not commit src/ui/cart.tsx: your lease on src/ui/** holds it.") != 1 {
		t.Fatalf("log:\n%s", log)
	}
	// You see who is stuck until the lease that stopped it is gone.
	needs := func() []map[string]any {
		var snap struct {
			Needs []map[string]any `json:"needs_you"`
		}
		if err := json.Unmarshal([]byte(h.ok("snapshot", "--json")), &snap); err != nil {
			t.Fatal(err)
		}
		return snap.Needs
	}
	if got := needs(); len(got) != 1 || got[0]["player"] != "pm" || got[0]["type"] != "error" ||
		got[0]["key"] != "lease:pm" || got[0]["msg"] != "blocked by engineer's lease on src/ui/**" || got[0]["since_ms"] == nil {
		t.Fatalf("needs_you after the refusal: %v", got)
	}
	h.env["HC_TERMINAL_ID"] = "t2"
	h.ok("unlease")
	if got := needs(); len(got) != 0 {
		t.Fatalf("needs_you after unlease: %v", got)
	}
}
