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

	"github.com/progamesigner/maestro/internal/hc"
	"github.com/progamesigner/maestro/internal/hctest"
)

// courier returns the address of the crew's live courier terminal.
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

// statusOf returns the status column of a member's line in baton status.
func statusOf(t *testing.T, status, member string) string {
	t.Helper()
	r, ok := statusRows(status)[member]
	if !ok {
		t.Fatalf("no line for %s in:\n%s", member, status)
	}
	return r["STATUS"]
}

// statusRows reads baton status's member table by its header, so a new column does not break the tests.
func statusRows(status string) map[string]map[string]string {
	rows := map[string]map[string]string{}
	var head []string
	for _, line := range strings.Split(status, "\n") {
		f := strings.Fields(line)
		if len(f) > 0 && f[0] == "NAME" {
			head = f
			continue
		}
		if head == nil || len(f) < len(head) {
			continue
		}
		r := map[string]string{}
		for i, col := range head {
			r[col] = f[i]
		}
		rows[f[0]] = r
	}
	return rows
}

func TestCourierDeliversWhenMemberTurnsIdle(t *testing.T) {
	c, pm, eng := crew(t)
	courier(t, c)
	eng.Set("working")
	mustContain(t, "cue", c.Do(pm.Addr, "cue", "@engineer after your turn"), "Queued until idle: engineer (working).")
	eng.Set("idle") // no baton call from here on: only the courier can deliver
	want := "> [maestro #1 from pm] @engineer after your turn"
	if n := strings.Count(c.WaitScreen(eng.Addr, want), want); n != 1 {
		t.Errorf("the post went in %d times", n)
	}
}

func TestSpawnStartsEachAgent(t *testing.T) {
	c, pm, _ := crew(t)
	members := map[string]string{"writer": "claude", "coder": "codex", "tester": "agy", "designer": "pi"}
	for _, name := range slices.Sorted(maps.Keys(members)) {
		a := c.Spawn(pm.Addr, name, members[name], "idle", "--role", "helper", "--cwd", c.Dir, "--model", "m-"+name)
		got := c.Get(a.Addr)
		if got.Labels["maestro.member"] != name || got.Labels["maestro.crew"] == "" || got.Labels["maestro.role"] != "helper" {
			t.Errorf("%s labels %v", name, got.Labels)
		}
		if got.Cwd != c.Dir {
			t.Errorf("%s runs in %s, want %s", name, got.Cwd, c.Dir)
		}
		s := c.Screen(a.Addr)
		mustContain(t, name+"'s screen", s, `member "`+name+`"`, "args: --model m-"+name+" ", "You are "+name+", the helper", "E2E crew")
		if st := statusOf(t, c.Do(pm.Addr, "status"), name); st != "idle" {
			t.Errorf("%s status %s, want idle", name, st)
		}
	}
	c.Do(pm.Addr, "cue", "@tester run the suite")
	c.WaitScreen(c.Get("tester").Address, "> [maestro #1 from pm] @tester run the suite")
}

func TestKillAndRevive(t *testing.T) {
	c, pm, _ := crew(t)
	qa := c.Spawn(pm.Addr, "qa", "pi", "idle", "--cwd", c.Dir)
	old := qa.Addr
	mustContain(t, "kill", c.Do(pm.Addr, "kill", "qa"), "Ended qa ("+old+")", "baton revive qa")
	c.WaitState(old, "finished")
	if _, err := c.Try(pm.Addr, "kill", "qa"); err == nil || !strings.Contains(err.Error(), "qa is not running") {
		t.Errorf("killing a killed member: %v", err)
	}
	var snap struct {
		Members []struct{ Name, Status string } `json:"members"`
	}
	if err := json.Unmarshal([]byte(c.Do(pm.Addr, "snapshot", "--json")), &snap); err != nil {
		t.Fatal(err)
	}
	for _, m := range snap.Members {
		if m.Name == "qa" && m.Status != "gone" {
			t.Errorf("snapshot reports killed qa as %q, want gone", m.Status)
		}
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
		t.Errorf("reviving a running member: %v", err)
	}
	if st := statusOf(t, c.Do(pm.Addr, "status"), "qa"); st != "idle" {
		t.Errorf("revived qa is %s, want idle", st)
	}
}

func TestTaskAddToAndDone(t *testing.T) {
	c, pm, eng := crew(t)
	mustContain(t, "task add", c.Do(pm.Addr, "task", "add", "Fix the cart", "--to", "engineer"), "Task #1 added, claimed by engineer.")
	c.WaitScreen(eng.Addr, "task #1: Fix the cart")
	mustContain(t, "task done", c.Do(eng.Addr, "task", "done", "1", "--note", "cart fixed"), "Task #1 is done.")
	pm.Set("idle") // the lead was working; the courier brings it the note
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
	c, pm, eng := crew(t)
	eng.Set("blocked kind=permission msg=run npm test")
	out := c.Do("", "snapshot", "--json") // as you, outside herdr
	golden, err := os.ReadFile("../testdata/snapshot.json")
	if err != nil {
		t.Fatal(err)
	}
	type shape struct {
		Crew     json.RawMessage   `json:"crew"`
		Members  []json.RawMessage `json:"members"`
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
	if g, w := keys(t, got.Crew), keys(t, want.Crew); !slices.Equal(g, w) {
		t.Errorf("crew keys %v, want %v", g, w)
	}
	for _, m := range got.Members {
		if g, w := keys(t, m), keys(t, want.Members[0]); !slices.Equal(g, w) {
			t.Errorf("member keys %v, want %v", g, w)
		}
	}
	var blocked []map[string]any
	for _, raw := range got.NeedsYou {
		var n map[string]any
		json.Unmarshal(raw, &n)
		if n["type"] == "blocked" {
			blocked = append(blocked, n)
		}
	}
	wantNeed := map[string]any{"type": "blocked", "member": "engineer", "kind": "permission", "msg": "run npm test"}
	if len(blocked) != 1 || !maps.Equal(blocked[0], wantNeed) {
		t.Errorf("blocked needs %v, want [%v]; snapshot:\n%s", blocked, wantNeed, out)
	}
	var snap struct {
		Me      string `json:"me"`
		Members []struct {
			Name, Status, Kind, Msg, Terminal string
			Lead                              bool
		} `json:"members"`
	}
	json.Unmarshal([]byte(out), &snap)
	if snap.Me != "you" {
		t.Errorf("me = %q, want you", snap.Me)
	}
	for _, m := range snap.Members {
		switch m.Name {
		case "engineer":
			if m.Status != "blocked" || m.Kind != "permission" || m.Msg != "run npm test" || m.Terminal != eng.Addr {
				t.Errorf("engineer %+v", m)
			}
		case "pm":
			if m.Status != "working" || !m.Lead || m.Terminal != pm.Addr {
				t.Errorf("pm %+v", m)
			}
		}
	}
	mustContain(t, "snapshot", c.Do("", "snapshot"), "! engineer is waiting for you: permission run npm test")
}

func TestWaitChangedWakesOnStatusChange(t *testing.T) {
	c, pm, eng := crew(t)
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
	if w.Done() {
		t.Fatal("wait --changed returned before anything changed")
	}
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
	c, pm, eng := crew(t)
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

// TestCoreMatchesFake checks the real core against what internal/hctest assumes and baton relies on.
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
		{"doc.get on an unknown machine",
			func() error { return call("doc.get", map[string]any{"name": "maestro-e2e", "on": "nosuch"}) },
			func() error { _, err := f.On("nosuch").DocGet(ctx, "maestro-e2e"); return err }},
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
		// The call outlasts the API helper's one-shot hc connect, so use baton's client.
		for _, kv := range c.Env {
			if k, v, _ := strings.Cut(kv, "="); k == "HOME" || strings.HasPrefix(k, "XDG_") || k == "HC_SESSION" {
				t.Setenv(k, v)
			}
		}
		cl, err := hc.Dial(ctx, "hc", "")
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
		if got := c.Get(plain.Address); got.State != "live" || got.Status != nil {
			t.Errorf("terminal.get %s: state %s, status %+v; want live with no status", plain.Address, got.State, got.Status)
		}
		if s, err := f.Status(ctx, "plain"); s != "" || err != nil {
			t.Errorf("the fake's status for a terminal that never reported: %q, %v", s, err)
		}
	})
	t.Run("kill is finished when it returns", func(t *testing.T) {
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
