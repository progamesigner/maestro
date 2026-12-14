package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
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
	installedBaton(t, mod, "baton "+buildVersion()+" "+runtime.GOOS+"/"+runtime.GOARCH)
	return h
}

func installedBaton(t *testing.T, mod, says string) {
	write(t, filepath.Join(mod, "bin", "baton"), "#!/bin/sh\necho '"+says+"'\n", 0o755)
}

// healthy adds to the crew a courier, a member on another machine with a working baton, and the hooks
// that baton hook install writes.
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
			return hc.ExecResult{Stdout: []byte("baton " + buildVersion() + " linux/arm64\n")}, nil
		}
		return hc.ExecResult{Code: 127, Stderr: []byte("not found")}, nil
	}
	h.ok("hook", "install")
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
		"courier":         {State: checkFail, Fix: h.runner().courierCommand(id, "/opt/maestro/bin/baton")},
		"member engineer": {State: checkFail, Fix: "start engineer's agent, then baton remove engineer and baton add engineer --agent codex --terminal T"},
		"member tester":   {State: checkOK},
		"remote lap":      {State: checkFail, Fix: "on lap: add ~/.local/bin to PATH in the login profile, then run hc server restart --fresh in a login shell outside Herdr"},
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
	for err, fix := range map[error]string{
		errors.New("machine lap is unknown"):                        "hc machine add lap",
		errors.New("unknown method machine.exec"):                   "hc machine ls",
		&hc.Error{Message: "no such machine", Kind: "not_found"}:    "hc machine add lap",
		&hc.Error{Message: "lap: needs_login", Kind: "unavailable"}: "hc machine login lap",
		&hc.Error{Message: "connection reset", Kind: "unavailable"}: "hc machine ls",
	} {
		h.core.ExecFunc = func(context.Context, hc.ExecSpec) (hc.ExecResult, error) { return hc.ExecResult{}, err }
		if _, by, _ := doctor(t, h); by["remote lap"].Fix != fix {
			t.Errorf("%v: remote lap: %+v, want fix %q", err, by["remote lap"], fix)
		}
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

	// hc connect is local even with a hub, so a failed dial still means this machine's core.
	h.env["MAESTRO_HUB"] = "hub"
	if _, by, _ := doctor(t, h, func(e *Env) {
		e.Dial = func(context.Context, string) (hc.Full, func(), error) { return nil, nil, errors.New("down") }
	}); by["core"].Fix != "hc server start" {
		t.Fatalf("core %+v", by["core"])
	}
	// A hub that the core cannot reach gets the machine fix.
	if _, by, _ := doctor(t, h, func(e *Env) {
		e.Dial = func(context.Context, string) (hc.Full, func(), error) {
			return failingDocs{h.core, &hc.Error{Message: "hub: needs_login"}}, func() {}, nil
		}
	}); by["core"].Fix != "hc machine login hub" {
		t.Fatalf("core %+v", by["core"])
	}
}

// failingDocs answers every DocGet with err.
type failingDocs struct {
	*hctest.Core
	err error
}

func (f failingDocs) DocGet(context.Context, string) (hc.Doc, error) { return hc.Doc{}, f.err }

// hangingCore stands for a wedged hc connect: the calls chosen hang, and so does closing it, until the context
// it was dialed with ends (hc.Dial kills hc connect then).
type hangingCore struct {
	*hctest.Core
	dial                   context.Context
	docs, get, execs, list bool
}

func (c hangingCore) List(ctx context.Context, labels map[string]string) ([]hc.Terminal, error) {
	if c.list {
		<-c.dial.Done()
		return nil, c.dial.Err()
	}
	return c.Core.List(ctx, labels)
}

func (c hangingCore) DocGet(ctx context.Context, name string) (hc.Doc, error) {
	if c.docs {
		<-c.dial.Done()
		return hc.Doc{}, c.dial.Err()
	}
	return c.Core.DocGet(ctx, name)
}

func (c hangingCore) Get(ctx context.Context, t string) (hc.Terminal, error) {
	if c.get {
		<-c.dial.Done()
		return hc.Terminal{}, c.dial.Err()
	}
	return c.Core.Get(ctx, t)
}

func (c hangingCore) Exec(ctx context.Context, s hc.ExecSpec) (hc.ExecResult, error) {
	if c.execs {
		<-c.dial.Done()
		return hc.ExecResult{}, c.dial.Err()
	}
	return c.Core.Exec(ctx, s)
}

// hangDoctor runs doctor --json on a hanging core and fails if it takes much longer than the probe timeout.
func hangDoctor(t *testing.T, h *harness, hang hangingCore) (map[string]check, int) {
	t.Helper()
	old := probeTimeout
	probeTimeout = 300 * time.Millisecond // long enough for healthy calls under -race
	defer func() { probeTimeout = old }()
	start := time.Now()
	_, by, code := doctor(t, h, func(e *Env) {
		e.Dial = func(ctx context.Context, _ string) (hc.Full, func(), error) {
			c := hang
			c.Core, c.dial = h.core, ctx
			return c, func() { <-ctx.Done() }, nil
		}
	})
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("doctor took %s", d)
	}
	return by, code
}

func TestDoctorCoreThatHangs(t *testing.T) {
	h := doctorEnv(t)
	by, _ := hangDoctor(t, h, hangingCore{docs: true})
	if c := by["core"]; c.State != checkFail || !strings.Contains(c.Detail, "no answer within 300ms") || c.Fix != "hc server restart" {
		t.Fatalf("core %+v", c)
	}
	h.env["MAESTRO_HUB"] = "hub"
	if by, _ := hangDoctor(t, h, hangingCore{docs: true}); by["core"].Fix != "on hub: hc server restart" {
		t.Fatalf("core under a hub %+v", by["core"])
	}
}

func TestDoctorCallsThatHang(t *testing.T) {
	h := doctorEnv(t)
	id := h.crew()
	healthy(t, h, id)
	// The remote's exec hangs: that check fails, the run still ends, and the crew checks before it stand.
	by, _ := hangDoctor(t, h, hangingCore{execs: true})
	if c := by["remote lap"]; c.State != checkFail || !strings.Contains(c.Detail, "no answer within 300ms") || c.Fix != "hc machine ls" {
		t.Errorf("remote lap: %+v", c)
	}
	if by["member pm"].State != checkOK {
		t.Errorf("member pm: %+v", by["member pm"])
	}
	// The first terminal.get hangs: every later core call fails at once instead of waiting, and each says so.
	by, _ = hangDoctor(t, h, hangingCore{get: true})
	if c := by["member engineer"]; c.State != checkFail || !strings.Contains(c.Detail, "no answer within 300ms") || c.Fix != "hc server restart" {
		t.Errorf("member engineer: %+v", c)
	}
	for _, n := range []string{"member pm", "member tester", "remote lap"} {
		if c := by[n]; c.State != checkFail || !strings.Contains(c.Detail, "stopped answering") {
			t.Errorf("%s: %+v", n, c)
		}
	}
	// With every member local, the failed member checks alone make the run fail.
	st := &crew.Store{Core: h.core, Now: time.Now}
	if _, err := st.Remove(context.Background(), id, "tester"); err != nil {
		t.Fatal(err)
	}
	by, code := hangDoctor(t, h, hangingCore{get: true})
	if code != 1 || by["member pm"].Fix != "hc server restart" {
		t.Errorf("exit %d, member pm %+v", code, by["member pm"])
	}
	// The courier check fails the same way when terminal.list is the call that hangs.
	by, code = hangDoctor(t, h, hangingCore{list: true})
	if c := by["courier"]; code != 1 || c.State != checkFail || c.Fix != "hc server restart" {
		t.Errorf("exit %d, courier %+v", code, c)
	}
}

func TestDoctorUnderAHub(t *testing.T) {
	h := doctorEnv(t)
	id := h.crew()
	h.core.AddTerminal("hub/t1", map[string]string{crew.LabelCrew: id})
	h.core.AddTerminal("hub/t2", map[string]string{crew.LabelCrew: id})
	h.core.AddTerminal("lap/t9", nil)
	st := &crew.Store{Core: h.core, Now: time.Now}
	if _, err := st.Add(context.Background(), id, crew.Member{Name: "tester", Agent: "codex", Mode: crew.Worktree, Terminal: "lap/t9", On: "lap", Cwd: "/w"}); err != nil {
		t.Fatal(err)
	}
	h.core.ExecFunc = func(context.Context, hc.ExecSpec) (hc.ExecResult, error) {
		t.Error("doctor ran a command from this machine for the hub's members")
		return hc.ExecResult{}, errors.New("unknown machine lap")
	}
	h.env["MAESTRO_HUB"] = "hub"
	_, by, code := doctor(t, h)
	for _, n := range []string{"remote lap", "hooks"} {
		if c := by[n]; c.State != checkWarn || c.Fix != "on hub: baton doctor" {
			t.Errorf("%s: %+v", n, c)
		}
	}
	if c := by["courier"]; c.State != checkWarn || c.Fix != "on hub: baton doctor" {
		t.Errorf("courier: %+v", c)
	}
	if c := by["member engineer"]; c.State != checkOK || !strings.Contains(c.Detail, "hub/t2 is live") {
		t.Errorf("member engineer: %+v", c)
	}
	if code != 0 {
		t.Errorf("exit %d", code)
	}
}

func TestDoctorHooksInTheMembersCheckout(t *testing.T) {
	h := doctorEnv(t)
	id := h.crew()
	h.repo(false)
	h.ok("hook", "install") // in the folder doctor runs from, which is not the members' checkout
	other := t.TempDir()
	h.git("init", "-q", other)
	st := &crew.Store{Core: h.core, Now: time.Now}
	h.core.AddTerminal("t5", map[string]string{crew.LabelCrew: id})
	st.Add(context.Background(), id, crew.Member{Name: "dev", Agent: "pi", Terminal: "t5", Cwd: other})
	st.Add(context.Background(), id, crew.Member{Name: "dev2", Agent: "pi", Terminal: "t6", Cwd: filepath.Join(other, ".")})
	h.core.AddTerminal("t6", nil)
	checks, by, _ := doctor(t, h)
	c := by["hook pre-commit"]
	if c.State != checkWarn || !strings.Contains(c.Detail, other) || !strings.Contains(c.Fix, "cd '"+other+"' && baton hook install") {
		t.Errorf("hook pre-commit: %+v", c)
	}
	n := 0
	for _, c := range checks {
		if strings.HasPrefix(c.Name, "hook ") {
			n++
		}
	}
	if n != 2 {
		t.Errorf("%d hook checks, want 2 (one repository)", n)
	}

	// A shared member on another machine commits there.
	h.core.AddTerminal("box/t1", nil)
	st.Add(context.Background(), id, crew.Member{Name: "far", Agent: "pi", Terminal: "box/t1"})
	if _, by, _ := doctor(t, h); by["hooks box"].State != checkWarn || by["hooks box"].Fix != "" || !strings.Contains(by["hooks box"].Detail, "worktree") {
		t.Errorf("hooks box: %+v", by["hooks box"])
	}
}

func TestDoctorMemberNits(t *testing.T) {
	h := doctorEnv(t)
	id := h.crew()
	st := &crew.Store{Core: h.core, Now: time.Now}
	st.Add(context.Background(), id, crew.Member{Name: "anon", Terminal: "t9"})
	st.Add(context.Background(), id, crew.Member{Name: "far", Agent: "pi", Terminal: "box/t3", Cwd: "/w", On: "box"})
	h.core.ExecFunc = func(context.Context, hc.ExecSpec) (hc.ExecResult, error) {
		return hc.ExecResult{Stdout: []byte("baton " + buildVersion() + " linux/arm64\n")}, nil
	}
	_, by, _ := doctor(t, h, func(e *Env) {
		e.Dial = func(context.Context, string) (hc.Full, func(), error) { return unreachableBox{h.core}, func() {}, nil }
	})
	if c := by["member anon"]; c.State != checkFail || strings.Contains(c.Fix, "--agent") {
		t.Errorf("member anon: %+v", c)
	}
	if c := by["member far"]; c.State != checkWarn || c.Fix != "hc machine ls" || strings.Contains(c.Fix, "revive") {
		t.Errorf("member far: %+v", c)
	}
}

// unreachableBox fails terminal calls to box the way a machine that dropped off does.
type unreachableBox struct{ *hctest.Core }

func (u unreachableBox) Get(ctx context.Context, t string) (hc.Terminal, error) {
	if strings.HasPrefix(t, "box/") {
		return hc.Terminal{}, &hc.Error{Message: "box is not connected", Kind: "unavailable"}
	}
	return u.Core.Get(ctx, t)
}

func TestDoctorHCThatHangs(t *testing.T) {
	old := probeTimeout
	probeTimeout = 100 * time.Millisecond
	defer func() { probeTimeout = old }()
	h := doctorEnv(t)
	write(t, filepath.Join(h.env["PATH"], "hc"), "#!/bin/sh\nexec sleep 5\n", 0o755)
	_, by, _ := doctor(t, h)
	if c := by["hc"]; c.State != checkFail || !strings.Contains(c.Detail, "no answer within 100ms") || c.Fix != "reinstall herdr-core" {
		t.Errorf("hc: %+v", c)
	}
}

// A baton built without make's stamp, as by go install, compares by the module version it prints.
func TestDoctorUnstampedBatonMatchesByModuleVersion(t *testing.T) {
	oldV, oldRead := Version, readBuildInfo
	defer func() { Version, readBuildInfo = oldV, oldRead }()
	Version = "dev"
	readBuildInfo = func() (*debug.BuildInfo, bool) { return &debug.BuildInfo{Main: debug.Module{Version: "v1.4.0"}}, true }
	h := doctorEnv(t)
	healthy(t, h, h.crew())
	_, by, _ := doctor(t, h)
	for _, name := range []string{"mod baton", "remote lap"} {
		if c := by[name]; c.State != checkOK || !strings.Contains(c.Detail, "v1.4.0") {
			t.Errorf("%s: %+v", name, c)
		}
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
	ran := filepath.Join(t.TempDir(), "ran")
	write(t, filepath.Join(mod, "bin", "baton"), "#!/bin/sh\ntouch "+ran+"\n", 0o755)
	if _, by, _ := doctor(t, h); by["mod"].State != checkFail || !strings.Contains(by["mod"].Fix, "away") {
		t.Errorf("another mod: %+v", by["mod"])
	} else if _, ok := by["mod baton"]; ok || fileExists(ran) {
		t.Error("ran or compared another mod's bin/baton")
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
