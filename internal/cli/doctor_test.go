package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/progamesigner/maestro/internal/crew"
	"github.com/progamesigner/maestro/internal/hc"
	"github.com/progamesigner/maestro/internal/hctest"
)

// doctorEnv gives the harness hc on PATH, a HOME and an installed mod whose bin/baton is this version.
func doctorEnv(t *testing.T) *harness {
	h := newHarness(t)
	bin := t.TempDir()
	write(t, filepath.Join(bin, "hc"), "#!/bin/sh\necho 'hc 0.1.23'\n", 0o755)
	h.env["PATH"] = bin
	h.env["HOME"] = t.TempDir()
	mod := filepath.Join(h.env["HOME"], ".config", "herdr-app", "mods", "maestro")
	write(t, filepath.Join(mod, "mod.json"), `{"name":"maestro","title":"Maestro"}`, 0o644)
	write(t, filepath.Join(mod, "main.js"), "// panel", 0o644)
	installedBaton(t, mod, "baton "+Version+" "+runtime.GOOS+"/"+runtime.GOARCH)
	return h
}

func installedBaton(t *testing.T, mod, says string) {
	write(t, filepath.Join(mod, "bin", "baton"), "#!/bin/sh\necho '"+says+"'\n", 0o755)
}

// healthy adds to the crew a courier, a member on another machine with a working baton, and both hooks.
func healthy(t *testing.T, h *harness, id string) {
	h.repo(false) // first: it sets ExecFunc to run locally
	h.core.AddTerminal("t50", map[string]string{crew.LabelCrew: id, crew.LabelKind: "courier"})
	st := &crew.Store{Core: h.core, Now: time.Now}
	h.core.AddTerminal("lap/t9", nil)
	if _, err := st.Add(context.Background(), id, crew.Member{Name: "tester", Agent: "codex", Mode: crew.Worktree, Terminal: "lap/t9", On: "lap", Cwd: "/w"}); err != nil {
		t.Fatal(err)
	}
	h.core.ExecFunc = func(_ context.Context, spec hc.ExecSpec) (hc.ExecResult, error) {
		if spec.On == "lap" && strings.Join(spec.Argv, " ") == "baton version" {
			return hc.ExecResult{Stdout: []byte("baton " + Version + " linux/arm64\n")}, nil
		}
		return hc.ExecResult{Code: 127, Stderr: []byte("not found")}, nil
	}
	hooks := filepath.Join(h.dir, ".git", "hooks")
	for _, n := range []string{"pre-commit", "pre-push"} {
		write(t, filepath.Join(hooks, n), "#!/bin/sh\n"+hookMarker+"\n", 0o755)
	}
}

// doctor runs baton doctor --json and returns its checks by name, in order, and the exit code.
func doctor(t *testing.T, h *harness, env ...func(*Env)) ([]check, map[string]check, int) {
	t.Helper()
	var out, errb bytes.Buffer
	e := h.with(&out, &errb)
	for _, f := range env {
		f(&e)
	}
	code := Run(context.Background(), e, []string{"doctor", "--json"})
	var res struct{ Checks []check }
	if err := json.Unmarshal(out.Bytes(), &res); err != nil {
		t.Fatalf("doctor --json printed %q (%v); stderr %q", out.String(), err, errb.String())
	}
	by := map[string]check{}
	for _, c := range res.Checks {
		by[c.Name] = c
	}
	return res.Checks, by, code
}

func TestDoctorHealthy(t *testing.T) {
	h := doctorEnv(t)
	healthy(t, h, h.crew())
	checks, by, code := doctor(t, h)
	var names []string
	for _, c := range checks {
		names = append(names, c.Name)
		if c.State != checkOK || c.Fix != "" {
			t.Errorf("%s: %s %q, fix %q", c.Name, c.State, c.Detail, c.Fix)
		}
	}
	want := "hc,core,mod baton,mod,crew,courier,member engineer,member pm,member tester,remote lap,hook pre-commit,hook pre-push"
	if strings.Join(names, ",") != want {
		t.Fatalf("checks %s\nwant   %s", strings.Join(names, ","), want)
	}
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(by["hc"].Detail, "hc 0.1.23 at ") || !strings.Contains(by["courier"].Detail, "t50") {
		t.Errorf("details: %+v %+v", by["hc"], by["courier"])
	}

	// The text form has one line per check.
	out := h.ok("doctor")
	if lines := strings.Split(strings.TrimSpace(out), "\n"); len(lines) != len(checks) || !strings.HasPrefix(lines[0], "ok") {
		t.Fatalf("doctor printed\n%s", out)
	}
}

func TestDoctorFailures(t *testing.T) {
	h := doctorEnv(t)
	id := h.crew()
	healthy(t, h, id)
	h.env["PATH"] = t.TempDir() // no hc
	h.core.Kill(context.Background(), "t50")
	h.core.Kill(context.Background(), "t2")
	os.Remove(filepath.Join(h.dir, ".git", "hooks", "pre-push"))
	h.core.ExecFunc = func(_ context.Context, spec hc.ExecSpec) (hc.ExecResult, error) {
		if strings.Join(spec.Argv, " ") == "sh -c .local/bin/baton version" {
			return hc.ExecResult{Stdout: []byte("baton v1 linux/arm64\n")}, nil
		}
		return hc.ExecResult{Code: 127, Stderr: []byte("baton: not found")}, nil
	}
	_, by, code := doctor(t, h)
	if code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	for name, want := range map[string]check{
		"hc":              {State: checkFail, Fix: "install herdr-core and put hc on PATH, or set BATON_HC"},
		"courier":         {State: checkFail, Fix: h.runner().courierCommand(id)},
		"member engineer": {State: checkFail, Fix: "start engineer's agent, then baton remove engineer and baton add engineer --agent codex --terminal T"},
		"member tester":   {State: checkOK},
		"remote lap":      {State: checkFail, Fix: "add ~/.local/bin to the PATH of herdr-core on lap, then hc server restart there"},
		"hook pre-commit": {State: checkOK},
		"hook pre-push":   {State: checkWarn, Fix: "baton hook install"},
	} {
		got := by[name]
		if got.State != want.State || got.Fix != want.Fix {
			t.Errorf("%s: %s %q, fix %q; want %s, fix %q", name, got.State, got.Detail, got.Fix, want.State, want.Fix)
		}
	}
	if !strings.Contains(by["member engineer"].Detail, "t2 is finished") {
		t.Errorf("member engineer: %q", by["member engineer"].Detail)
	}

	// Without ~/.local/bin/baton either, the fix is to install it.
	h.core.ExecFunc = func(context.Context, hc.ExecSpec) (hc.ExecResult, error) {
		return hc.ExecResult{Code: 127, Stderr: []byte("not found")}, nil
	}
	if _, by, _ := doctor(t, h); by["remote lap"].Fix != "baton install-remote lap" {
		t.Errorf("remote lap: %+v", by["remote lap"])
	}
	h.core.ExecFunc = func(context.Context, hc.ExecSpec) (hc.ExecResult, error) {
		return hc.ExecResult{}, errors.New("machine lap is unknown")
	}
	if _, by, _ := doctor(t, h); by["remote lap"].Fix != "hc machine connect lap" {
		t.Errorf("remote lap: %+v", by["remote lap"])
	}
	h.core.ExecFunc = func(context.Context, hc.ExecSpec) (hc.ExecResult, error) {
		return hc.ExecResult{Stdout: []byte("baton v0.0.1 linux/arm64\n")}, nil
	}
	if _, by, _ := doctor(t, h); by["remote lap"].State != checkWarn {
		t.Errorf("remote lap with an older baton: %+v", by["remote lap"])
	}
}

// runner returns a runner on the harness core, for the commands doctor suggests.
func (h *harness) runner() *runner {
	return &runner{Env: h.with(&bytes.Buffer{}, &bytes.Buffer{}), ctx: context.Background(), core: h.core}
}

func TestDoctorWithoutCore(t *testing.T) {
	h := doctorEnv(t)
	checks, by, code := doctor(t, h, func(e *Env) {
		e.Dial = func(context.Context, string) (hc.Full, func(), error) {
			return nil, nil, errors.New("start hc connect: no such file")
		}
	})
	if code != 1 || by["core"].State != checkFail || by["core"].Fix != "hc server start" {
		t.Fatalf("exit %d, core %+v", code, by["core"])
	}
	if last := checks[len(checks)-1].Name; last != "mod" {
		t.Fatalf("crew checks ran without a core; last check %s", last)
	}

	h.env["MAESTRO_HUB"] = "hub"
	if _, by, _ := doctor(t, h, func(e *Env) {
		e.Dial = func(context.Context, string) (hc.Full, func(), error) { return nil, nil, errors.New("down") }
	}); by["core"].Fix != "hc machine connect hub" {
		t.Fatalf("core %+v", by["core"])
	}
}

// stuckCore never answers DocGet.
type stuckCore struct{ *hctest.Core }

func (stuckCore) DocGet(ctx context.Context, _ string) (hc.Doc, error) {
	<-ctx.Done()
	return hc.Doc{}, ctx.Err()
}

func TestDoctorCoreThatHangs(t *testing.T) {
	old := probeTimeout
	probeTimeout = 50 * time.Millisecond
	defer func() { probeTimeout = old }()
	h := doctorEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var out bytes.Buffer
	e := h.with(&out, &bytes.Buffer{})
	e.Dial = func(context.Context, string) (hc.Full, func(), error) { return stuckCore{h.core}, func() {}, nil }
	if code := Run(ctx, e, []string{"doctor", "--json"}); code != 1 || !strings.Contains(out.String(), "no answer within 50ms") {
		t.Fatalf("exit %d: %s", code, out.String())
	}
}

func TestDoctorMod(t *testing.T) {
	h := doctorEnv(t)
	mod := filepath.Join(h.env["HOME"], ".config", "herdr-app", "mods", "maestro")

	installedBaton(t, mod, "baton v0.0.1 "+runtime.GOOS+"/"+runtime.GOARCH)
	_, by, code := doctor(t, h)
	if by["mod baton"].State != checkWarn || by["mod baton"].Fix != "baton mod install" || code != 0 {
		t.Errorf("an older panel baton: %+v, exit %d", by["mod baton"], code)
	}
	if by["crew"].State != checkOK || by["crew"].Detail != "no crew is open" {
		t.Errorf("crew: %+v", by["crew"])
	}

	os.Remove(filepath.Join(mod, "bin", "baton"))
	if _, by, _ := doctor(t, h); by["mod baton"].State != checkFail {
		t.Errorf("a missing panel baton: %+v", by["mod baton"])
	}

	write(t, filepath.Join(mod, "mod.json"), `{"name":"other"}`, 0o644)
	if _, by, _ := doctor(t, h); by["mod"].State != checkFail || !strings.Contains(by["mod"].Fix, "away") {
		t.Errorf("another mod: %+v", by["mod"])
	}
	write(t, filepath.Join(mod, "mod.json"), `{"name":`, 0o644)
	if _, by, _ := doctor(t, h); by["mod"].State != checkFail || by["mod"].Detail != "mod.json is not valid JSON" {
		t.Errorf("broken mod.json: %+v", by["mod"])
	}
	write(t, filepath.Join(mod, "mod.json"), `{"name":"maestro"}`, 0o644)
	os.Remove(filepath.Join(mod, "main.js"))
	if _, by, _ := doctor(t, h); by["mod"].State != checkFail || by["mod"].Detail != "main.js is missing" {
		t.Errorf("no main.js: %+v", by["mod"])
	}

	os.RemoveAll(mod)
	checks, by, code := doctor(t, h)
	if _, ok := by["mod baton"]; ok {
		t.Error("compared versions without an installed mod")
	}
	if by["mod"].State != checkWarn || by["mod"].Fix != "baton mod install" || code != 0 {
		t.Errorf("no mod: %+v, exit %d (%d checks)", by["mod"], code, len(checks))
	}

	src := t.TempDir()
	if err := os.Symlink(src, mod); err != nil {
		t.Fatal(err)
	}
	os.RemoveAll(src)
	if _, by, _ := doctor(t, h); by["mod"].State != checkFail || by["mod"].Fix != "baton mod uninstall && baton mod install" {
		t.Errorf("dangling link: %+v", by["mod"])
	}
}

func TestDoctorHooksPath(t *testing.T) {
	h := doctorEnv(t)
	healthy(t, h, h.crew())
	h.git("config", "core.hooksPath", ".husky")
	write(t, filepath.Join(h.dir, ".husky", "pre-commit"), "npx lint-staged\n'/opt/maestro/bin/baton' lease check --staged || exit 1\n", 0o755)
	_, by, _ := doctor(t, h)
	if by["hook pre-commit"].State != checkOK {
		t.Errorf("pre-commit: %+v", by["hook pre-commit"])
	}
	if c := by["hook pre-push"]; c.State != checkWarn || !strings.Contains(c.Detail, "core.hooksPath") {
		t.Errorf("pre-push: %+v", c)
	}
}

func TestDoctorSkipsHooksWithoutSharedMembers(t *testing.T) {
	h := doctorEnv(t)
	h.ok("init", "--title", "Review", "--no-courier")
	h.core.AddTerminal("t3", nil)
	h.ok("add", "reviewer", "--agent", "claude", "--mode", "readonly", "--terminal", "t3")
	_, by, _ := doctor(t, h)
	if by["member reviewer"].State != checkOK {
		t.Errorf("member reviewer: %+v", by["member reviewer"])
	}
	if _, ok := by["hook pre-commit"]; ok {
		t.Errorf("checked hooks for a crew without shared members: %+v", by)
	}
}
