package ensemble

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/progamesigner/maestro/internal/hc"
)

// LabelKind marks an ensemble terminal that is not a player, such as the courier. Players carry LabelRole instead,
// so a player whose role is "courier" is never mistaken for one.
const LabelKind = "maestro.kind"

// CourierName is the terminal name of an ensemble's courier.
func CourierName(id string) string { return "maestro-" + id + "-courier" }

// Couriers lists the live courier terminals of an ensemble.
func Couriers(ctx context.Context, t hc.Terminals, id string) ([]hc.Terminal, error) {
	all, err := t.List(ctx, map[string]string{LabelEnsemble: id, LabelKind: "courier"})
	if err != nil {
		return nil, err
	}
	var out []hc.Terminal
	for _, x := range all {
		if x.State == "live" {
			out = append(out, x)
		}
	}
	return out, nil
}

// Courier delivers posts to the ensemble's players whenever they become idle or done, until the ensemble closes or
// ctx ends. It acts on events and also re-checks everyone every sweep (or every Store.Poll, if shorter) and
// after missed events. Each attempt is passed to report, including those that delivered nothing. Couriers may
// run side by side: Deliver moves each cursor with a versioned write, so no post goes in twice.
func (s *Store) Courier(ctx context.Context, ev hc.Events, id string, sweep time.Duration, report func(Delivery)) error {
	c, err := s.Load(ctx, id)
	if err != nil {
		return err
	}
	if c.Closed {
		return nil
	}
	closed := false
	reload := func() {
		got, ok, err := get[Ensemble](ctx, s.Core, ensembleDoc(id))
		switch {
		case err != nil:
			report(Delivery{Err: fmt.Errorf("read ensemble %s: %w", id, err)}) // keep the ensemble we had
		case !ok || got.Closed:
			closed = true
		default:
			c = &got
		}
	}
	everyone := func() {
		for _, n := range c.PlayerNames() {
			report(s.Deliver(ctx, c, n))
		}
	}
	if s.Poll > 0 {
		sweep = min(sweep, s.Poll)
	}
	w := hc.Watch{Docs: []string{ensembleDoc(id) + "*"}, Labels: map[string]string{LabelEnsemble: id}}
	for {
		err := follow(ctx, ev, w, sweep, func(e hc.Event) (bool, error) {
			switch e.Type {
			case "subscribed", "missed", "sweep":
				reload()
			case "doc":
				switch name := e.DocName(); {
				case name == ensembleDoc(id):
					reload()
				case strings.HasPrefix(name, ensembleDoc(id)+"-log-"):
				default:
					return false, nil // cursors, attachments: nothing new to deliver
				}
			case "status":
				// Deliver reads the status itself and skips a player that is not idle or done.
				if m := c.PlayerAt(e.Terminal); m != nil {
					report(s.Deliver(ctx, c, m.Name))
				}
				return false, nil // a terminal not yet bound to a player: its join reloads the ensemble
			default:
				return false, nil
			}
			if closed {
				return true, nil
			}
			everyone()
			return false, nil
		})
		if closed || ctx.Err() != nil {
			return nil
		}
		report(Delivery{Err: fmt.Errorf("events: %v; subscribing again", err)})
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(min(sweep, 5*time.Second)):
		}
	}
}
