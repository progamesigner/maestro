package ensemble

import (
	"context"
	"fmt"
	"slices"
	"strings"
)

// mayGive reports whether who may give task t to to.
func mayGive(c *Ensemble, t *Task, who, to string) error {
	if who != c.Conductor && who != You {
		return fmt.Errorf("only the conductor (%s) or you can give a task", c.Conductor)
	}
	if !c.isPlayer(to) {
		return fmt.Errorf("%s is not in the ensemble; players: %s", to, strings.Join(c.PlayerNames(), ", "))
	}
	if t.State == Done {
		return fmt.Errorf("task #%d is done; reopen it first", t.ID)
	}
	return c.checkDependencies(t.Dependencies, true)
}

// mayReopen reports whether who may reopen task t: its owner, the conductor, you, or a readonly player (a reviewer).
func mayReopen(c *Ensemble, t *Task, who string) error {
	if t.State != Done {
		return fmt.Errorf("task #%d is %s, not done", t.ID, t.State)
	}
	if m := c.Players[who]; who != t.Owner && who != c.Conductor && who != You && (m == nil || m.Mode != Readonly) {
		return fmt.Errorf("task #%d is %s's; only %s, the conductor (%s), you or a readonly player can reopen it", t.ID, t.Owner, t.Owner, c.Conductor)
	}
	for _, other := range c.Tasks {
		if other.State != Open && slices.Contains(other.Dependencies, t.ID) {
			return fmt.Errorf("task #%d depends on #%d; return #%d to open first", other.ID, t.ID, other.ID)
		}
	}
	if err := c.checkDependencies(t.Dependencies, true); err != nil {
		return err
	}
	return c.taskRoom() // a reopened task is open again, so it counts against the cap
}

// GiveTask claims task n for to, open or claimed by someone else. Only the conductor or You may give a task.
// It returns the task as written, its previous owner ("" if it was open) and the ensemble as written.
func (s *Store) GiveTask(ctx context.Context, id string, n int, by, to string) (Task, string, *Ensemble, error) {
	var prev string
	t, c, err := s.changeTask(ctx, id, n, func(c *Ensemble, t *Task) error {
		if err := mayGive(c, t, by, to); err != nil {
			return err
		}
		c.clearRoute(t)
		prev = t.Owner
		if prev == to {
			prev = ""
		}
		t.Owner, t.State = to, Claimed
		return nil
	})
	return t, prev, c, err
}

// ReopenTask moves a done task back to its owner, with note as the reason.
func (s *Store) ReopenTask(ctx context.Context, id string, n int, by, note string) (Task, *Ensemble, error) {
	note = strings.TrimSpace(Clean(note))
	if err := capped("the note", note, MaxNote); err != nil {
		return Task{}, nil, err
	}
	return s.changeTask(ctx, id, n, func(c *Ensemble, t *Task) error {
		if err := mayReopen(c, t, by); err != nil {
			return err
		}
		c.clearRoute(t)
		t.State, t.Note = Claimed, note
		if t.Owner == "" {
			t.State = Open
		}
		return nil
	})
}

// GiveNotice is the post that tells the new owner, the previous one and the conductor; "" when that is only by.
func GiveNotice(c *Ensemble, t Task, prev, by string) string {
	text := fmt.Sprintf("task #%d is %s's now", t.ID, t.Owner)
	if prev != "" {
		text += fmt.Sprintf(" (was %s's)", prev)
	}
	return mention(by, text+": "+t.Summary(), t.Owner, prev, c.Conductor)
}

// ReopenNotice is the post that tells the owner and the conductor that a task is back, and why.
func ReopenNotice(c *Ensemble, t Task, by string) string {
	why := t.Note
	if why == "" {
		why = t.Summary()
	}
	return mention(by, fmt.Sprintf("task #%d reopened: %s", t.ID, why), t.Owner, c.Conductor)
}

// mention prefixes text with @name for each distinct name other than by, or returns "" when none is left.
func mention(by, text string, names ...string) string {
	var to []string
	for _, n := range names {
		if n != "" && n != by && !slices.Contains(to, n) {
			to = append(to, n)
		}
	}
	if len(to) == 0 {
		return ""
	}
	return "@" + strings.Join(to, " @") + " " + text
}
