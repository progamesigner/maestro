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

	"github.com/progamesigner/maestro/internal/ensemble"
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

// healthy adds to the ensemble a courier, a worktree player, and the hooks that baton hook install writes.
func healthy(t *testing.T, h *harness, id string) {
	h.repo(false)
	h.core.AddTerminal("t50", map[string]string{ensemble.LabelEnsemble: id, ensemble.LabelKind: "courier"})
	st := &ensemble.Store{Core: h.core, Now: time.Now}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if err := st.Courier(ctx, h.core, id, "t50", time.Hour, func(ensemble.Delivery) { cancel() }); err != nil {
		t.Fatal(err)
	}
	h.core.AddTerminal("t9", nil)
	if _, err := st.Add(context.Background(), id, ensemble.Player{Name: "tester", Agent: "codex", Mode: ensemble.Worktree, Terminal: "t9", Cwd: "/w"}); err != nil {
		t.Fatal(err)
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
	healthy(t, h, h.ensemble())
	checks, by, code := doctor(t, h)
	var names []string
	for _, c := range checks {
		names = append(names, c.Name)
		if c.State != checkOK || c.Fix != "" {
			t.Errorf("%s: %s %q, fix %q", c.Name, c.State, c.Detail, c.Fix)
		}
	}
	want := "hc,core,mod baton,mod,ensemble,courier,player engineer,player pm,player tester,hook pre-commit,hook pre-push"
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

func TestDoctorChecksTheEnsembleFromTheEnvironment(t *testing.T) {
	h := doctorEnv(t)
	id := h.ensemble()
	healthy(t, h, id)
	h.env["MAESTRO_ENSEMBLE"] = id
	_, by, code := doctor(t, h)
	if c := by["ensemble"]; code != 0 || c.State != checkOK || !strings.Contains(c.Detail, id) {
		t.Fatalf("selected ensemble: %+v, exit %d", c, code)
	}
	h.env["MAESTRO_ENSEMBLE"] = "nosuch"
	_, by, _ = doctor(t, h)
	if c := by["ensemble"]; c.State != checkWarn || c.Fix != "baton doctor --ensemble ID" {
		t.Fatalf("missing ensemble: %+v", c)
	}
}

func TestDoctorFailures(t *testing.T) {
	h := doctorEnv(t)
	id := h.ensemble()
	healthy(t, h, id)
	h.env["PATH"] = t.TempDir() // no hc
	h.core.Kill(context.Background(), "t50")
	h.core.Kill(context.Background(), "t2")
	os.Remove(filepath.Join(h.dir, ".git", "hooks", "pre-push"))
	_, by, code := doctor(t, h)
	if code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	for name, want := range map[string]check{
		"hc":              {State: checkFail, Fix: "install herdr-core and put hc on PATH, or set BATON_HC"},
		"courier":         {State: checkFail, Fix: h.runner().courierCommand(id, "/opt/maestro/bin/baton")},
		"player engineer": {State: checkFail, Fix: "start engineer's agent, then baton remove engineer and baton add engineer --agent codex --terminal T"},
		"player tester":   {State: checkOK},
		"hook pre-commit": {State: checkOK},
		"hook pre-push":   {State: checkWarn, Fix: "baton hook install"},
	} {
		got := by[name]
		if got.State != want.State || got.Fix != want.Fix {
			t.Errorf("%s: %s %q, fix %q; want %s, fix %q", name, got.State, got.Detail, got.Fix, want.State, want.Fix)
		}
	}
	if !strings.Contains(by["player engineer"].Detail, "t2 is finished") {
		t.Errorf("player engineer: %q", by["player engineer"].Detail)
	}

}

// runner returns a runner on the harness core, for the commands doctor suggests.
func (h *harness) runner() *runner {
	return &runner{Env: h.with(&bytes.Buffer{}, &bytes.Buffer{}), ctx: context.Background(), core: h.core}
}

func TestDoctorWithoutCore(t *testing.T) {
	h := doctorEnv(t)
	checks, by, code := doctor(t, h, func(e *Env) {
		e.Dial = func(context.Context) (hc.Full, func(), error) {
			return nil, nil, errors.New("start hc connect: no such file")
		}
	})
	if code != 1 || by["core"].State != checkFail || by["core"].Fix != "hc server start" {
		t.Fatalf("exit %d, core %+v", code, by["core"])
	}
	if last := checks[len(checks)-1].Name; last != "mod" {
		t.Fatalf("ensemble checks ran without a core; last check %s", last)
	}
}

// hangingCore stands for a wedged hc connect: the calls chosen hang, and so does closing it, until the context
// it was dialed with ends (hc.Dial kills hc connect then).
type hangingCore struct {
	*hctest.Core
	dial            context.Context
	docs, get, list bool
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

// hangDoctor runs doctor --json on a hanging core and fails if it takes much longer than the probe timeout.
func hangDoctor(t *testing.T, h *harness, hang hangingCore) (map[string]check, int) {
	t.Helper()
	old := probeTimeout
	probeTimeout = 300 * time.Millisecond // long enough for healthy calls under -race
	defer func() { probeTimeout = old }()
	start := time.Now()
	_, by, code := doctor(t, h, func(e *Env) {
		e.Dial = func(ctx context.Context) (hc.Full, func(), error) {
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
}

func TestDoctorCallsThatHang(t *testing.T) {
	h := doctorEnv(t)
	id := h.ensemble()
	healthy(t, h, id)
	// The first terminal.get hangs: every later core call fails at once instead of waiting, and each says so.
	by, _ := hangDoctor(t, h, hangingCore{get: true})
	if c := by["player engineer"]; c.State != checkFail || !strings.Contains(c.Detail, "no answer within 300ms") || c.Fix != "hc server restart" {
		t.Errorf("player engineer: %+v", c)
	}
	for _, n := range []string{"player pm", "player tester"} {
		if c := by[n]; c.State != checkFail || !strings.Contains(c.Detail, "stopped answering") {
			t.Errorf("%s: %+v", n, c)
		}
	}
	// The failed player checks alone make the run fail.
	by, code := hangDoctor(t, h, hangingCore{get: true})
	if code != 1 || by["player pm"].Fix != "hc server restart" {
		t.Errorf("exit %d, player pm %+v", code, by["player pm"])
	}
	// The courier check fails the same way when terminal.list is the call that hangs.
	by, code = hangDoctor(t, h, hangingCore{list: true})
	if c := by["courier"]; code != 1 || c.State != checkFail || c.Fix != "hc server restart" {
		t.Errorf("exit %d, courier %+v", code, c)
	}
}

func TestDoctorHooksInThePlayersCheckout(t *testing.T) {
	h := doctorEnv(t)
	id := h.ensemble()
	h.repo(false)
	h.ok("hook", "install") // in the folder doctor runs from, which is not the players' checkout
	other := t.TempDir()
	h.git("init", "-q", other)
	st := &ensemble.Store{Core: h.core, Now: time.Now}
	h.core.AddTerminal("t5", map[string]string{ensemble.LabelEnsemble: id})
	st.Add(context.Background(), id, ensemble.Player{Name: "dev", Agent: "pi", Terminal: "t5", Cwd: other})
	st.Add(context.Background(), id, ensemble.Player{Name: "dev2", Agent: "pi", Terminal: "t6", Cwd: filepath.Join(other, ".")})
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
}

func TestDoctorPlayerNits(t *testing.T) {
	h := doctorEnv(t)
	id := h.ensemble()
	st := &ensemble.Store{Core: h.core, Now: time.Now}
	st.Add(context.Background(), id, ensemble.Player{Name: "anon", Terminal: "t9"})
	_, by, _ := doctor(t, h)
	if c := by["player anon"]; c.State != checkFail || strings.Contains(c.Fix, "--agent") {
		t.Errorf("player anon: %+v", c)
	}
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
	healthy(t, h, h.ensemble())
	_, by, _ := doctor(t, h)
	if c := by["mod baton"]; c.State != checkOK || !strings.Contains(c.Detail, "v1.4.0") {
		t.Errorf("mod baton: %+v", c)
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
	if by["ensemble"].State != checkOK || by["ensemble"].Detail != "no ensemble is open" {
		t.Errorf("ensemble: %+v", by["ensemble"])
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
	healthy(t, h, h.ensemble())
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

func TestDoctorSkipsHooksWithoutSharedPlayers(t *testing.T) {
	h := doctorEnv(t)
	h.ok("init", "--title", "Review", "--no-courier")
	h.core.AddTerminal("t3", nil)
	h.ok("add", "reviewer", "--agent", "claude", "--mode", "readonly", "--terminal", "t3")
	_, by, _ := doctor(t, h)
	if by["player reviewer"].State != checkOK {
		t.Errorf("player reviewer: %+v", by["player reviewer"])
	}
	if _, ok := by["hook pre-commit"]; ok {
		t.Errorf("checked hooks for an ensemble without shared players: %+v", by)
	}
}

func TestMissingActivityTracker(t *testing.T) {
	h := doctorEnv(t)
	id := h.ensemble()
	for _, live := range []bool{false, true} {
		if live {
			h.core.AddTerminal("t50", map[string]string{ensemble.LabelEnsemble: id, ensemble.LabelKind: "courier"})
		}
		want := h.runner().courierCommand(id, "/opt/maestro/bin/baton")
		if live {
			want = "hc kill t50 && " + want
		}
		out := h.ok("status")
		_, by, _ := doctor(t, h)
		c := by["courier"]
		if !strings.Contains(out, want) || c.Fix != want || live && c.State != checkWarn {
			t.Errorf("status %q doctor %+v", out, c)
		}
		if !live && strings.Contains(strings.ToLower(out+c.Detail), "restart") {
			t.Error("asked to restart a missing courier")
		}
	}
}

func TestRemoveWarnsWhenActivityCleanupFails(t *testing.T) {
	h := doctorEnv(t)
	id := h.ensemble()
	healthy(t, h, id)
	h.core.FailSet = func(name string) error {
		if strings.HasSuffix(name, "-activity") {
			return errors.New("cleanup unavailable")
		}
		return nil
	}
	out, warning, code := h.run("remove", "engineer")
	if code != 0 || !strings.Contains(out, "Removed engineer") || !strings.Contains(warning, "cleanup unavailable") {
		t.Fatalf("%d %q %q", code, out, warning)
	}
}

func TestPrintedCommandsUseConfiguredHC(t *testing.T) {
	h := doctorEnv(t)
	id := h.ensemble()
	h.env["BATON_HC"] = "/opt/Dev team's tools/hc"
	const bin = `'/opt/Dev team'\''s tools/hc'`
	run := bin + " run --bg --outlive-parent --name maestro-" + id + "-courier --label maestro.ensemble=" + id + " --label maestro.kind=courier -- env BATON_HC=" + bin + " '/opt/maestro/bin/baton' courier --ensemble " + id
	for _, live := range []bool{false, true} {
		want := run
		if live {
			h.core.AddTerminal("t50", map[string]string{ensemble.LabelEnsemble: id, ensemble.LabelKind: "courier"})
			want = bin + " kill t50 && " + run
		}
		_, checks, _ := doctor(t, h)
		if checks["courier"].Fix != want {
			t.Errorf("doctor: %s", checks["courier"].Fix)
		}
		if out := h.ok("status"); !strings.Contains(out, want) {
			t.Errorf("status: %s", out)
		}
	}
	if out := h.ok("remove", "engineer"); !strings.Contains(out, bin+" kill t2") {
		t.Errorf("remove: %s", out)
	}
	if out := h.ok("close"); !strings.Contains(out, bin+" kill t1") {
		t.Errorf("close: %s", out)
	}
	d := doctorRun{runner: h.runner()}
	if d.restartFix() != bin+" server restart" {
		t.Errorf("restart: %s", d.restartFix())
	}
}
