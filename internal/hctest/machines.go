package hctest

import (
	"context"

	"github.com/progamesigner/maestro/internal/hc"
)

// AddMachine gives this core another machine with its own documents, reached through On.
func (c *Core) AddMachine(name string) *Core {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.machines == nil {
		c.machines = map[string]*Core{}
	}
	m := c.machines[name]
	if m == nil {
		m = New()
		c.machines[name] = m
	}
	return m
}

// On returns the documents of a machine added with AddMachine. Status and Send stay on this core,
// which sees remote terminals by their full address, as the real hub does.
func (c *Core) On(machine string) hc.Core {
	c.mu.Lock()
	m := c.machines[machine]
	c.mu.Unlock()
	if m == nil {
		return unknownMachine(machine)
	}
	return onCore{docs: m, hub: c}
}

type onCore struct{ docs, hub *Core }

func (o onCore) DocGet(ctx context.Context, name string) (hc.Doc, error) {
	return o.docs.DocGet(ctx, name)
}

func (o onCore) DocSet(ctx context.Context, name string, value any, version uint64) (uint64, error) {
	return o.docs.DocSet(ctx, name, value, version)
}

func (o onCore) Status(ctx context.Context, terminal string) (string, error) {
	return o.hub.Status(ctx, terminal)
}

func (o onCore) Send(ctx context.Context, terminal, text, ifStatus string) error {
	return o.hub.Send(ctx, terminal, text, ifStatus)
}

type unknownMachine string

func (m unknownMachine) err() error {
	return &hc.Error{Message: "no machine named " + string(m), Kind: "machine_unknown"}
}

func (m unknownMachine) DocGet(context.Context, string) (hc.Doc, error) { return hc.Doc{}, m.err() }
func (m unknownMachine) DocSet(context.Context, string, any, uint64) (uint64, error) {
	return 0, m.err()
}
func (m unknownMachine) Status(context.Context, string) (string, error)     { return "", m.err() }
func (m unknownMachine) Send(context.Context, string, string, string) error { return m.err() }

// EndSubscriptions closes every open event stream, as when the real `hc connect` behind them dies.
func (c *Core) EndSubscriptions() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, s := range c.subs {
		close(s.ch)
	}
	c.subs = nil
}
