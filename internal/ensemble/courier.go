package ensemble

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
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

// Courier delivers posts to the ensemble's players whenever they become idle, done or background, until the ensemble closes or
// ctx ends. It acts on events and also re-checks everyone every sweep (or every Store.Poll, if shorter) and
// after missed events. Each attempt is passed to report, including those that delivered nothing. Couriers may
// run side by side: Deliver moves each cursor with a versioned write, so no post goes in twice.
func (s *Store) Courier(ctx context.Context, ev hc.Events, id, terminal string, sweep time.Duration, report func(Delivery)) error {
	c, err := s.Load(ctx, id)
	if err != nil {
		return err
	}
	if c.Closed {
		return nil
	}
	if terminal != "" {
		_, err = update(ctx, s.Core, activityDoc(id), func(a *activityState, _ bool) error {
			if a.Trackers[terminal] {
				return errStop
			}
			trackers := map[string]bool{terminal: true}
			if terms, ok := s.Core.(hc.Terminals); ok && len(a.Trackers) > 0 {
				live, err := Couriers(ctx, terms, id)
				if err != nil {
					return err
				}
				for _, t := range live {
					if a.Trackers[t.Address] {
						trackers[t.Address] = true
					}
				}
			}
			a.Trackers = trackers
			return nil
		})
		if err != nil && !errors.Is(err, errStop) {
			return fmt.Errorf("enable activity tracking: %w", err)
		}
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
			if err := s.flushReviews(ctx, c); err != nil {
				report(Delivery{Err: err})
			}
		}
	}
	terms, _ := s.Core.(hc.Terminals)
	last := map[string]playerActivity{}
	deliver := func(name string) bool {
		terminal := c.Players[name].Terminal
		if terms == nil || terminal == "" {
			report(s.Deliver(ctx, c, name))
			return true
		}
		t, err := terms.Get(ctx, terminal)
		if err != nil || t.State == "finished" {
			report(s.Deliver(ctx, c, name))
			return true
		}
		if t.Status != nil {
			data, _ := json.Marshal([]any{t.Status.State, t.Status.Msg, t.Status.Progress})
			a := playerActivity{Terminal: terminal, Fingerprint: fmt.Sprintf("%x", sha256.Sum256(data)), ChangedMS: t.StatusMS}
			if last[name] != a {
				if err := s.trackActivity(ctx, id, name, a); err != nil {
					report(Delivery{Player: name, Err: err})
				} else {
					last[name] = a
				}
			}
		}
		if word := t.Status.Word(); !Deliverable(word) {
			report(Delivery{Player: name, Status: word})
			return true
		}
		d := s.Deliver(ctx, c, name)
		report(d)
		if d.Err != nil || d.Busy || d.Posts != 0 {
			return true
		}
		if err := s.dispatchReady(ctx, c, name, t.StatusWord()); err != nil {
			report(Delivery{Player: name, Err: err})
			return true
		}
		return false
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
				if m := c.PlayerAt(e.Terminal); m != nil {
					deliver(m.Name)
				}
				return false, nil // a terminal not yet bound to a player: its join reloads the ensemble
			default:
				return false, nil
			}
			if closed {
				return true, nil
			}
			busy := make(map[string]bool)
			for _, n := range c.PlayerNames() {
				busy[n] = deliver(n)
			}
			if e.Type == "sweep" || e.Type == "subscribed" {
				s.resumeStalled(ctx, c, report, busy)
			}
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

// Legacy couriers rewrite the cursor document and drop fields they do not recognize.
type activityState struct {
	Trackers map[string]bool           `json:"trackers"`
	Activity map[string]playerActivity `json:"activity,omitempty"`
}

func (a activityState) active(live []hc.Terminal) bool {
	for _, t := range live {
		if a.Trackers[t.Address] {
			return true
		}
	}
	return false
}

func (s *Store) ActivityTracking(ctx context.Context, id string, live []hc.Terminal) (bool, error) {
	a, _, err := get[activityState](ctx, s.Core, activityDoc(id))
	return a.active(live), err
}

func (s *Store) activity(ctx context.Context, terms hc.Terminals, id string) (activityState, bool, error) {
	a, _, err := get[activityState](ctx, s.Core, activityDoc(id))
	if err != nil || len(a.Trackers) == 0 {
		return a, false, err
	}
	live, err := Couriers(ctx, terms, id)
	return a, a.active(live), err
}

type playerActivity struct {
	Terminal    string `json:"terminal"`
	Fingerprint string `json:"fingerprint"`
	ChangedMS   int64  `json:"changed_ms"`
}

func (s *Store) trackActivity(ctx context.Context, id, name string, a playerActivity) error {
	observed := s.now().UnixMilli()
	_, err := update(ctx, s.Core, activityDoc(id), func(cur *activityState, _ bool) error {
		old := cur.Activity[name]
		next := a
		if old.Terminal == a.Terminal {
			if old.Fingerprint == a.Fingerprint && old.ChangedMS >= a.ChangedMS {
				return errStop
			}
			// The core timestamps state changes only. A new message or progress needs our clock.
			if a.ChangedMS <= old.ChangedMS {
				next.ChangedMS = max(old.ChangedMS, observed)
			}
		}
		if cur.Activity == nil {
			cur.Activity = map[string]playerActivity{}
		}
		cur.Activity[name] = next
		return nil
	})
	if errors.Is(err, errStop) {
		return nil
	}
	return err
}
