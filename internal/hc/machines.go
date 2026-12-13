package hc

import "context"

// Machines reaches the documents of another machine that this core has added (`hc machine add`).
type Machines interface {
	// On returns a Core whose documents live on machine. Status and Send still take full addresses (machine/t7).
	On(machine string) Core
}

type onCore struct {
	c  *Client
	on string
}

// On sends document calls to machine over this session.
func (c *Client) On(machine string) Core { return onCore{c, machine} }

func (o onCore) DocGet(_ context.Context, name string) (Doc, error) { return o.c.docGet(o.on, name) }

func (o onCore) DocSet(_ context.Context, name string, value any, version uint64) (uint64, error) {
	return o.c.docSet(o.on, name, value, version)
}

func (o onCore) Status(ctx context.Context, terminal string) (string, error) {
	return o.c.Status(ctx, terminal)
}

func (o onCore) Send(ctx context.Context, terminal, text, ifStatus string) error {
	return o.c.Send(ctx, terminal, text, ifStatus)
}
