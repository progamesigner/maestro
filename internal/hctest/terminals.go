package hctest

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/progamesigner/maestro/internal/hc"
)

type sub struct {
	w  hc.Watch
	ch chan hc.Event
}

// Started is one program the fake core was asked to run.
type Started struct {
	Spec    hc.RunSpec
	Address string
}

func (c *Core) init() {
	if c.terms == nil {
		c.terms = map[string]*hc.Terminal{}
	}
}

// AddTerminal registers a live terminal with labels, so Get and List see it.
func (c *Core) AddTerminal(address string, labels map[string]string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.init()
	c.terms[address] = &hc.Terminal{Address: address, State: "live", Labels: labels}
}

// SetStatus changes a terminal's agent status and emits a status event.
func (c *Core) SetStatus(address, state string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.Statuses[address] = state
	c.emitStatusLocked(address)
}

// emitStatusLocked emits a status event shaped as the real core's: the record, or null once it is gone.
func (c *Core) emitStatusLocked(address string) {
	t := c.termLocked(address)
	data, _ := json.Marshal(map[string]any{"records": map[string]any{}, "reported": true, "status": t.Status, "status_ms": t.StatusMS})
	c.emitLocked(hc.Event{Type: "status", Terminal: address, Data: data}, t.Labels)
}

func (c *Core) termLocked(address string) hc.Terminal {
	c.init()
	t, ok := c.terms[address]
	if !ok {
		t = &hc.Terminal{Address: address, State: "live"}
		c.terms[address] = t
	}
	out := *t
	out.Labels = maps.Clone(t.Labels) // a copy, as the real client returns, so callers never see later changes
	if s, ok := c.Statuses[address]; ok && s != "" {
		out.Status = &hc.AgentStatus{State: s}
		if r, ok := c.reports[address]; ok && r.State == s {
			out.Status = &r
		}
	}
	out.StatusMS = c.statusMS[address]
	return out
}

func (c *Core) Get(_ context.Context, terminal string) (hc.Terminal, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.init()
	if !c.knownLocked(terminal) {
		return hc.Terminal{}, c.missingLocked(terminal)
	}
	return c.termLocked(terminal), nil
}

func (c *Core) List(_ context.Context, labels map[string]string) ([]hc.Terminal, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.init()
	var out []hc.Terminal
	for a := range c.terms {
		t := c.termLocked(a)
		if t.State == "live" && hasLabels(t.Labels, labels) {
			out = append(out, t)
		}
	}
	return out, nil
}

func hasLabels(have, want map[string]string) bool {
	for k, v := range want {
		if have[k] != v {
			return false
		}
	}
	return true
}

func (c *Core) Run(_ context.Context, spec hc.RunSpec) (hc.Terminal, error) {
	if fail := c.FailRun; fail != nil {
		if err := fail(spec); err != nil {
			return hc.Terminal{}, err
		}
	}
	c.mu.Lock()
	c.init()
	for a, t := range c.terms {
		if spec.Name != "" && t.Name == spec.Name && t.State == "live" && machineOf(a) == spec.On {
			c.mu.Unlock()
			return hc.Terminal{}, &hc.Error{Message: "a live terminal is already named " + spec.Name, Kind: "name_taken"}
		}
	}
	c.next++
	addr := fmt.Sprintf("t%d", 100+c.next)
	if spec.On != "" {
		addr = spec.On + "/" + addr
	}
	labels := map[string]string{}
	for k, v := range spec.Labels {
		labels[k] = v
	}
	c.terms[addr] = &hc.Terminal{Address: addr, Name: spec.Name, State: "live", Labels: labels, Cwd: spec.Cwd}
	c.Runs = append(c.Runs, Started{Spec: spec, Address: addr})
	t := c.termLocked(addr)
	c.emitLocked(hc.Event{Type: "created", Terminal: addr}, labels)
	c.mu.Unlock()
	return t, nil
}

func (c *Core) Kill(_ context.Context, terminal string) error {
	if fail := c.FailKill; fail != nil {
		if err := fail(terminal); err != nil {
			return err
		}
	}
	c.mu.Lock()
	c.init()
	t, ok := c.terms[terminal]
	if !ok {
		err := c.missingLocked(terminal)
		c.mu.Unlock()
		return err
	}
	t.State = "finished"
	delete(c.Statuses, terminal)
	// As on the real core: the status record goes, then the terminal ends.
	c.emitStatusLocked(terminal)
	data, _ := json.Marshal(map[string]any{"exit_code": nil, "finished_ms": time.Now().UnixMilli(), "reason": "killed", "signal": 1})
	c.emitLocked(hc.Event{Type: "finished", Terminal: terminal, Data: data}, t.Labels)
	c.mu.Unlock()
	return nil
}

func (c *Core) Label(_ context.Context, terminal string, labels map[string]string) error {
	if fail := c.FailLabel; fail != nil {
		if err := fail(terminal); err != nil {
			return err
		}
	}
	c.mu.Lock()
	c.init()
	t, ok := c.terms[terminal]
	if !ok {
		err := c.missingLocked(terminal)
		c.mu.Unlock()
		return err
	}
	if t.Labels == nil {
		t.Labels = map[string]string{}
	}
	for k, v := range labels {
		if v == "" {
			delete(t.Labels, k)
		} else {
			t.Labels[k] = v
		}
	}
	data, _ := json.Marshal(map[string]any{"labels": t.Labels})
	c.emitLocked(hc.Event{Type: "labels", Terminal: terminal, Data: data}, t.Labels)
	c.mu.Unlock()
	return nil
}

func (c *Core) Read(_ context.Context, terminal string, lines int) (string, error) {
	if hook := c.ReadHook; hook != nil {
		hook(lines)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, screen := c.Screens[terminal]; !screen && !c.knownLocked(terminal) {
		return "", c.missingLocked(terminal)
	}
	var out []string
	for _, s := range c.Sent {
		if s.Terminal == terminal {
			out = append(out, s.Text)
		}
	}
	if screen, ok := c.Screens[terminal]; ok {
		out = append([]string{screen}, out...)
	}
	return strings.Join(out, "\n"), nil
}

// Exec runs ExecFunc, or fails when the test set none.
func (c *Core) Exec(ctx context.Context, spec hc.ExecSpec) (hc.ExecResult, error) {
	if c.ExecFunc == nil {
		return hc.ExecResult{}, &hc.Error{Message: "exec is not faked in this test"}
	}
	return c.ExecFunc(ctx, spec)
}

// Subscribe follows DocSet, status, labels, created and finished changes made through the fake.
func (c *Core) Subscribe(ctx context.Context, w hc.Watch) (<-chan hc.Event, error) {
	s := &sub{w: w, ch: make(chan hc.Event, 256)}
	s.ch <- hc.Event{Type: "subscribed"} // ahead of any event, as the subscribe answer is on the real core
	c.mu.Lock()
	c.subs = append(c.subs, s)
	c.mu.Unlock()
	go func() {
		<-ctx.Done()
		c.mu.Lock()
		defer c.mu.Unlock()
		for i, o := range c.subs {
			if o == s {
				c.subs = append(c.subs[:i], c.subs[i+1:]...)
				close(s.ch)
				return
			}
		}
	}()
	return s.ch, nil
}

// Emit sends a terminal event of any type, such as title or turn, to the watches that match its labels.
func (c *Core) Emit(address, typ string, data any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	b, _ := json.Marshal(data)
	c.emitLocked(hc.Event{Type: typ, Terminal: address, Data: b}, c.termLocked(address).Labels)
}

// emitLocked queues an event under c.mu, so events reach subscribers in the order of the changes.
func (c *Core) emitLocked(e hc.Event, labels map[string]string) {
	if c.muted {
		return
	}
	c.seq++
	e.Seq = c.seq
	for _, s := range c.subs {
		if e.Type == "doc" {
			if !matchDoc(s.w.Docs, e.DocName()) {
				continue
			}
		} else if len(s.w.Labels) == 0 || !hasLabels(labels, s.w.Labels) {
			continue
		}
		// A slow subscriber misses events and, as with the real core, is told so: the last slot is kept for
		// "missed", so a full channel always ends with one.
		switch n := len(s.ch); {
		case n < cap(s.ch)-1:
			s.ch <- e
		case n == cap(s.ch)-1:
			s.ch <- hc.Event{Type: "missed"}
		}
	}
}

func matchDoc(patterns []string, name string) bool {
	for _, p := range patterns {
		if p == name || (strings.HasSuffix(p, "*") && strings.HasPrefix(name, strings.TrimSuffix(p, "*"))) {
			return true
		}
	}
	return false
}

func machineOf(address string) string {
	if i := strings.LastIndex(address, "/"); i >= 0 {
		return address[:i]
	}
	return ""
}
