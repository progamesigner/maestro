package crew

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Task ops a remote member can queue.
const (
	OpTaskAdd   = "task-add"
	OpTaskClaim = "task-claim"
	OpTaskDone  = "task-done"
	OpTaskDrop  = "task-drop"
)

// TaskArgs carries every task op: Title and To for add, N for the rest, To for give, Note for done and reopen.
type TaskArgs struct {
	Title string `json:"title,omitempty"`
	To    string `json:"to,omitempty"`
	N     int    `json:"n,omitempty"`
	Note  string `json:"note,omitempty"`
}

// CheckTask validates a task op against a crew as the local task command would, and returns the task it names.
func (c *Crew) CheckTask(member, op string, a TaskArgs) (*Task, error) {
	if op == OpTaskAdd {
		title := strings.TrimSpace(Flat(a.Title))
		if title == "" {
			return nil, errors.New("a task needs a title")
		}
		if err := capped("the task title", title, MaxTaskTitle); err != nil {
			return nil, err
		}
		if a.To != "" && !c.isMember(a.To) {
			return nil, fmt.Errorf("%s is not in the crew; members: %s", a.To, strings.Join(c.MemberNames(), ", "))
		}
		return nil, c.taskRoom()
	}
	t := c.Task(a.N)
	if t == nil {
		return nil, fmt.Errorf("no task #%d", a.N)
	}
	switch op {
	case OpTaskClaim:
		if t.State == Done {
			return nil, fmt.Errorf("task #%d is already done", a.N)
		}
		if t.State == Claimed && t.Owner != member {
			return nil, fmt.Errorf("%s has claimed task #%d", t.Owner, a.N)
		}
	case OpTaskDone:
		if t.State == Done {
			return nil, fmt.Errorf("task #%d is already done", a.N)
		}
		if err := capped("the note", strings.TrimSpace(Clean(a.Note)), MaxNote); err != nil {
			return nil, err
		}
		if err := mayRelease(c, t, member); err != nil {
			return nil, err
		}
	case OpTaskDrop:
		if t.State != Claimed {
			return nil, fmt.Errorf("task #%d is %s, not claimed", a.N, t.State)
		}
		if err := mayRelease(c, t, member); err != nil {
			return nil, err
		}
	case OpTaskGive:
		if err := mayGive(c, t, member, a.To); err != nil {
			return nil, err
		}
	case OpTaskReopen:
		if err := capped("the note", strings.TrimSpace(Clean(a.Note)), MaxNote); err != nil {
			return nil, err
		}
		if err := mayReopen(c, t, member); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("unknown op %q", op)
	}
	return t, nil
}

// applyTask performs a queued task op as member and posts what the local command would post.
func (s *Store) applyTask(ctx context.Context, c *Crew, member string, op Op, key string, since int) (int, error) {
	var a TaskArgs
	if err := json.Unmarshal(op.Args, &a); err != nil {
		return 0, refuse(err)
	}
	// A task that carries this op's key was changed by it already, before a crash: only the notice is left to do.
	t := c.Task(a.N)
	replay := op.Op != OpTaskAdd && t != nil && t.LastOp == key
	if !replay {
		var err error
		if t, err = c.CheckTask(member, op.Op, a); err != nil {
			return 0, refuse(err)
		}
	}
	var notice string
	switch op.Op {
	case OpTaskAdd:
		added, err := s.addTask(ctx, c.ID, member, a.Title, a.To, key)
		if err != nil {
			return 0, err
		}
		if added.Owner != "" && added.Owner != member {
			notice = TaskNotice(added.Owner, added.ID, added.Title)
		}
	case OpTaskClaim:
		if _, err := s.claimTask(ctx, c.ID, a.N, member, key); err != nil {
			return 0, err
		}
	case OpTaskDone:
		done, c2, err := s.finishTask(ctx, c.ID, a.N, member, a.Note, key)
		if err != nil {
			return 0, err
		}
		if c2.Lead != member {
			what := done.Note
			if what == "" {
				what = done.Title
			}
			notice = TaskDoneNotice(c2.Lead, done.ID, what)
		}
		c = c2
	case OpTaskDrop:
		if _, err := s.dropTask(ctx, c.ID, a.N, member, key); err != nil {
			return 0, err
		}
	case OpTaskGive:
		// On a replay the previous owner is gone, so a notice lost in a crash reaches only the new owner and the lead.
		given, prev, c2, err := s.giveTask(ctx, c.ID, a.N, member, a.To, key)
		if err != nil {
			return 0, err
		}
		notice, c = GiveNotice(c2, given, prev, member), c2
	case OpTaskReopen:
		back, c2, err := s.reopenTask(ctx, c.ID, a.N, member, a.Note, key)
		if err != nil {
			return 0, err
		}
		notice, c = ReopenNotice(c2, back, member), c2
	}
	if notice == "" {
		return 0, nil
	}
	p, err := s.postOnce(ctx, c, member, notice, key, since)
	if err != nil {
		return 0, err
	}
	s.Notify(ctx, c, p)
	return p.Seq, nil
}
