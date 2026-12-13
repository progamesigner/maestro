package crew

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/progamesigner/maestro/internal/hc"
)

// LabelKind marks a crew terminal that is not a member, such as the courier. Members carry LabelRole instead,
// so a member whose role is "courier" is never mistaken for one.
const LabelKind = "maestro.kind"

// CourierName is the terminal name of a crew's courier.
func CourierName(id string) string { return "maestro-" + id + "-courier" }

// Loops keep the hub's side of remote members going until their ctx ends: Drain collects one member's outbox,
// Mirror keeps one machine's copy of the crew current. A nil one runs the Store's DrainLoop or MirrorLoop.
type Loops struct {
	Drain  func(ctx context.Context, c *Crew, m Member)
	Mirror func(ctx context.Context, c *Crew, machine string)
}

// Couriers lists the live courier terminals of a crew.
func Couriers(ctx context.Context, t hc.Terminals, id string) ([]hc.Terminal, error) {
	all, err := t.List(ctx, map[string]string{LabelCrew: id, LabelKind: "courier"})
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

// Courier delivers posts to the crew's members whenever they become idle or done, until the crew closes or
// ctx ends. It acts on events and also re-checks everyone every sweep (or every Store.Poll, if shorter) and
// after missed events. Each attempt is passed to report, including those that delivered nothing. Couriers may
// run side by side: Deliver moves each cursor with a versioned write, so no post goes in twice.
//
// On the hub it also runs loops.Drain for each member on another machine and loops.Mirror for each such
// machine, starts and stops them as members join, leave or move, and returns only once they have stopped.
func (s *Store) Courier(ctx context.Context, ev hc.Events, id string, sweep time.Duration, report func(Delivery), loops Loops) error {
	c, err := s.Load(ctx, id)
	if err != nil {
		return err
	}
	if c.Closed {
		return nil
	}
	if loops.Drain == nil {
		loops.Drain = func(ctx context.Context, c *Crew, m Member) { s.DrainLoop(ctx, c, MachineOf(m.Terminal), m.Name) }
	}
	if loops.Mirror == nil {
		loops.Mirror = s.MirrorLoop
	}
	var wg sync.WaitGroup
	pulls := map[string]context.CancelFunc{} // "drain member@machine baton" or "mirror machine" → stops it
	defer func() {
		for _, stop := range pulls {
			stop()
		}
		wg.Wait()
	}()
	start := func(key string, want map[string]bool, run func(context.Context)) {
		want[key] = true
		if pulls[key] == nil {
			pctx, stop := context.WithCancel(ctx)
			pulls[key] = stop
			wg.Go(func() { run(pctx) })
		}
	}
	syncPulls := func() {
		want, c := map[string]bool{}, c // a loop keeps the crew it started with; reload replaces c
		for _, m := range s.RemoteMembers(c) {
			machine := MachineOf(m.Terminal)
			start("drain "+m.Name+"@"+machine+" "+m.Baton, want, func(ctx context.Context) { loops.Drain(ctx, c, *m) })
			start("mirror "+machine, want, func(ctx context.Context) { loops.Mirror(ctx, c, machine) })
		}
		for key, stop := range pulls {
			if !want[key] {
				stop()
				delete(pulls, key)
			}
		}
	}
	syncPulls()
	closed := false
	reload := func() {
		got, ok, err := get[Crew](ctx, s.Core, crewDoc(id))
		switch {
		case err != nil:
			report(Delivery{Err: fmt.Errorf("read crew %s: %w", id, err)}) // keep the crew we had
		case !ok || got.Closed:
			closed = true
		default:
			c = &got
			syncPulls()
		}
	}
	everyone := func() {
		for _, n := range c.MemberNames() {
			report(s.Deliver(ctx, c, n))
		}
	}
	if s.Poll > 0 {
		sweep = min(sweep, s.Poll)
	}
	w := hc.Watch{Docs: []string{crewDoc(id) + "*"}, Labels: map[string]string{LabelCrew: id}}
	for {
		err := follow(ctx, ev, w, sweep, func(e hc.Event) (bool, error) {
			switch e.Type {
			case "subscribed", "missed", "sweep":
				reload()
			case "doc":
				switch name := e.DocName(); {
				case name == crewDoc(id):
					reload()
				case strings.HasPrefix(name, crewDoc(id)+"-log-"):
				default:
					return false, nil // cursors, attachments: nothing new to deliver
				}
			case "status":
				// Deliver reads the status itself and skips a member that is not idle or done.
				if m := c.MemberAt(e.Terminal); m != nil {
					report(s.Deliver(ctx, c, m.Name))
				}
				return false, nil // a terminal not yet bound to a member: its join reloads the crew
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
