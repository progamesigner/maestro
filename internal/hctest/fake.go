// Package hctest provides an in-memory herdr-core for tests.
package hctest

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"github.com/progamesigner/maestro/internal/hc"
)

// Sent is one text typed into a terminal.
type Sent struct {
	Terminal, Text string
}

// Core is a fake hc.Core. Set Statuses to control what each terminal reports.
type Core struct {
	mu       sync.Mutex
	docs     map[string]json.RawMessage
	versions map[string]uint64
	Statuses map[string]string
	Sent     []Sent
	// BeforeSet runs before each DocSet, outside the lock, so a test can write in between.
	BeforeSet func(name string)
	// BeforeSend runs before each Send, outside the lock, so a test can change a status in between.
	BeforeSend func(terminal string)
	// Runs lists the programs started with Run, in order.
	Runs []Started
	// Screens is what Read returns for a terminal, before the texts sent to it.
	Screens map[string]string
	// ReadHook, when set, sees how many lines each Read asks for.
	ReadHook func(lines int)
	// FailRun, when set, can refuse a Run before the fake starts anything.
	FailRun func(spec hc.RunSpec) error
	// ExecFunc answers Exec.
	ExecFunc func(ctx context.Context, spec hc.ExecSpec) (hc.ExecResult, error)
	// FailSet, when it returns an error for a name, makes DocSet fail before writing, as a crash would.
	FailSet func(name string) error
	// FailLabel, when it returns an error for a terminal, makes Label fail before changing anything.
	FailLabel func(terminal string) error

	machines map[string]*Core

	terms    map[string]*hc.Terminal
	reports  map[string]hc.AgentStatus
	statusMS map[string]int64
	subs     []*sub
	seq      uint64
	next     int
	muted    bool
}

func New() *Core {
	return &Core{docs: map[string]json.RawMessage{}, versions: map[string]uint64{}, Statuses: map[string]string{}, Screens: map[string]string{}}
}

func (c *Core) DocGet(_ context.Context, name string) (hc.Doc, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return hc.Doc{Value: c.docs[name], Version: c.versions[name]}, nil
}

func (c *Core) DocSet(_ context.Context, name string, value any, version uint64) (uint64, error) {
	if hook := c.BeforeSet; hook != nil {
		hook(name)
	}
	if fail := c.FailSet; fail != nil {
		if err := fail(name); err != nil {
			return 0, err
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if version != c.versions[name] {
		return 0, &hc.Error{Message: fmt.Sprintf("document %q is at version %d, not %d", name, c.versions[name], version), Kind: "conflict"}
	}
	b, err := json.Marshal(value)
	if err != nil {
		return 0, err
	}
	if len(b) > 1<<20 {
		return 0, &hc.Error{Message: "document larger than 1 MiB", Kind: "invalid"}
	}
	c.docs[name] = b
	c.versions[name]++
	v := c.versions[name]
	c.mu.Unlock()
	data, _ := json.Marshal(map[string]any{"name": name, "version": v})
	c.emit(hc.Event{Type: "doc", Data: data}, nil)
	c.mu.Lock() // the deferred Unlock still runs
	return v, nil
}

func (c *Core) Status(_ context.Context, terminal string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s, ok := c.Statuses[terminal]
	if !ok {
		return "", &hc.Error{Message: "no such terminal " + terminal, Kind: "not_found"}
	}
	return s, nil
}

func (c *Core) Send(_ context.Context, terminal, text, ifStatus string) error {
	if hook := c.BeforeSend; hook != nil {
		hook(terminal)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	s, ok := c.Statuses[terminal]
	if !ok {
		return &hc.Error{Message: "no such terminal " + terminal, Kind: "not_found"}
	}
	if ifStatus != "" && s != ifStatus {
		return &hc.Error{Message: "status is " + s, Kind: "status"}
	}
	c.Sent = append(c.Sent, Sent{terminal, text})
	return nil
}

// Doc returns a document's raw value.
func (c *Core) Doc(name string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return string(c.docs[name])
}

// Names lists the documents that start with prefix.
func (c *Core) Names(prefix string) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []string
	for n := range c.docs {
		if strings.HasPrefix(n, prefix) {
			out = append(out, n)
		}
	}
	return out
}

// SentTo returns what was typed into one terminal.
func (c *Core) SentTo(terminal string) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []string
	for _, s := range c.Sent {
		if s.Terminal == terminal {
			out = append(out, s.Text)
		}
	}
	return out
}
