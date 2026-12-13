package hc

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// OnHub routes a connection's terminal calls to machine hub, for a connection whose document calls already
// go there (Dial with on). The hub's documents name its terminals as t3, which on this machine is hub/t3; a
// terminal on yet another machine is two hops away and refused. Addresses come back as the hub names them.
// Events are not routed: Subscribe still watches this machine's core, whose addresses carry the hub/ prefix.
func OnHub(f Full, hub string) Full { return onHub{f, hub} }

// ErrUnreachable says a terminal or machine is more than one hop away from this connection.
var ErrUnreachable = errors.New("not reachable from this machine")

type onHub struct {
	Full
	hub string
}

func (h onHub) addr(terminal string) (string, error) {
	if strings.Contains(terminal, "/") {
		return "", fmt.Errorf("terminal %s is on another machine than the hub %s (%w); run this on the hub", terminal, h.hub, ErrUnreachable)
	}
	return h.hub + "/" + terminal, nil
}

func (h onHub) machine(on string) (string, error) {
	if on != "" && on != h.hub {
		return "", fmt.Errorf("machine %s is not the hub %s (%w); run this on the hub", on, h.hub, ErrUnreachable)
	}
	return h.hub, nil
}

// local turns an address this machine reports back into the hub's own name for it.
func (h onHub) local(t Terminal) Terminal {
	t.Address = strings.TrimPrefix(t.Address, h.hub+"/")
	return t
}

func (h onHub) Status(ctx context.Context, terminal string) (string, error) {
	a, err := h.addr(terminal)
	if err != nil {
		return "", err
	}
	return h.Full.Status(ctx, a)
}

func (h onHub) Send(ctx context.Context, terminal, text, ifStatus string) error {
	a, err := h.addr(terminal)
	if err != nil {
		return err
	}
	return h.Full.Send(ctx, a, text, ifStatus)
}

func (h onHub) Get(ctx context.Context, terminal string) (Terminal, error) {
	a, err := h.addr(terminal)
	if err != nil {
		return Terminal{}, err
	}
	t, err := h.Full.Get(ctx, a)
	return h.local(t), err
}

// List keeps the hub's terminals: this machine lists those of every machine it added, as machine/tN.
func (h onHub) List(ctx context.Context, labels map[string]string) ([]Terminal, error) {
	all, err := h.Full.List(ctx, labels)
	if err != nil {
		return nil, err
	}
	var out []Terminal
	for _, t := range all {
		if rest, ok := strings.CutPrefix(t.Address, h.hub+"/"); ok && !strings.Contains(rest, "/") {
			out = append(out, h.local(t))
		}
	}
	return out, nil
}

func (h onHub) Run(ctx context.Context, spec RunSpec) (Terminal, error) {
	on, err := h.machine(spec.On)
	if err != nil {
		return Terminal{}, err
	}
	spec.On = on
	t, err := h.Full.Run(ctx, spec)
	return h.local(t), err
}

func (h onHub) Kill(ctx context.Context, terminal string) error {
	a, err := h.addr(terminal)
	if err != nil {
		return err
	}
	return h.Full.Kill(ctx, a)
}

func (h onHub) Label(ctx context.Context, terminal string, labels map[string]string) error {
	a, err := h.addr(terminal)
	if err != nil {
		return err
	}
	return h.Full.Label(ctx, a, labels)
}

func (h onHub) Read(ctx context.Context, terminal string, lines int) (string, error) {
	a, err := h.addr(terminal)
	if err != nil {
		return "", err
	}
	return h.Full.Read(ctx, a, lines)
}

func (h onHub) Exec(ctx context.Context, spec ExecSpec) (ExecResult, error) {
	on, err := h.machine(spec.On)
	if err != nil {
		return ExecResult{}, err
	}
	spec.On = on
	return h.Full.Exec(ctx, spec)
}

// On refuses: a machine the hub added is two hops from here.
func (h onHub) On(machine string) Core { return unreachable{machine, h.hub} }

// unreachable refuses every call; it holds no connection, so none can reach this machine's core by mistake.
type unreachable struct{ machine, hub string }

func (u unreachable) err() error {
	return fmt.Errorf("machine %s is reached through the hub %s (%w); run this on the hub", u.machine, u.hub, ErrUnreachable)
}

func (u unreachable) DocGet(context.Context, string) (Doc, error) { return Doc{}, u.err() }

func (u unreachable) DocSet(context.Context, string, any, uint64) (uint64, error) { return 0, u.err() }

func (u unreachable) Status(context.Context, string) (string, error) { return "", u.err() }

func (u unreachable) Send(context.Context, string, string, string) error { return u.err() }
