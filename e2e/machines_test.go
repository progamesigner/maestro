//go:build e2e

package e2e

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/progamesigner/maestro/internal/hc"
)

// Pair starts two isolated cores and adds b to a as machine "b", the closest this machine gets to two.
// b starts first, so a stops first: a's link to b runs with b's environment and must be gone before b's
// leak check.
func Pair(t *testing.T) (a, b *Core) {
	t.Helper()
	b = start(t, "b")
	a = start(t, "a")
	a.AddMachine("b", b)
	return a, b
}

// AddMachine adds core m to c as machine name. Instead of ssh, the link is a shell on this machine with
// m's HOME, XDG dirs and session, so `hc connect` there reaches m's core and nothing else.
func (c *Core) AddMachine(name string, m *Core) {
	c.t.Helper()
	via := append([]string{"env", "-i"}, quoted(m.isolated())...)
	via = append(via, "sh", "-c")
	c.Hc("machine", "add", "--json", "--name", name, "--session", m.Session, "--via", strings.Join(via, " "))
	var ls struct {
		Machines []struct {
			Name  string `json:"name"`
			State string `json:"state"`
		} `json:"machines"`
	}
	state := ""
	if !poll(func() bool {
		if json.Unmarshal([]byte(c.Hc("machine", "ls", "--json")), &ls) != nil {
			return false
		}
		for _, x := range ls.Machines {
			if x.Name == name {
				state = x.State
			}
		}
		return state == "connected"
	}) {
		c.t.Fatalf("machine %s is %q, want connected", name, state)
	}
}

// isolated is all a program needs to reach this core and nothing else: PATH and the core's own variables.
func (c *Core) isolated() []string { return append([]string{"PATH=" + os.Getenv("PATH")}, c.own...) }

func quoted(env []string) []string {
	out := make([]string, len(env))
	for i, kv := range env {
		out[i] = shellQuote(kv)
	}
	return out
}

// WithEnv returns a copy of the core whose calls also carry env, such as MAESTRO_MEMBER=x.
func (c *Core) WithEnv(env ...string) *Core {
	d := c.With(c.t)
	d.Env = append(append([]string{}, c.Env...), env...)
	return d
}

// Exec runs argv on machine through the core's machine.exec and fails the test unless it exits 0.
func (c *Core) Exec(machine string, argv ...string) string {
	c.t.Helper()
	raw, err := c.API("machine.exec", map[string]any{"on": machine, "argv": argv, "timeout": 20})
	if err != nil {
		c.t.Fatal(err)
	}
	var res struct {
		Code   *int   `json:"code"`
		Stdout string `json:"stdout"`
		Stderr string `json:"stderr"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		c.t.Fatal(err)
	}
	out, _ := base64.StdEncoding.DecodeString(res.Stdout)
	if res.Code == nil || *res.Code != 0 {
		stderr, _ := base64.StdEncoding.DecodeString(res.Stderr)
		c.t.Fatalf("%s on %s: exit %v: %s", strings.Join(argv, " "), machine, res.Code, stderr)
	}
	return string(out)
}

func TestMachineExecAndFileWrite(t *testing.T) {
	a, b := Pair(t)
	got := a.Exec("b", "sh", "-c", `printf '%s %s' "$HOME" "$HC_SESSION"`)
	if want := b.home + " " + b.Session; got != want {
		t.Fatalf("machine.exec on b ran in %q, want %q", got, want)
	}
	if _, err := a.API("file.write", map[string]any{
		"on": "b", "path": "notes/from-a.txt", "data": base64.StdEncoding.EncodeToString([]byte("hello from a\n")),
	}); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(b.home, "notes", "from-a.txt")); err != nil || string(data) != "hello from a\n" {
		t.Fatalf("file.write on b: got %q, %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(a.home, "notes")); !os.IsNotExist(err) {
		t.Fatalf("file.write on b also wrote in a's home: %v", err)
	}
	if got := a.Exec("b", "cat", "notes/from-a.txt"); got != "hello from a\n" {
		t.Fatalf("b reads back %q", got)
	}

	// A terminal a starts on b lives in b's core.
	var term struct {
		Address string `json:"address"`
	}
	if err := json.Unmarshal([]byte(a.Hc("run", "--bg", "--json", "--on", "b", "--name", "far", "sleep", "60")), &term); err != nil {
		t.Fatal(err)
	}
	local, ok := strings.CutPrefix(term.Address, "b/")
	if !ok {
		t.Fatalf("hc run --on b gave address %q", term.Address)
	}
	if got := b.Get(local); got.State != "live" || got.Name != "far" {
		t.Fatalf("b's core has %s as %+v", local, got.Terminal)
	}
}

func TestInstallRemote(t *testing.T) {
	a, b := Pair(t)
	dst := filepath.Join(b.home, ".local", "bin", "baton")
	out, err := a.Run(a.Dir, "", a.Baton, "install-remote", "b")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, "install-remote", out, "on b at ~/.local/bin/baton (baton ")
	if fi, err := os.Stat(dst); err != nil || fi.Mode().Perm()&0o100 == 0 {
		t.Fatalf("install-remote left %s as %v, %v", dst, fi, err)
	}
	if _, err := os.Stat(filepath.Join(a.home, ".local", "bin", "baton")); !os.IsNotExist(err) {
		t.Fatalf("install-remote also wrote a's home: %v", err)
	}
	mustContain(t, "the installed baton on b", a.Exec("b", ".local/bin/baton", "version"), "baton ")
	mustContain(t, "the installed baton run by b", b.Hc("exec", dst, "version"), "baton ")

	out, err = a.Run(a.Dir, "", a.Baton, "install-remote", "b")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, "a second install-remote", out, "Replaced baton ", "Installed ")
}

// pullCall is a call of Store.PullLoop, as opposed to its definition.
var pullCall = regexp.MustCompile(`\.PullLoop\(`)

// courierPulls reports whether any non-test code under internal/ calls PullLoop, which drains remote
// outboxes and keeps their mirrors; the w-wire branch adds the call to the courier.
func courierPulls(t *testing.T) bool {
	found := false
	err := filepath.WalkDir(filepath.Join("..", "internal"), func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return err
		}
		b, err := os.ReadFile(p)
		found = found || pullCall.Match(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// waitLong is poll for up to d, for steps that cross the machine link and the courier's outbox wait.
func waitLong(d time.Duration, ok func() bool) bool {
	for end := time.Now().Add(d); ; time.Sleep(pollEvery) {
		if ok() {
			return true
		}
		if time.Now().After(end) {
			return false
		}
	}
}

// TestRemoteMemberOutbox is a member on b with MAESTRO_OUTBOX=1: the hub on a mirrors the crew to b,
// delivers to the member at b/tN, and drains the member's outbox with the baton install-remote put on b.
func TestRemoteMemberOutbox(t *testing.T) {
	if !courierPulls(t) {
		t.Skip("the courier does not run PullLoop yet (branch w-wire), so nothing drains b's outbox or mirrors to b")
	}
	hub, lap := Pair(t)
	lap.agentsOnPath() // the spawn on b must find the stand-ins there, never a real agent
	if _, err := hub.Run(hub.Dir, "", hub.Baton, "install-remote", "b"); err != nil {
		t.Fatal(err)
	}
	installed := filepath.Join(lap.home, ".local", "bin", "baton")

	pm := hub.Agent("pm", "working")
	out := hub.Do(pm.Addr, "init", "--title", "Two machines", "--lead-self", "--name", "pm", "--agent", "claude")
	id := regexp.MustCompile(`Crew ([a-z0-9]{6})`).FindStringSubmatch(out)
	if id == nil {
		t.Fatalf("init said %q", out)
	}
	cour := courier(t, hub)

	// The stand-in on b reads its status from b's HOME, under its member name.
	qa := lap.control("qa")
	qa.write("working")
	out = hub.Do(pm.Addr, "add", "qa", "--agent", "codex", "--spawn", "--on", "b", "--mode", "readonly", "--cwd", lap.home)
	m := spawned.FindStringSubmatch(out)
	if m == nil || !strings.HasPrefix(m[1], "b/") {
		t.Fatalf("baton add --spawn --on b: %q", out)
	}
	remote := m[1]
	qa.Addr = strings.TrimPrefix(remote, "b/")
	// qa runs baton as its agent would: on b, against b's core, with the env the hub started it with.
	onLap := lap.WithEnv("MAESTRO_OUTBOX=1", "MAESTRO_MEMBER=qa", "MAESTRO_CREW="+id[1])

	// Its first baton call on b already finds the crew: spawn copied it there.
	st, err := onLap.Try(qa.Addr, "status")
	if err != nil {
		t.Fatalf("baton status on b right after the spawn: %v", err)
	}
	mustContain(t, "status on b", st, "Two machines", "qa")
	qa.Started("codex", "working")
	var started struct{ Argv []string }
	if err := json.Unmarshal([]byte(hub.Hc("get", "--json", remote)), &started); err != nil || len(started.Argv) == 0 {
		t.Fatalf("hc get %s: %v", remote, err)
	}
	mustContain(t, "qa's brief", started.Argv[len(started.Argv)-1], "On this machine baton is "+installed)
	hub.WaitStatus(remote, "working") // the hub sees the remote terminal's status by its full address

	// Hub to b: queued while qa works, typed in by the courier once qa is idle.
	mustContain(t, "cue", hub.Do(pm.Addr, "cue", "@qa please test the cart"), "Waiting: qa (working).")
	flipped := time.Now()
	qa.Set("idle")
	want := "> [maestro #1 from pm] @qa please test the cart"
	if !waitLong(40*time.Second, func() bool { return strings.Contains(lap.Screen(qa.Addr), want) }) {
		t.Fatalf("qa never got #1; courier:\n%s", hub.Screen(cour))
	}
	t.Logf("hub to b: delivered %.1fs after qa turned idle", time.Since(flipped).Seconds())

	// b to hub: qa's cue goes to its outbox on b; the courier collects it with the installed baton.
	pm.Set("idle")
	mustContain(t, "cue on b", onLap.Do(qa.Addr, "cue", "@pm the cart passes"), "Queued #1 for the hub.")
	queued := time.Now()
	want = "> [maestro #2 from qa] @pm the cart passes"
	if !waitLong(40*time.Second, func() bool { return strings.Contains(hub.Screen(pm.Addr), want) }) {
		t.Fatalf("pm never got qa's post; courier:\n%s", hub.Screen(cour))
	}
	t.Logf("b to hub: delivered %.1fs after qa queued it", time.Since(queued).Seconds())
	mustContain(t, "courier", hub.Screen(cour), "collecting qa's outbox on b with "+installed)

	// b's mirror follows the hub: qa reads both posts there.
	var got string
	if !waitLong(10*time.Second, func() bool { got, _ = onLap.Try(qa.Addr, "read"); return strings.Contains(got, "#2 from qa") }) {
		t.Fatalf("b's mirror lacks #2:\n%s", got)
	}
	mustContain(t, "read on b", got, "#1 from pm", "please test the cart")
}

// TestRemoteTerminalThroughTheHub checks what the fake assumes for remote members (hctest's On): the hub
// answers terminal.get and terminal.send --if for machine/tN, and a label watch on the hub hears that
// terminal's status events.
func TestRemoteTerminalThroughTheHub(t *testing.T) {
	hub, lap := Pair(t) // lap is machine "b" on the hub
	dev := lap.Agent("dev", "idle")
	addr := "b/" + dev.Addr
	var got hc.Terminal
	var err error
	if !poll(func() bool {
		var raw json.RawMessage
		if raw, err = hub.API("terminal.get", map[string]any{"terminal": addr}); err == nil {
			err = json.Unmarshal(raw, &got)
		}
		return err == nil && got.Status != nil
	}) {
		t.Fatalf("terminal.get %s on the hub: %+v, %v", addr, got, err)
	}
	if got.Status.State != "idle" {
		t.Fatalf("%s is %q on the hub, want idle", addr, got.Status.State)
	}
	if _, err := hub.API("terminal.label", map[string]any{"terminal": addr, "labels": map[string]string{"maestro.crew": "e2e"}}); err != nil {
		t.Fatalf("label %s from the hub: %v", addr, err)
	}

	// The courier's own subscriber, pointed at the hub.
	for _, kv := range hub.Env {
		if k, v, _ := strings.Cut(kv, "="); k == "HOME" || strings.HasPrefix(k, "XDG_") || k == "HC_SESSION" {
			t.Setenv(k, v)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	lines, err := hc.Subscriber{}.Subscribe(ctx, hc.Watch{Labels: map[string]string{"maestro.crew": "e2e"}})
	if err != nil {
		t.Fatal(err)
	}
	waitEvent := func(what string, ok func(hc.Event) bool) {
		t.Helper()
		timeout := time.After(deadline)
		for {
			select {
			case e, open := <-lines:
				if !open {
					t.Fatalf("hc events ended before %s", what)
				}
				if ok(e) {
					return
				}
			case <-timeout:
				t.Fatalf("the hub's label watch never saw %s", what)
			}
		}
	}
	waitEvent("subscribed", func(e hc.Event) bool { return e.Type == "subscribed" })

	if _, err := hub.API("terminal.send", map[string]any{"terminal": addr, "text": "from the hub", "if": "idle"}); err != nil {
		t.Fatalf("send --if idle %s from the hub: %v", addr, err)
	}
	lap.WaitScreen(dev.Addr, "from the hub")

	dev.Set("working")
	waitEvent("a status event for "+addr, func(e hc.Event) bool { return e.Type == "status" && e.Terminal == addr })
	var he *hc.Error
	if _, err := hub.API("terminal.send", map[string]any{"terminal": addr, "text": "x", "if": "idle"}); !errors.As(err, &he) || he.Kind != "status_mismatch" {
		t.Errorf("send --if idle to working %s from the hub: %v, want status_mismatch", addr, err)
	}
}
