package crew

import (
	"context"
	"fmt"
	"slices"
	"strings"
)

// Remote ops for giving and reopening a task.
const (
	OpTaskGive   = "task-give"
	OpTaskReopen = "task-reopen"
)

// mayGive reports whether who may give task t to to.
func mayGive(c *Crew, t *Task, who, to string) error {
	if who != c.Lead && who != You {
		return fmt.Errorf("only the lead (%s) or you can give a task", c.Lead)
	}
	if !c.isMember(to) {
		return fmt.Errorf("%s is not in the crew; members: %s", to, strings.Join(c.MemberNames(), ", "))
	}
	if t.State == Done {
		return fmt.Errorf("task #%d is done; reopen it first", t.ID)
	}
	return nil
}

// mayReopen reports whether who may reopen task t: its owner, the lead, you, or a readonly member (a reviewer).
func mayReopen(c *Crew, t *Task, who string) error {
	if t.State != Done {
		return fmt.Errorf("task #%d is %s, not done", t.ID, t.State)
	}
	if m := c.Members[who]; who != t.Owner && who != c.Lead && who != You && (m == nil || m.Mode != Readonly) {
		return fmt.Errorf("task #%d is %s's; only %s, the lead (%s), you or a readonly member can reopen it", t.ID, t.Owner, t.Owner, c.Lead)
	}
	return c.taskRoom() // a reopened task is open again, so it counts against the cap
}

// GiveTask claims task n for to, open or claimed by someone else. Only the lead or You may give a task.
// It returns the task as written, its previous owner ("" if it was open) and the crew as written.
func (s *Store) GiveTask(ctx context.Context, id string, n int, by, to string) (Task, string, *Crew, error) {
	return s.giveTask(ctx, id, n, by, to, "")
}

func (s *Store) giveTask(ctx context.Context, id string, n int, by, to, op string) (Task, string, *Crew, error) {
	var prev string
	t, c, err := s.changeTask(ctx, id, n, op, func(c *Crew, t *Task) error {
		if err := mayGive(c, t, by, to); err != nil {
			return err
		}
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
func (s *Store) ReopenTask(ctx context.Context, id string, n int, by, note string) (Task, *Crew, error) {
	return s.reopenTask(ctx, id, n, by, note, "")
}

func (s *Store) reopenTask(ctx context.Context, id string, n int, by, note, op string) (Task, *Crew, error) {
	note = strings.TrimSpace(Clean(note))
	if err := capped("the note", note, MaxNote); err != nil {
		return Task{}, nil, err
	}
	return s.changeTask(ctx, id, n, op, func(c *Crew, t *Task) error {
		if err := mayReopen(c, t, by); err != nil {
			return err
		}
		t.State, t.Note = Claimed, note
		if t.Owner == "" {
			t.State = Open
		}
		return nil
	})
}

// GiveNotice is the post that tells the new owner, the previous one and the lead; "" when that is only by.
func GiveNotice(c *Crew, t Task, prev, by string) string {
	text := fmt.Sprintf("task #%d is %s's now", t.ID, t.Owner)
	if prev != "" {
		text += fmt.Sprintf(" (was %s's)", prev)
	}
	return mention(by, text+": "+t.Title, t.Owner, prev, c.Lead)
}

// ReopenNotice is the post that tells the owner and the lead that a task is back, and why.
func ReopenNotice(c *Crew, t Task, by string) string {
	why := t.Note
	if why == "" {
		why = t.Title
	}
	return mention(by, fmt.Sprintf("task #%d reopened: %s", t.ID, why), t.Owner, c.Lead)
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
