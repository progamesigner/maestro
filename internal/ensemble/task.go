package ensemble

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Task states.
const (
	Open    = "open"
	Claimed = "claimed"
	Done    = "done"
)

// Task is one piece of work on the ensemble's list. Owner is a player name, You, or "" while it is open.
type Task struct {
	ID      int       `json:"id"`
	Title   string    `json:"title"`
	Owner   string    `json:"owner"`
	State   string    `json:"state"`
	Note    string    `json:"note"`
	Created time.Time `json:"created"`
	Updated time.Time `json:"updated"`
}

// Task returns the task with id n.
func (c *Ensemble) Task(n int) *Task {
	for i := range c.Tasks {
		if c.Tasks[i].ID == n {
			return &c.Tasks[i]
		}
	}
	return nil
}

// TaskOf returns the lowest-numbered task that player has claimed.
func (c *Ensemble) TaskOf(player string) *Task {
	for i := range c.Tasks {
		if t := &c.Tasks[i]; t.State == Claimed && t.Owner == player {
			return t
		}
	}
	return nil
}

func (c *Ensemble) isPlayer(name string) bool { return name == You || c.Players[name] != nil }

// AddTask puts a task on the list. A non-empty to claims it for that player at once.
func (s *Store) AddTask(ctx context.Context, id, by, title, to string) (Task, error) {
	title = strings.TrimSpace(Flat(title))
	if title == "" {
		return Task{}, errors.New("a task needs a title")
	}
	if err := capped("the task title", title, MaxTaskTitle); err != nil {
		return Task{}, err
	}
	now := s.now()
	var t Task
	_, err := s.change(ctx, id, func(c *Ensemble) error {
		if !c.isPlayer(by) {
			return fmt.Errorf("%s is not in the ensemble", by)
		}
		if to != "" && !c.isPlayer(to) {
			return fmt.Errorf("%s is not in the ensemble; players: %s", to, strings.Join(c.PlayerNames(), ", "))
		}
		if err := c.taskRoom(); err != nil {
			return err
		}
		c.NextTask = max(c.NextTask, len(c.Tasks)) + 1
		t = Task{ID: c.NextTask, Title: title, State: Open, Created: now, Updated: now}
		if to != "" {
			t.Owner, t.State = to, Claimed
		}
		c.Tasks = append(c.Tasks, t)
		c.pruneDone(t.ID)
		return nil
	})
	return t, err
}

// changeTask applies fn to task n under a versioned write and returns the task as written. When fn returns
// errStop nothing changes and there is no error.
func (s *Store) changeTask(ctx context.Context, id string, n int, fn func(c *Ensemble, t *Task) error) (Task, *Ensemble, error) {
	var out Task
	c, err := s.change(ctx, id, func(c *Ensemble) error {
		t := c.Task(n)
		if t == nil {
			return fmt.Errorf("no task #%d", n)
		}
		if err := fn(c, t); err != nil {
			out = *t
			return err
		}
		t.Updated = s.now()
		out = *t
		c.pruneDone(n) // last: it may move t
		return nil
	})
	if errors.Is(err, errStop) {
		err = nil
	}
	return out, &c, err
}

// mayRelease reports whether who may finish or drop a task someone has claimed.
func mayRelease(c *Ensemble, t *Task, who string) error {
	if t.State == Claimed && who != t.Owner && who != c.Conductor && who != You {
		return fmt.Errorf("task #%d belongs to %s; only %s, the conductor (%s) or you can change it", t.ID, t.Owner, t.Owner, c.Conductor)
	}
	return nil
}

// ClaimTask gives an open task to who.
func (s *Store) ClaimTask(ctx context.Context, id string, n int, who string) (Task, error) {
	t, _, err := s.changeTask(ctx, id, n, func(c *Ensemble, t *Task) error {
		if !c.isPlayer(who) {
			return fmt.Errorf("%s is not in the ensemble", who)
		}
		switch {
		case t.State == Done:
			return fmt.Errorf("task #%d is already done", n)
		case t.State == Claimed && t.Owner == who:
			return errStop
		case t.State == Claimed:
			return fmt.Errorf("%s has claimed task #%d", t.Owner, n)
		}
		t.Owner, t.State = who, Claimed
		return nil
	})
	return t, err
}

// FinishTask marks a task done. Only its owner, the conductor or You may finish a claimed task.
// It returns the ensemble as written, so the caller can tell the conductor.
func (s *Store) FinishTask(ctx context.Context, id string, n int, who, note string) (Task, *Ensemble, error) {
	note = strings.TrimSpace(Clean(note))
	if err := capped("the note", note, MaxNote); err != nil {
		return Task{}, nil, err
	}
	return s.changeTask(ctx, id, n, func(c *Ensemble, t *Task) error {
		if t.State == Done {
			return fmt.Errorf("task #%d is already done", n)
		}
		if err := mayRelease(c, t, who); err != nil {
			return err
		}
		if t.Owner == "" {
			t.Owner = who
		}
		t.State, t.Note = Done, note
		return nil
	})
}

// DropTask puts a claimed task back on the open list. Only its owner, the conductor or You may drop it.
func (s *Store) DropTask(ctx context.Context, id string, n int, who string) (Task, error) {
	t, _, err := s.changeTask(ctx, id, n, func(c *Ensemble, t *Task) error {
		if t.State != Claimed {
			return fmt.Errorf("task #%d is %s, not claimed", n, t.State)
		}
		if err := mayRelease(c, t, who); err != nil {
			return err
		}
		t.Owner, t.State = "", Open
		return nil
	})
	return t, err
}
