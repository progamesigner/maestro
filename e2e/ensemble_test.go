//go:build e2e

package e2e

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/progamesigner/maestro/internal/hc"
	"github.com/progamesigner/maestro/internal/hctest"
)

// courier returns the address of the ensemble's live courier terminal.
func courier(t *testing.T, c *Core) string {
	t.Helper()
	var ts []hc.Terminal
	out := c.Hc("ls", "--json", "--label", "maestro.kind=courier")
	if err := json.Unmarshal([]byte(out), &ts); err != nil {
		var wrapped struct {
			Terminals []hc.Terminal `json:"terminals"`
		}
		if err := json.Unmarshal([]byte(out), &wrapped); err != nil {
			t.Fatalf("hc ls: %v in %q", err, out)
		}
		ts = wrapped.Terminals
	}
	if len(ts) != 1 {
		t.Fatalf("want one live courier, got %d: %s", len(ts), out)
	}
	return ts[0].Address
}

// statusOf returns the status column of a player's line in baton status.
func statusOf(t *testing.T, status, player string) string {
	t.Helper()
	return statusRow(t, status, player)["STATUS"]
}

// statusRow reads a player's line in baton status by the header's column offsets, since cells hold spaces.
func statusRow(t *testing.T, status, player string) map[string]string {
	t.Helper()
	var heads []string
	var starts []int
	for _, line := range strings.Split(status, "\n") {
		if f := strings.Fields(line); len(f) > 0 && f[0] == "NAME" {
			heads, starts = f, nil
			at := 0
			for _, h := range f {
				i := strings.Index(line[at:], h) + at
				starts = append(starts, i)
				at = i + len(h)
			}
			continue
		}
		if heads == nil || len(line) <= starts[0] || !strings.HasPrefix(line[starts[0]:], player+" ") {
			continue
		}
		row := map[string]string{}
		for i, h := range heads {
			end := len(line)
			if i+1 < len(starts) {
				end = min(starts[i+1], end)
			}
			if starts[i] < end {
				row[h] = strings.TrimSpace(line[starts[i]:end])
			}
		}
		return row
	}
	t.Fatalf("no line for %s in:\n%s", player, status)
	return nil
}

func TestCourierDeliversWhenPlayerTurnsIdle(t *testing.T) {
	c, pm, eng := ensemble(t)
	courier(t, c)
	eng.Set("working")
	mustContain(t, "cue", c.Do(pm.Addr, "cue", "@engineer after your turn"), "Queued until idle: engineer (working).")
	eng.Set("idle") // no baton call from here on: only the courier can deliver
	want := "> [maestro #1 from pm] @engineer after your turn"
	c.WaitScreen(eng.Addr, want)
	c.WaitStatus(eng.Addr, "idle") // the turn ended: a courier whose cursor did not move would send it again now
	c.Stays(eng.Addr, want, 1, time.Second)
}

func TestSpawnStartsEachAgent(t *testing.T) {
	c, pm, _ := ensemble(t)
	mustContain(t, "limit", c.Do("", "limit", "6"), "may hold 6 players") // pm, engineer and four more
	players := map[string]string{"writer": "claude", "coder": "codex", "tester": "agy", "designer": "pi"}
	for _, name := range slices.Sorted(maps.Keys(players)) {
		a := c.Spawn(pm.Addr, name, players[name], "idle", "--role", "helper", "--cwd", c.Dir, "--model", "m-"+name)
		got := c.Get(a.Addr)
		if got.Labels["maestro.player"] != name || got.Labels["maestro.ensemble"] == "" || got.Labels["maestro.role"] != "helper" {
			t.Errorf("%s labels %v", name, got.Labels)
		}
		if got.Cwd != c.Dir {
			t.Errorf("%s runs in %s, want %s", name, got.Cwd, c.Dir)
		}
		s := c.Screen(a.Addr)
		sandbox := map[string]string{ // what opens each agent's sandbox to baton
			"claude": `--settings {"sandbox":{"excludedCommands":["baton *"]}} `,
			"codex":  "--no-daemon -s workspace-write -c sandbox_workspace_write.network_access=true ",
		}[players[name]]
		args := "args: " + sandbox + "--model m-" + name + " "
		if players[name] == "agy" {
			args += "-i " // agy takes its first message only after -i
		}
		mustContain(t, name+"'s screen", s, `player "`+name+`"`, args+"You are "+name+", the helper", "E2E ensemble")
		if st := statusOf(t, c.Do(pm.Addr, "status"), name); st != "idle" {
			t.Errorf("%s status %s, want idle", name, st)
		}
	}
	c.Do(pm.Addr, "cue", "@tester run the suite")
	c.WaitScreen(c.Get("tester").Address, "> [maestro #1 from pm] @tester run the suite")
}

func TestKillAndRevive(t *testing.T) {
	c, pm, _ := ensemble(t)
	qa := c.Spawn(pm.Addr, "qa", "pi", "idle", "--cwd", c.Dir)
	old := qa.Addr
	mustContain(t, "kill", c.Do(pm.Addr, "kill", "qa"), "Ended qa ("+old+")", "baton revive qa")
	c.WaitState(old, "finished")
	if _, err := c.Try(pm.Addr, "kill", "qa"); err == nil || !strings.Contains(err.Error(), "qa is not running") {
		t.Errorf("killing a killed player: %v", err)
	}
	var snap struct {
		Players []struct{ Name, Status string } `json:"players"`
	}
	if err := json.Unmarshal([]byte(c.Do(pm.Addr, "snapshot", "--json")), &snap); err != nil {
		t.Fatal(err)
	}
	if st := playerStatus(t, snap.Players, "qa"); st != "gone" {
		t.Errorf("snapshot reports killed qa as %q, want gone", st)
	}
	if st := statusOf(t, c.Do(pm.Addr, "status"), "qa"); st != "gone" {
		t.Errorf("baton status reports killed qa as %q, want gone", st)
	}

	out := c.Do(pm.Addr, "revive", "qa")
	m := spawned.FindStringSubmatch(out)
	if m == nil || m[1] == old {
		t.Fatalf("revive: want a new terminal, got %q", out)
	}
	qa.Addr = m[1]
	qa.Started("pi", "idle")
	mustContain(t, "qa's screen", c.Screen(qa.Addr), "Your terminal was restarted")
	if _, err := c.Try(pm.Addr, "revive", "qa"); err == nil || !strings.Contains(err.Error(), "still running") {
		t.Errorf("reviving a running player: %v", err)
	}
	if st := statusOf(t, c.Do(pm.Addr, "status"), "qa"); st != "idle" {
		t.Errorf("revived qa is %s, want idle", st)
	}
}

func TestTaskAddToAndDone(t *testing.T) {
	c, pm, eng := ensemble(t)
	mustContain(t, "task add", c.Do(pm.Addr, "task", "add", "Fix the cart", "--to", "engineer"), "Task #1 added, claimed by engineer.")
	c.WaitScreen(eng.Addr, "task #1 is yours: Fix the cart.")
	mustContain(t, "task done", c.Do(eng.Addr, "task", "done", "1", "--note", "cart fixed"), "Task #1 is done.")
	pm.Set("idle") // the conductor was working; the courier brings it the note
	c.WaitScreen(pm.Addr, "cart fixed")
	var tasks []struct {
		ID           int
		Title, Owner string
		State, Note  string
	}
	if err := json.Unmarshal([]byte(c.Do(pm.Addr, "task", "list", "--json")), &tasks); err != nil {
		t.Fatal(err)
	}
	if len(tasks) != 1 || tasks[0].Owner != "engineer" || tasks[0].State != "done" || tasks[0].Note != "cart fixed" {
		t.Errorf("tasks %+v", tasks)
	}
}

// playerStatus returns a player's status from snapshot players, failing the test when it is missing.
func playerStatus(t *testing.T, players []struct{ Name, Status string }, name string) string {
	t.Helper()
	for _, m := range players {
		if m.Name == name {
			return m.Status
		}
	}
	t.Fatalf("snapshot has no player %s", name)
	return ""
}

// keys returns the sorted keys of a JSON object.
func keys(t *testing.T, raw json.RawMessage) []string {
	t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("%v in %s", err, raw)
	}
	return slices.Sorted(maps.Keys(m))
}

func TestSnapshotShapeAndNeedsYou(t *testing.T) {
	c, pm, eng := ensemble(t)
	eng.Set("blocked kind=permission msg=run npm test")
	out := c.Do("", "snapshot", "--json") // as you, outside herdr
	golden, err := os.ReadFile("../testdata/snapshot.json")
	if err != nil {
		t.Fatal(err)
	}
	type shape struct {
		Ensemble json.RawMessage   `json:"ensemble"`
		Players  []json.RawMessage `json:"players"`
		NeedsYou []json.RawMessage `json:"needs_you"`
	}
	var got, want shape
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(golden, &want); err != nil {
		t.Fatal(err)
	}
	if g, w := keys(t, []byte(out)), keys(t, golden); !slices.Equal(g, w) {
		t.Errorf("snapshot keys %v, want %v", g, w)
	}
	if g, w := keys(t, got.Ensemble), keys(t, want.Ensemble); !slices.Equal(g, w) {
		t.Errorf("ensemble keys %v, want %v", g, w)
	}
	for _, m := range got.Players {
		if g, w := keys(t, m), keys(t, want.Players[0]); !slices.Equal(g, w) {
			t.Errorf("player keys %v, want %v", g, w)
		}
	}
	var blocked []map[string]any
	for _, raw := range got.NeedsYou {
		var n map[string]any
		if err := json.Unmarshal(raw, &n); err != nil {
			t.Fatal(err)
		}
		if n["type"] == "blocked" {
			// since_ms is the real core's report time, so check only that it is set.
			if ms, ok := n["since_ms"].(float64); !ok || ms <= 0 {
				t.Errorf("blocked need since_ms = %v, want a positive time", n["since_ms"])
			}
			delete(n, "since_ms")
			blocked = append(blocked, n)
		}
	}
	wantNeed := map[string]any{"type": "blocked", "player": "engineer", "kind": "permission", "msg": "run npm test", "key": "blocked:engineer"}
	if len(blocked) != 1 || !maps.Equal(blocked[0], wantNeed) {
		t.Errorf("blocked needs %v, want [%v]; snapshot:\n%s", blocked, wantNeed, out)
	}
	var snap struct {
		Me      string `json:"me"`
		Players []struct {
			Name, Status, Kind, Msg, Terminal string
			Conductor                         bool
		} `json:"players"`
	}
	if err := json.Unmarshal([]byte(out), &snap); err != nil {
		t.Fatal(err)
	}
	if snap.Me != "you" {
		t.Errorf("me = %q, want you", snap.Me)
	}
	seen := map[string]bool{}
	for _, m := range snap.Players {
		seen[m.Name] = true
		switch m.Name {
		case "engineer":
			if m.Status != "blocked" || m.Kind != "permission" || m.Msg != "run npm test" || m.Terminal != eng.Addr {
				t.Errorf("engineer %+v", m)
			}
		case "pm":
			if m.Status != "working" || !m.Conductor || m.Terminal != pm.Addr {
				t.Errorf("pm %+v", m)
			}
		}
	}
	if !seen["engineer"] || !seen["pm"] {
		t.Errorf("snapshot players %v, want engineer and pm", seen)
	}
	mustContain(t, "snapshot", c.Do("", "snapshot"), "! engineer is waiting for you: permission run npm test")
}

func TestWaitChangedWakesOnStatusChange(t *testing.T) {
	c, pm, eng := ensemble(t)
	var snap struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal([]byte(c.Do(pm.Addr, "snapshot", "--json")), &snap); err != nil || snap.Token == "" {
		t.Fatalf("snapshot token: %v", err)
	}
	_, err := c.Try(pm.Addr, "wait", "--changed", snap.Token, "--timeout", "1s")
	var ee *exec.ExitError
	if !errors.As(err, &ee) || ee.ExitCode() != 3 {
		t.Fatalf("wait with nothing changing: %v, want exit 3", err)
	}
	w := c.Go(pm.Addr, "wait", "--changed", snap.Token, "--timeout", "20s")
	eng.Set("working")
	out, err := w.Wait()
	if err != nil {
		t.Fatal(err)
	}
	if tok := strings.TrimSpace(out); tok == "" || tok == snap.Token {
		t.Errorf("wait --changed printed %q, want a token other than %s", tok, snap.Token)
	}
}

func TestCloseCleanupStopsOnlyCourier(t *testing.T) {
	c, pm, eng := ensemble(t)
	cr := courier(t, c)
	out := c.Do(pm.Addr, "close", "--cleanup")
	mustContain(t, "close", out, "is closed.", "Stopped courier "+cr+".", "Left running: engineer ("+eng.Addr+"), pm ("+pm.Addr+")")
	c.WaitState(cr, "finished")
	for _, a := range []*Agent{pm, eng} {
		if st := c.Get(a.Addr).State; st != "live" {
			t.Errorf("%s is %s after close --cleanup, want live", a.Name, st)
		}
	}
}

// TestCoreMatchesFake makes the same calls on the real core and on the fake in internal/hctest and
// compares the answers: each error kind baton or the fake relies on.
func TestCoreMatchesFake(t *testing.T) {
	c := Start(t)
	a := c.Agent("a", "working")
	b := c.Agent("b", "blocked")
	var plain struct {
		Address string `json:"address"`
	}
	if err := json.Unmarshal([]byte(c.Hc("run", "--bg", "--json", "sleep", "300")), &plain); err != nil || plain.Address == "" {
		t.Fatalf("hc run sleep: %v", err)
	}
	ctx := t.Context()
	f := hctest.New()
	f.SetStatus("a", "working")
	f.SetStatus("b", "blocked")
	f.AddTerminal("plain", nil)
	f.Run(ctx, hc.RunSpec{Name: "a"})
	kind := func(err error) string {
		var he *hc.Error
		if errors.As(err, &he) {
			return he.Kind
		}
		if err != nil {
			return "not an hc error: " + err.Error()
		}
		return ""
	}
	call := func(method string, params map[string]any) error {
		_, err := c.API(method, params)
		return err
	}
	long := strings.Repeat("n", 33)
	for _, k := range []struct {
		name       string
		real, fake func() error
	}{
		{"terminal.get of an unknown terminal",
			func() error { return call("terminal.get", map[string]any{"terminal": "t999"}) },
			func() error { _, err := f.Get(ctx, "t999"); return err }},
		{"terminal.get on an unknown machine",
			func() error { return call("terminal.get", map[string]any{"terminal": "nosuch/t1"}) },
			func() error { _, err := f.Get(ctx, "nosuch/t1"); return err }},
		{"send --if idle to a working agent",
			func() error {
				return call("terminal.send", map[string]any{"terminal": a.Addr, "text": "x", "if": "idle"})
			},
			func() error { return f.Send(ctx, "a", "x", "idle") }},
		{"send --if done",
			func() error {
				return call("terminal.send", map[string]any{"terminal": a.Addr, "text": "x", "if": "done"})
			},
			func() error { return f.Send(ctx, "a", "x", "done") }},
		{"send with no condition to a blocked agent",
			func() error { return call("terminal.send", map[string]any{"terminal": b.Addr, "text": "x"}) },
			func() error { return f.Send(ctx, "b", "x", "") }},
		{"run with a live terminal's name",
			func() error { return call("terminal.run", map[string]any{"argv": []string{"true"}, "name": "a"}) },
			func() error { _, err := f.Run(ctx, hc.RunSpec{Argv: []string{"true"}, Name: "a"}); return err }},
		{"doc.set with a 33-character name",
			func() error { return call("doc.set", map[string]any{"name": long, "value": 1, "version": 0}) },
			func() error { _, err := f.DocSet(ctx, long, 1, 0); return err }},
		{"doc.set of more than 1 MiB",
			func() error {
				return call("doc.set", map[string]any{"name": "maestro-e2e-big", "value": strings.Repeat("x", 1<<20), "version": 0})
			},
			func() error { _, err := f.DocSet(ctx, "maestro-e2e-big", strings.Repeat("x", 1<<20), 0); return err }},
		{"a stale doc.set",
			func() error {
				call("doc.set", map[string]any{"name": "maestro-e2e-doc", "value": 1, "version": 0})
				return call("doc.set", map[string]any{"name": "maestro-e2e-doc", "value": 2, "version": 0})
			},
			func() error {
				f.DocSet(ctx, "maestro-e2e-doc", 1, 0)
				_, err := f.DocSet(ctx, "maestro-e2e-doc", 2, 0)
				return err
			}},
	} {
		if r, fk := kind(k.real()), kind(k.fake()); r != fk || r == "" {
			t.Errorf("%s: the core answers kind %q, the fake %q", k.name, r, fk)
		}
	}

	t.Run("exec past its timeout", func(t *testing.T) {
		c := c.With(t)
		// The call outlasts the API helper's one-shot hc connect, so use baton's client.
		for _, kv := range c.Env {
			if k, v, _ := strings.Cut(kv, "="); k == "HOME" || strings.HasPrefix(k, "XDG_") || k == "HC_SESSION" {
				t.Setenv(k, v)
			}
		}
		cl, err := hc.Dial(ctx, "hc")
		if err != nil {
			t.Fatal(err)
		}
		defer cl.Close()
		spec := hc.ExecSpec{Argv: []string{"sleep", "5"}, Timeout: 0.3}
		res, err := cl.Exec(ctx, spec)
		fr, ferr := hctest.LocalExec(ctx, spec)
		if err != nil || ferr != nil || res.TimedOut != fr.TimedOut || res.Code != fr.Code || !res.TimedOut {
			t.Errorf("exec past its timeout: the core answers %+v, %v, the fake %+v, %v", res, err, fr, ferr)
		}
		spec = hc.ExecSpec{Argv: []string{"true"}, Timeout: 601}
		_, err = cl.Exec(ctx, spec)
		r := kind(err)
		_, ferr = hctest.LocalExec(ctx, spec)
		if fk := kind(ferr); r != fk || r == "" {
			t.Errorf("exec with a 601 s timeout: the core answers kind %q, the fake %q", r, fk)
		}
	})
	t.Run("a missing document is version 0", func(t *testing.T) {
		c := c.With(t)
		raw, err := c.API("doc.get", map[string]any{"name": "maestro-e2e-missing"})
		var d struct {
			Value   json.RawMessage `json:"value"`
			Version uint64          `json:"version"`
		}
		if err != nil || json.Unmarshal(raw, &d) != nil || d.Version != 0 || (len(d.Value) > 0 && string(d.Value) != "null") {
			t.Errorf("doc.get missing: %s, %v", raw, err)
		}
	})
	t.Run("an empty label value removes the label", func(t *testing.T) {
		c := c.With(t)
		for _, v := range []string{"v", ""} {
			if _, err := c.API("terminal.label", map[string]any{"terminal": a.Addr, "labels": map[string]string{"k": v}}); err != nil {
				t.Fatal(err)
			}
		}
		if l, ok := c.Get(a.Addr).Labels["k"]; ok {
			t.Errorf("label k is still %q after setting it to empty", l)
		}
	})
	t.Run("a terminal that never reported has no status", func(t *testing.T) {
		c := c.With(t)
		if got := c.Get(plain.Address); got.State != "live" || got.Status != nil {
			t.Errorf("terminal.get %s: state %s, status %+v; want live with no status", plain.Address, got.State, got.Status)
		}
		if s, err := f.Status(ctx, "plain"); s != "" || err != nil {
			t.Errorf("the fake's status for a terminal that never reported: %q, %v", s, err)
		}
	})
	t.Run("kill is finished when it returns", func(t *testing.T) {
		c := c.With(t)
		if _, err := c.API("terminal.kill", map[string]any{"terminal": a.Addr}); err != nil {
			t.Fatal(err)
		}
		got := c.Get(a.Addr) // no wait: baton revive runs straight after baton kill
		if got.State != "finished" || got.Status != nil {
			t.Errorf("terminal.get right after kill: state %s, status %+v; want finished with no status", got.State, got.Status)
		}
		f.Kill(ctx, "a")
		r := kind(call("terminal.send", map[string]any{"terminal": a.Addr, "text": "x", "if": "idle"}))
		if fk := kind(f.Send(ctx, "a", "x", "idle")); r != fk || r != "finished" {
			t.Errorf("send to a finished terminal: the core answers kind %q, the fake %q", r, fk)
		}
		var list struct {
			Terminals []hc.Terminal `json:"terminals"`
		}
		raw, err := c.API("terminal.list", map[string]any{})
		if err != nil || json.Unmarshal(raw, &list) != nil {
			t.Fatalf("terminal.list: %s %v", raw, err)
		}
		for _, x := range list.Terminals {
			if x.Address == a.Addr {
				t.Errorf("terminal.list includes finished %s (state %s); the fake lists only live ones", a.Addr, x.State)
			}
		}
	})
}
