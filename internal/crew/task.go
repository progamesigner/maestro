package crew

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Task states.
const (
	Open    = "open"
	Claimed = "claimed"
	Done    = "done"
)

// Task is one piece of work on the crew's list. Owner is a member name, You, or "" while it is open.
type Task struct {
	ID      int       `json:"id"`
	Title   string    `json:"title"`
	Owner   string    `json:"owner"`
	State   string    `json:"state"`
	Note    string    `json:"note"`
	Created time.Time `json:"created"`
	Updated time.Time `json:"updated"`
	Op      string    `json:"op,omitempty"`      // member#n for a task added from a remote outbox
	LastOp  string    `json:"last_op,omitempty"` // the last remote op that claimed, finished or dropped it
}

// Task returns the task with id n.
func (c *Crew) Task(n int) *Task {
	for i := range c.Tasks {
		if c.Tasks[i].ID == n {
			return &c.Tasks[i]
		}
	}
	return nil
}

// TaskOf returns the lowest-numbered task that member has claimed.
func (c *Crew) TaskOf(member string) *Task {
	for i := range c.Tasks {
		if t := &c.Tasks[i]; t.State == Claimed && t.Owner == member {
			return t
		}
	}
	return nil
}

func (c *Crew) isMember(name string) bool { return name == You || c.Members[name] != nil }

// AddTask puts a task on the list. A non-empty to claims it for that member at once.
func (s *Store) AddTask(ctx context.Context, id, by, title, to string) (Task, error) {
	return s.addTask(ctx, id, by, title, to, "")
}

func (s *Store) addTask(ctx context.Context, id, by, title, to, op string) (Task, error) {
	title = strings.TrimSpace(Flat(title))
	if title == "" {
		return Task{}, refuse(errors.New("a task needs a title"))
	}
	if err := capped("the task title", title, MaxTaskTitle); err != nil {
		return Task{}, err
	}
	now := s.now()
	var t Task
	_, err := update(ctx, s.Core, crewDoc(id), func(c *Crew, exists bool) error {
		if !exists {
			return fmt.Errorf("no crew %s on this core", id)
		}
		if i := slices.IndexFunc(c.Tasks, func(t Task) bool { return op != "" && t.Op == op }); i >= 0 {
			t = c.Tasks[i] // added already, before a crash or by a racing drainer
			return errStop
		}
		if !c.isMember(by) {
			return refuse(fmt.Errorf("%s is not in the crew", by))
		}
		if to != "" && !c.isMember(to) {
			return refuse(fmt.Errorf("%s is not in the crew; members: %s", to, strings.Join(c.MemberNames(), ", ")))
		}
		if err := c.taskRoom(); err != nil {
			return err
		}
		c.NextTask = max(c.NextTask, len(c.Tasks)) + 1
		t = Task{ID: c.NextTask, Title: title, State: Open, Created: now, Updated: now, Op: op}
		if to != "" {
			t.Owner, t.State = to, Claimed
		}
		c.Tasks = append(c.Tasks, t)
		c.pruneDone(t.ID)
		return nil
	})
	if errors.Is(err, errStop) {
		err = nil
	}
	return t, err
}

// changeTask applies fn to task n under a versioned write and returns the task as written. A non-empty op is a
// remote op's key: it is stored on the task, and when the task already carries it the change is skipped.
func (s *Store) changeTask(ctx context.Context, id string, n int, op string, fn func(c *Crew, t *Task) error) (Task, *Crew, error) {
	var out Task
	c, err := update(ctx, s.Core, crewDoc(id), func(c *Crew, exists bool) error {
		if !exists {
			return fmt.Errorf("no crew %s on this core", id)
		}
		t := c.Task(n)
		if t == nil {
			return refuse(fmt.Errorf("no task #%d", n))
		}
		if op != "" && t.LastOp == op {
			out = *t
			return errStop // applied before a crash, or by a racing drainer
		}
		if err := fn(c, t); err != nil {
			out = *t
			return err
		}
		t.Updated = s.now()
		if op != "" {
			t.LastOp = op
		}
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
func mayRelease(c *Crew, t *Task, who string) error {
	if t.State == Claimed && who != t.Owner && who != c.Lead && who != You {
		return refuse(fmt.Errorf("task #%d belongs to %s; only %s, the lead (%s) or you can change it", t.ID, t.Owner, t.Owner, c.Lead))
	}
	return nil
}

// ClaimTask gives an open task to who.
func (s *Store) ClaimTask(ctx context.Context, id string, n int, who string) (Task, error) {
	return s.claimTask(ctx, id, n, who, "")
}

func (s *Store) claimTask(ctx context.Context, id string, n int, who, op string) (Task, error) {
	t, _, err := s.changeTask(ctx, id, n, op, func(c *Crew, t *Task) error {
		if !c.isMember(who) {
			return refuse(fmt.Errorf("%s is not in the crew", who))
		}
		switch {
		case t.State == Done:
			return refuse(fmt.Errorf("task #%d is already done", n))
		case t.State == Claimed && t.Owner == who:
			return errStop
		case t.State == Claimed:
			return refuse(fmt.Errorf("%s has claimed task #%d", t.Owner, n))
		}
		t.Owner, t.State = who, Claimed
		return nil
	})
	return t, err
}

// FinishTask marks a task done. Only its owner, the lead or You may finish a claimed task.
// It returns the crew as written, so the caller can tell the lead.
func (s *Store) FinishTask(ctx context.Context, id string, n int, who, note string) (Task, *Crew, error) {
	return s.finishTask(ctx, id, n, who, note, "")
}

func (s *Store) finishTask(ctx context.Context, id string, n int, who, note, op string) (Task, *Crew, error) {
	note = strings.TrimSpace(Clean(note))
	if err := capped("the note", note, MaxNote); err != nil {
		return Task{}, nil, err
	}
	return s.changeTask(ctx, id, n, op, func(c *Crew, t *Task) error {
		if t.State == Done {
			return refuse(fmt.Errorf("task #%d is already done", n))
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

// DropTask puts a claimed task back on the open list. Only its owner, the lead or You may drop it.
func (s *Store) DropTask(ctx context.Context, id string, n int, who string) (Task, error) {
	return s.dropTask(ctx, id, n, who, "")
}

func (s *Store) dropTask(ctx context.Context, id string, n int, who, op string) (Task, error) {
	t, _, err := s.changeTask(ctx, id, n, op, func(c *Crew, t *Task) error {
		if t.State != Claimed {
			return refuse(fmt.Errorf("task #%d is %s, not claimed", n, t.State))
		}
		if err := mayRelease(c, t, who); err != nil {
			return err
		}
		t.Owner, t.State = "", Open
		return nil
	})
	return t, err
}
