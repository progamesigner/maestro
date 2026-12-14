//go:build e2e

package e2e

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/progamesigner/maestro/internal/hc"
)

// HcBin returns a script that runs hc with only PATH and this core's own variables, for hc.Dial and
// hc.Subscriber, which start `hc connect` with the test's own environment.
func (c *Core) HcBin() string {
	c.t.Helper()
	p := filepath.Join(c.Dir, "hc-"+c.Session)
	if _, err := os.Stat(p); err == nil {
		return p
	}
	hcPath, err := exec.LookPath("hc")
	if err != nil {
		c.t.Fatal(err)
	}
	var b strings.Builder
	b.WriteString("#!/bin/sh\nexec env -i " + strings.Join(quoted(c.isolated()), " "))
	b.WriteString(" " + shellQuote(hcPath) + ` "$@"` + "\n")
	if err := os.WriteFile(p, []byte(b.String()), 0o755); err != nil {
		c.t.Fatal(err)
	}
	return p
}

// Client dials the core with baton's own client, closed when the test ends.
func (c *Core) Client() *hc.Client {
	c.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	cl, err := hc.Dial(ctx, c.HcBin(), "")
	if err != nil {
		cancel()
		c.t.Fatal(err)
	}
	c.t.Cleanup(func() { cl.Close(); cancel() })
	return cl
}

// In returns the agent for use with core c, such as one bound to a subtest.
func (a *Agent) In(c *Core) *Agent { return &Agent{c: c, Name: a.Name, Addr: a.Addr, state: a.state} }

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func kindOf(err error) string {
	var he *hc.Error
	if errors.As(err, &he) {
		return he.Kind
	}
	if err == nil {
		return "<nil>"
	}
	return "not an hc error: " + err.Error()
}

// TestCoreKindsAndTiming pins the real core's answers where internal/hctest answers otherwise
// (review-fake-1): the fake should be changed to match these.
func TestCoreKindsAndTiming(t *testing.T) {
	c := Start(t)
	cl := c.Client()
	ctx := context.Background()

	t.Run("a live terminal that never reported has no status and no error", func(t *testing.T) {
		c := c.With(t)
		var term struct {
			Address string `json:"address"`
		}
		if err := json.Unmarshal([]byte(c.Hc("run", "--bg", "--json", "--name", "quiet", "sleep", "60")), &term); err != nil {
			t.Fatal(err)
		}
		st, err := cl.Status(ctx, term.Address)
		t.Logf("Status of an unreported terminal: %q, kind %s", st, kindOf(err))
		if err != nil || st != "" {
			t.Errorf("Status(%s) = %q, %v; want \"\" and no error", term.Address, st, err)
		}
	})

	t.Run("unknown machine", func(t *testing.T) {
		c := c.With(t)
		_, err := cl.Status(ctx, "nosuch/t1")
		t.Logf("terminal.get nosuch/t1: kind %s", kindOf(err))
		if kindOf(err) != "machine_unknown" {
			t.Errorf("terminal.get nosuch/t1: %v, want kind machine_unknown", err)
		}
		err = cl.Send(ctx, "nosuch/t1", "x", "idle")
		t.Logf("terminal.send nosuch/t1: kind %s", kindOf(err))
		if kindOf(err) != "machine_unknown" {
			t.Errorf("terminal.send nosuch/t1: %v, want kind machine_unknown", err)
		}
		_, err = c.API("doc.get", map[string]any{"name": "maestro-e2e-x", "on": "nosuch"})
		t.Logf("doc.get on nosuch: kind %s", kindOf(err))
		if kindOf(err) != "machine_unknown" {
			t.Errorf("doc.get on nosuch: %v, want kind machine_unknown", err)
		}
	})

	a := c.Agent("a", "working")
	t.Run("send --if idle to a working terminal", func(t *testing.T) {
		err := cl.Send(ctx, a.Addr, "x", "idle")
		t.Logf("send --if idle to working: kind %s", kindOf(err))
		if kindOf(err) != "status_mismatch" {
			t.Errorf("send --if idle to working: %v, want kind status_mismatch", err)
		}
	})

	t.Run("send to a blocked terminal without force", func(t *testing.T) {
		c := c.With(t)
		a := a.In(c)
		a.Set("blocked kind=permission msg=run npm test")
		err := cl.Send(ctx, a.Addr, "x", "")
		t.Logf("send to blocked: kind %s", kindOf(err))
		if kindOf(err) != "blocked" {
			t.Errorf("send to blocked: %v, want kind blocked", err)
		}
	})

	t.Run("the if condition is checked when the text goes in", func(t *testing.T) {
		c := c.With(t)
		a := a.In(c)
		a.Set("idle")
		// Steady status reports keep the screen busy, and the core types only once it has been quiet.
		var word atomic.Value
		word.Store("idle")
		stop := make(chan struct{})
		noisy := make(chan struct{})
		go func() {
			defer close(noisy)
			for i := 0; ; i++ {
				select {
				case <-stop:
					return
				case <-time.After(100 * time.Millisecond):
					os.WriteFile(a.state, []byte(fmt.Sprintf("%s progress=%d\n", word.Load(), i%90+1)), 0o644)
				}
			}
		}()
		defer func() {
			select {
			case <-stop:
			default:
				close(stop)
			}
			<-noisy
		}()
		sent := make(chan error, 1)
		start := time.Now()
		go func() { sent <- cl.Send(ctx, a.Addr, "late", "idle") }()
		select {
		case err := <-sent:
			t.Fatalf("the send returned after %.1fs while the screen was busy (%v), so this cannot test the late check", time.Since(start).Seconds(), err)
		case <-time.After(1500 * time.Millisecond):
		}
		word.Store("working") // the send is past its first check and waits for quiet
		time.Sleep(time.Second)
		if got, err := c.Status(a.Addr); err != nil || got != "working" {
			t.Fatalf("the core reports %q (%v) after a second of working reports", got, err)
		}
		close(stop)
		<-noisy
		err := <-sent
		t.Logf("send --if idle, turned working while it waited for quiet: kind %s after %.1fs", kindOf(err), time.Since(start).Seconds())
		if kindOf(err) != "status_mismatch" {
			t.Errorf("a send whose target turned working while it waited: %v, want kind status_mismatch", err)
		}
		if strings.Contains(c.Screen(a.Addr), "> late") {
			t.Error("the text went in although the terminal turned working first")
		}
	})

	t.Run("a send to an idle terminal takes seconds", func(t *testing.T) {
		c := c.With(t)
		a := a.In(c)
		a.Set("idle")
		start := time.Now()
		if err := cl.Send(ctx, a.Addr, "timed", "idle"); err != nil {
			t.Fatal(err)
		}
		t.Logf("send --if idle to idle: %.1fs", time.Since(start).Seconds())
	})

	t.Run("kill is finished when it returns", func(t *testing.T) {
		c := c.With(t)
		var term struct {
			Address string `json:"address"`
		}
		if err := json.Unmarshal([]byte(c.Hc("run", "--bg", "--json", "--name", "doomed", "sleep", "60")), &term); err != nil {
			t.Fatal(err)
		}
		if err := cl.Kill(ctx, term.Address); err != nil {
			t.Fatal(err)
		}
		got := c.Get(term.Address)
		t.Logf("terminal.get right after kill: state %s", got.State)
		if got.State != "finished" {
			t.Errorf("state %s right after kill, want finished", got.State)
		}
		st, err := cl.Status(ctx, term.Address)
		t.Logf("Status of a finished terminal: %q, kind %s", st, kindOf(err))
		if kindOf(err) != "finished" {
			t.Errorf("Status of a finished terminal: %q, %v; want kind finished", st, err)
		}
		err = cl.Send(ctx, term.Address, "x", "idle")
		t.Logf("send to a finished terminal: kind %s", kindOf(err))
		if kindOf(err) != "finished" {
			t.Errorf("send to a finished terminal: %v, want kind finished", err)
		}
	})

	t.Run("run with a taken name", func(t *testing.T) {
		c := c.With(t)
		_, err := c.Run("", "", "hc", "run", "--bg", "--json", "--name", "a", "sleep", "60")
		_, apiErr := c.API("terminal.run", map[string]any{"argv": []string{"sleep", "60"}, "name": "a"})
		t.Logf("terminal.run with a taken name: kind %s (cli: %v)", kindOf(apiErr), err)
		if kindOf(apiErr) != "name_taken" {
			t.Errorf("terminal.run with a taken name: %v, want kind name_taken", apiErr)
		}
	})

	t.Run("document names and sizes", func(t *testing.T) {
		c := c.With(t)
		ok := strings.Repeat("d", 32)
		if _, err := c.API("doc.set", map[string]any{"name": ok, "value": 1, "version": 0}); err != nil {
			t.Errorf("doc.set with a 32-character name: %v", err)
		}
		_, err := c.API("doc.set", map[string]any{"name": ok + "d", "value": 1, "version": 0})
		t.Logf("doc.set with a 33-character name: kind %s", kindOf(err))
		if kindOf(err) != "invalid_params" {
			t.Errorf("doc.set with a 33-character name: %v, want kind invalid_params", err)
		}
		_, err = c.API("doc.set", map[string]any{"name": "Maestro", "value": 1, "version": 0})
		t.Logf("doc.set with an upper-case name: kind %s", kindOf(err))
		if kindOf(err) != "invalid_params" {
			t.Errorf("doc.set with an upper-case name: %v, want kind invalid_params", err)
		}
		_, err = c.API("doc.set", map[string]any{"name": "maestro-e2e-big", "value": strings.Repeat("x", 1<<20+1), "version": 0})
		t.Logf("doc.set over 1 MiB: kind %s", kindOf(err))
		if kindOf(err) != "invalid_params" {
			t.Errorf("doc.set over 1 MiB: %v, want kind invalid_params", err)
		}
	})
}

// TestRemoteTerminalThroughHub checks what the hub sees of a terminal on another machine, by machine/tN:
// its status, a send with if, a status event on a label watch, and what happens when the machine goes away.
func TestRemoteTerminalThroughHub(t *testing.T) {
	hub, lap := Pair(t)
	cl := hub.Client()
	ctx := context.Background()

	far := lap.Agent("far", "working")
	remote := "b/" + far.Addr
	if _, err := hub.API("terminal.label", map[string]any{"terminal": remote, "labels": map[string]string{"maestro.crew": "e2e"}}); err != nil {
		t.Fatalf("terminal.label %s: %v", remote, err)
	}
	if l := lap.Get(far.Addr).Labels["maestro.crew"]; l != "e2e" {
		t.Fatalf("a label set through the hub is %q on b", l)
	}

	ev, err := hc.Subscriber{Bin: hub.HcBin()}.Subscribe(t.Context(), hc.Watch{Labels: map[string]string{"maestro.crew": "e2e"}})
	if err != nil {
		t.Fatal(err)
	}
	if e := <-ev; e.Type != "subscribed" {
		t.Fatalf("first event %+v", e)
	}

	if st, err := cl.Status(ctx, remote); err != nil || st != "working" {
		t.Fatalf("Status(%s) = %q, %v; want working", remote, st, err)
	}
	err = cl.Send(ctx, remote, "too early", "idle")
	t.Logf("send --if idle to a working remote terminal: kind %s", kindOf(err))
	if kindOf(err) != "status_mismatch" {
		t.Errorf("send --if idle to working %s: %v, want kind status_mismatch", remote, err)
	}

	far.Set("idle")
	if !waitEvent(ev, 10*time.Second, func(e hc.Event) bool { return e.Type == "status" && e.Terminal == remote }) {
		t.Errorf("the hub's label watch heard no status event for %s", remote)
	}
	if st, err := cl.Status(ctx, remote); err != nil || st != "idle" {
		t.Errorf("Status(%s) = %q, %v; want idle", remote, st, err)
	}
	start := time.Now()
	if err := cl.Send(ctx, remote, "hello across", "idle"); err != nil {
		t.Fatalf("send --if idle to idle %s: %v", remote, err)
	}
	t.Logf("send to an idle remote terminal: %.1fs", time.Since(start).Seconds())
	lap.WaitScreen(far.Addr, "> hello across")

	_, err = cl.Status(ctx, "b/t999")
	t.Logf("terminal.get b/t999: kind %s", kindOf(err))
	if kindOf(err) != "not_found" {
		t.Errorf("terminal.get b/t999: %v, want kind not_found", err)
	}

	// b's core goes away while the hub still has the machine. The hub's next call loses the line
	// (unavailable); the hub reconnects, which starts b's core again, and that core answers that the
	// agent's terminal has finished.
	lap.Hc("server", "stop")
	_, err = cl.Status(ctx, remote)
	t.Logf("terminal.get %s after b's core stopped: kind %s (%v)", remote, kindOf(err), err)
	if kindOf(err) != "unavailable" {
		t.Errorf("terminal.get %s after b's core stopped: %v, want kind unavailable", remote, err)
	}
	err = cl.Send(ctx, remote, "nobody home", "idle")
	t.Logf("terminal.send %s next: kind %s (%v)", remote, kindOf(err), err)
	if kindOf(err) != "finished" {
		t.Errorf("terminal.send %s after the hub reconnected: %v, want kind finished", remote, err)
	}
	var st struct {
		Pid      int `json:"pid"`
		Finished int `json:"finished"`
	}
	if err := json.Unmarshal([]byte(lap.Hc("server", "status", "--json")), &st); err != nil || st.Pid == 0 || st.Finished != 1 {
		t.Errorf("b's core afterwards: %+v, %v; want running with the one finished terminal", st, err)
	}
}

func waitEvent(ch <-chan hc.Event, d time.Duration, ok func(hc.Event) bool) bool {
	timeout := time.After(d)
	for {
		select {
		case e, open := <-ch:
			if !open {
				return false
			}
			if ok(e) {
				return true
			}
		case <-timeout:
			return false
		}
	}
}
