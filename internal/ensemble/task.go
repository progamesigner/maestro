package ensemble

import (
	"context"
	"errors"
	"fmt"
	"regexp"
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

// TaskOptions holds the links and acceptance criteria supplied at creation.
type TaskOptions struct {
	Key          string   `json:"key,omitempty"`
	Dependencies []int    `json:"dependencies,omitempty"`
	Parent       int      `json:"parent,omitempty"`
	Acceptance   []string `json:"acceptance,omitempty"`
}

// Task is one piece of work on the ensemble's list. Owner is a player name, You, or "" while it is open.
type Task struct {
	ID              int       `json:"id"`
	Title           string    `json:"title"`
	Owner           string    `json:"owner"`
	State           string    `json:"state"`
	Note            string    `json:"note"`
	Created         time.Time `json:"created"`
	Updated         time.Time `json:"updated"`
	AutoTo          string    `json:"auto_to,omitempty"`
	ResumeAttempted bool      `json:"resume_attempted,omitempty"`
	TaskOptions
	ReviewFields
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
	return s.AddTaskWithOptions(ctx, id, by, title, to, TaskOptions{})
}

var taskKey = regexp.MustCompile(`^[a-zA-Z0-9._:-]{1,128}$`)

// AddTaskWithOptions checks references on every write attempt.
func (s *Store) AddTaskWithOptions(ctx context.Context, id, by, title, to string, opts TaskOptions) (Task, error) {
	plan, err := newTask(title, to, opts, s.now())
	if err != nil {
		return Task{}, err
	}
	var t Task
	_, err = s.change(ctx, id, func(c *Ensemble) error {
		if !c.isPlayer(by) {
			return fmt.Errorf("%s is not in the ensemble", by)
		}
		if to != "" && !c.isPlayer(to) {
			return fmt.Errorf("%s is not in the ensemble; players: %s", to, strings.Join(c.PlayerNames(), ", "))
		}
		var err error
		t, err = c.addTask(plan)
		if err != nil {
			return err
		}
		return c.checkTaskBudget(t.ID)
	})
	if errors.Is(err, errStop) {
		return t, nil
	}
	return t, err
}

func newTask(title, to string, opts TaskOptions, now time.Time) (Task, error) {
	if opts.Key != "" && (!taskKey.MatchString(opts.Key) || to != "") {
		return Task{}, errors.New("use a 1–128 character key (letters, digits, . _ : -) without --to")
	}
	title = strings.TrimSpace(Flat(title))
	if title == "" {
		return Task{}, errors.New("a task needs a title")
	}
	if err := capped("the task title", title, MaxTaskTitle); err != nil {
		return Task{}, err
	}
	opts.Acceptance = slices.Clone(opts.Acceptance)
	for i, text := range opts.Acceptance {
		text = strings.TrimSpace(Flat(text))
		if text == "" {
			return Task{}, errors.New("an acceptance criterion needs text")
		}
		opts.Acceptance[i] = text
	}
	if err := capped("the acceptance criteria", strings.Join(opts.Acceptance, "\n"), MaxNote); err != nil {
		return Task{}, err
	}
	t := Task{TaskOptions: opts, Title: title, State: Open, Created: now, Updated: now}
	if to != "" {
		t.Owner, t.State = to, Claimed
	}
	return t, nil
}

func (c *Ensemble) addTask(t Task) (Task, error) {
	opts := t.TaskOptions
	if opts.Key != "" {
		for _, old := range c.Tasks {
			if old.Key != opts.Key {
				continue
			}
			if old.Title != t.Title || old.Parent != opts.Parent || !slices.Equal(old.Dependencies, opts.Dependencies) || !slices.Equal(old.Acceptance, opts.Acceptance) {
				return Task{}, fmt.Errorf("key %q belongs to task #%d with a different plan", opts.Key, old.ID)
			}
			return old, errStop
		}
	}
	if err := c.taskRoom(); err != nil {
		return Task{}, err
	}
	if opts.Parent != 0 && c.Task(opts.Parent) == nil {
		return Task{}, fmt.Errorf("no parent task #%d", opts.Parent)
	}
	if err := c.checkDependencies(opts.Dependencies, t.Owner != ""); err != nil {
		return Task{}, err
	}
	c.NextTask = max(c.NextTask, len(c.Tasks)) + 1
	t.ID = c.NextTask
	c.Tasks = append(c.Tasks, t)
	return t, nil
}

func (c *Ensemble) checkTaskBudget(keep int) error {
	if c.pruneDone(keep) > TaskBudget {
		return errors.New("tasks exceed the storage limit; finish outstanding tasks or use fewer links")
	}
	return nil
}

func (c *Ensemble) checkDependencies(ids []int, requireDone bool) error {
	for _, id := range ids {
		dep := c.Task(id)
		if dep == nil {
			return fmt.Errorf("no prerequisite task #%d", id)
		}
		if requireDone && dep.State != Done {
			return fmt.Errorf("finish task #%d first", id)
		}
	}
	return nil
}

// Summary includes the criteria in task lists and assignment notices.
func (t Task) Summary() string {
	text := Flat(t.Title)
	if len(t.Acceptance) > 0 {
		text += " (acceptance: " + Flat(strings.Join(t.Acceptance, "; ")) + ")"
	}
	return text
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
		old := *t
		if err := fn(c, t); err != nil {
			out = *t
			return err
		}
		if err := c.checkReviewTransition(old, t); err != nil {
			return err
		}
		t.Updated = s.now()
		out = *t
		// Leave room for assignments even when JSON escaping expands pinned notes sixfold.
		size := c.pruneDone(n)
		if size > TaskBudget+MaxOpenTasks*MaxNote && out.Reviewer != "" && out.ReviewFields != old.ReviewFields {
			return errors.New("review exceeds the storage limit; post details with baton cue and retry with a shorter note")
		}
		if size > TaskBudget+MaxOpenTasks*MaxNote && out.Note != "" && out.Note != old.Note {
			return errors.New("linked tasks are near the storage limit; post details with baton cue and retry with a shorter note or none")
		}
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
		if err := c.checkDependencies(t.Dependencies, true); err != nil {
			return err
		}
		c.clearRoute(t)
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
		if err := c.checkDependencies(t.Dependencies, true); err != nil {
			return err
		}
		c.clearRoute(t)
		if t.Reviewer != "" {
			return t.submitReview(who, note)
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
		c.clearRoute(t)
		t.Owner, t.State = "", Open
		return nil
	})
	return t, err
}
