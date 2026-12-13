// Package hctest provides an in-memory herdr-core for tests.
package hctest

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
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
	// BeforeGet runs before each DocGet, outside the lock, so a test can write between two reads.
	BeforeGet func(name string)
	// AfterGet runs after each DocGet has read, outside the lock, so a test can write only once a read is done.
	AfterGet func(name string)
	// BeforeSet runs before each DocSet, outside the lock, so a test can write in between.
	BeforeSet func(name string)
	// AfterSet runs after each DocSet has written, outside the lock, so a test can react to a write.
	AfterSet func(name string)
	// BeforeSend runs before each Send is checked and recorded, outside the lock, so a test can hold a send in flight.
	BeforeSend func(terminal, text string)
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
	// FailKill, when it returns an error for a terminal, makes Kill fail without ending it.
	FailKill func(terminal string) error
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
	if err := checkDocName(name); err != nil {
		return hc.Doc{}, err
	}
	if hook := c.BeforeGet; hook != nil {
		hook(name)
	}
	c.mu.Lock()
	d := hc.Doc{Value: c.docs[name], Version: c.versions[name]}
	c.mu.Unlock()
	if hook := c.AfterGet; hook != nil {
		hook(name)
	}
	return d, nil
}

func (c *Core) DocSet(_ context.Context, name string, value any, version uint64) (uint64, error) {
	if err := checkDocName(name); err != nil {
		return 0, err
	}
	if hook := c.BeforeSet; hook != nil {
		hook(name)
	}
	if fail := c.FailSet; fail != nil {
		if err := fail(name); err != nil {
			return 0, err
		}
	}
	v, err := c.docSet(name, value, version)
	if hook := c.AfterSet; hook != nil && err == nil {
		hook(name)
	}
	return v, err
}

func (c *Core) docSet(name string, value any, version uint64) (uint64, error) {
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
		return 0, &hc.Error{Code: -32602, Message: "document larger than 1 MiB", Kind: "invalid_params"}
	}
	c.docs[name] = b
	c.versions[name]++
	v := c.versions[name]
	data, _ := json.Marshal(map[string]any{"name": name, "version": v})
	c.emitLocked(hc.Event{Type: "doc", Data: data}, nil)
	return v, nil
}

// Status answers as hc.Client.Status does on the real core: "" for a live terminal that never reported,
// kind finished for a finished one.
func (c *Core) Status(_ context.Context, terminal string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.finishedLocked(terminal) {
		return "", &hc.Error{Message: "terminal " + terminal + " has finished", Kind: "finished"}
	}
	if !c.knownLocked(terminal) {
		return "", c.missingLocked(terminal)
	}
	return c.Statuses[terminal], nil
}

// Send answers as the real core does: invalid_params for an if other than idle or working, kind finished
// for an ended terminal, status_mismatch for another status, blocked for a blocked agent without an if.
func (c *Core) Send(_ context.Context, terminal, text, ifStatus string) error {
	if hook := c.BeforeSend; hook != nil {
		hook(terminal, text)
	}
	if ifStatus != "" && ifStatus != "idle" && ifStatus != "working" {
		return &hc.Error{Code: -32602, Message: fmt.Sprintf("unknown variant `%s`, expected `idle` or `working`", ifStatus), Kind: "invalid_params"}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.finishedLocked(terminal) {
		return &hc.Error{Message: terminal + " has finished", Kind: "finished", Hint: "hc read " + terminal}
	}
	if !c.knownLocked(terminal) {
		return c.missingLocked(terminal)
	}
	s := c.Statuses[terminal]
	if ifStatus == "" && s == "blocked" {
		return &hc.Error{Message: terminal + " is waiting for its user", Kind: "blocked"}
	}
	if ifStatus != "" && s != ifStatus {
		return &hc.Error{Message: fmt.Sprintf("%s is %s, not %s", terminal, s, ifStatus), Kind: "status_mismatch"}
	}
	c.Sent = append(c.Sent, Sent{terminal, text})
	return nil
}

// knownLocked reports whether the core has a terminal at address, reported or not.
func (c *Core) knownLocked(address string) bool {
	_, t := c.terms[address]
	_, s := c.Statuses[address]
	return t || s
}

// missingLocked is the real core's answer for an address with no terminal behind it.
func (c *Core) missingLocked(address string) error {
	if m := machineOf(address); m != "" && c.machines[m] == nil {
		return &hc.Error{Message: "no machine named " + m, Kind: "machine_unknown"}
	}
	return &hc.Error{Message: "no such terminal " + address, Kind: "not_found"}
}

// docName holds the real core's rule for document names, the same as for terminal names.
var docName = regexp.MustCompile(`^[a-z0-9._-]{1,32}$`)

func checkDocName(name string) error {
	if !docName.MatchString(name) {
		return &hc.Error{Code: -32602, Message: fmt.Sprintf("invalid document name %q", name), Kind: "invalid_params"}
	}
	return nil
}

func (c *Core) finishedLocked(terminal string) bool {
	t, ok := c.terms[terminal]
	return ok && t.State == "finished"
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
