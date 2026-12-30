package ensemble

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/progamesigner/maestro/internal/hc"
)

// The token distinguishes a later route to the same seat, even under a frozen clock.
type dispatch struct {
	Name     string    `json:"name"`
	Terminal string    `json:"terminal"`
	Agent    string    `json:"agent"`
	Joined   time.Time `json:"joined"`
	Token    string    `json:"token"`
	Pending  bool      `json:"pending,omitempty"`
}

func (d dispatch) matches(m *Player) bool {
	return m != nil && m.Starting == nil && d.Token != "" && d.Name == m.Name &&
		d.Terminal != "" && d.Terminal == m.Terminal && d.Agent != "" && d.Agent == m.Agent && d.Joined.Equal(m.Joined)
}

func (c *Ensemble) clearRoute(t *Task) {
	t.AutoTo, t.ResumeAttempted = "", false
	delete(c.Dispatches, t.ID)
}

// RouteTask pins automatic assignment to the current seat. An empty name cancels it.
func (s *Store) RouteTask(ctx context.Context, id string, n int, by, to string) (Task, error) {
	var pin dispatch
	t, _, err := s.changeTask(ctx, id, n, func(c *Ensemble, t *Task) error {
		if c.Closed {
			return errors.New("the ensemble is closed")
		}
		if by != You && by != c.Conductor {
			return fmt.Errorf("only the conductor (%s) or you can route a task", c.Conductor)
		}
		if t.State != Open {
			return fmt.Errorf("task #%d is not open", n)
		}
		if to == "" {
			c.clearRoute(t)
			return nil
		}
		if strings.TrimSpace(strings.Join(t.Acceptance, "")) == "" {
			return fmt.Errorf("task #%d needs acceptance criteria; create a task with --accept", n)
		}
		m := c.Players[to]
		if to == You || m == nil || m.Starting != nil || m.Terminal == "" || strings.TrimSpace(m.Agent) == "" {
			return fmt.Errorf("%q must be an agent with a terminal in this ensemble", to)
		}
		if t.Reviewer == to {
			return fmt.Errorf("%s reviews task #%d and cannot own it", to, n)
		}
		if pin.Token == "" {
			pin = dispatch{Name: to, Terminal: m.Terminal, Agent: m.Agent, Joined: m.Joined, Token: holderID()}
		}
		if !pin.matches(m) {
			return fmt.Errorf("%s changed while routing task #%d; check baton status", to, n)
		}
		if c.Dispatches == nil {
			c.Dispatches = map[int]dispatch{}
		}
		c.Dispatches[n] = pin
		t.AutoTo = to
		return nil
	})
	return t, err
}

func (c *Ensemble) readyFor(t *Task, d dispatch) bool {
	if c.Closed || t == nil || c.Dispatches[t.ID] != d || !d.matches(c.Players[d.Name]) ||
		t.Reviewer == d.Name || len(t.Acceptance) == 0 || c.checkDependencies(t.Dependencies, true) != nil {
		return false
	}
	if d.Pending {
		return t.State == Claimed && t.Owner == d.Name
	}
	return t.State == Open && t.AutoTo == d.Name && c.TaskOf(d.Name) == nil
}

func (s *Store) dispatchReady(ctx context.Context, c *Ensemble, name, status string) error {
	if len(c.Dispatches) == 0 || (status != "idle" && status != "done") {
		return nil
	}
	for i := range c.Tasks {
		t := &c.Tasks[i]
		d := c.Dispatches[t.ID]
		if d.Name != name || !c.readyFor(t, d) {
			continue
		}
		n := t.ID
		return s.withDeliveryClaim(ctx, c.ID, name, func(_ *Ensemble) error {
			if !d.Pending {
				_, err := s.change(ctx, c.ID, func(latest *Ensemble) error {
					task := latest.Task(n)
					if !latest.readyFor(task, d) || !s.verified(ctx, c.ID, name, d.Terminal, status) {
						return errStop
					}
					old := *task
					task.Owner, task.State, task.AutoTo, task.Updated = name, Claimed, "", s.now()
					if err := latest.checkReviewTransition(old, task); err != nil {
						return err
					}
					pending := d
					pending.Pending = true
					latest.Dispatches[n] = pending
					return nil
				})
				if err != nil {
					return err
				}
				d.Pending = true
			}
			latest, err := s.Load(ctx, c.ID)
			if err != nil {
				return err
			}
			task := latest.Task(n)
			if !latest.readyFor(task, d) || !s.verified(ctx, c.ID, name, d.Terminal, status) {
				return errStop
			}
			if err := s.send(ctx, d.Terminal, TaskNotice(name, n, task.Summary()), status); err != nil {
				return err
			}
			_, err = s.change(ctx, c.ID, func(latest *Ensemble) error {
				if latest.Dispatches[n] != d {
					return errStop
				}
				sent := d
				sent.Pending = false
				latest.Dispatches[n] = sent
				return nil
			})
			return err
		})
	}
	return nil
}

func (s *Store) verified(ctx context.Context, id, name, terminal, status string) bool {
	terms, ok := s.Core.(hc.Terminals)
	if !ok || terminal == "" || (status != "idle" && status != "done") {
		return false
	}
	t, err := terms.Get(ctx, terminal)
	return err == nil && t.Address == terminal && t.State == "live" && t.StatusWord() == status &&
		t.Labels[LabelEnsemble] == id && t.Labels[LabelPlayer] == name
}

func (s *Store) sendReady(ctx context.Context, id, name, terminal, status string, prepare func(*Ensemble) string) (bool, error) {
	sent := false
	err := s.withDeliveryClaim(ctx, id, name, func(c *Ensemble) error {
		if c.Closed || !s.verified(ctx, id, name, terminal, status) {
			return errStop
		}
		text := prepare(c)
		if text == "" || !s.verified(ctx, id, name, terminal, status) {
			return errStop
		}
		err := s.send(ctx, terminal, text, status)
		sent = err == nil
		return err
	})
	return sent, err
}

// Share Deliver's lock and give queued posts priority over automatic work.
func (s *Store) withDeliveryClaim(ctx context.Context, id, name string, fn func(*Ensemble) error) error {
	me := holderID()
	cur, err := update(ctx, s.Core, cursorDoc(id), func(cur *cursorState, _ bool) error {
		now := s.now()
		if now.Before(cur.Claims[name].Until) {
			return errStop
		}
		cur.setClaim(name, claim{Holder: me, Until: now.Add(claimFor)})
		return nil
	})
	if errors.Is(err, errStop) {
		return nil
	}
	if err != nil {
		return err
	}
	defer s.release(ctx, id, name, me)
	c, err := s.Load(ctx, id)
	if err != nil {
		return err
	}
	posts, err := s.Posts(ctx, c, cur.At[name])
	if err != nil {
		return err
	}
	for _, p := range posts {
		if p.Addressed(name) {
			return nil
		}
	}
	if err := fn(c); !errors.Is(err, errStop) {
		return err
	}
	return nil
}
