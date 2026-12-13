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

// TaskArgs carries every task op: Title and To for add, N for the rest, Note for done.
type TaskArgs struct {
	Title string `json:"title,omitempty"`
	To    string `json:"to,omitempty"`
	N     int    `json:"n,omitempty"`
	Note  string `json:"note,omitempty"`
}

// CheckTask validates a task op against a crew, as the hub will, and returns the task it names.
// A repeat of an op that already took effect passes, so a retry after a crash is not refused.
func (c *Crew) CheckTask(member, op string, a TaskArgs) (*Task, error) {
	if op == OpTaskAdd {
		if strings.TrimSpace(a.Title) == "" {
			return nil, errors.New("a task needs a title")
		}
		if a.To != "" && !c.isMember(a.To) {
			return nil, fmt.Errorf("%s is not in the crew; members: %s", a.To, strings.Join(c.MemberNames(), ", "))
		}
		return nil, nil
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
		if t.State == Done && t.Owner != member {
			return nil, fmt.Errorf("task #%d is already done", a.N)
		}
		if err := mayRelease(c, t, member); err != nil {
			return nil, err
		}
	case OpTaskDrop:
		if t.State == Done {
			return nil, fmt.Errorf("task #%d is done, not claimed", a.N)
		}
		if err := mayRelease(c, t, member); err != nil {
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
	t, err := c.CheckTask(member, op.Op, a)
	if err != nil {
		return 0, refuse(err)
	}
	var notice string
	switch op.Op {
	case OpTaskAdd:
		added, err := s.addTask(ctx, c.ID, member, a.Title, a.To, key)
		if err != nil {
			return 0, err
		}
		if added.Owner != "" && added.Owner != member {
			notice = fmt.Sprintf("@%s task #%d: %s", added.Owner, added.ID, added.Title)
		}
	case OpTaskClaim:
		if _, err := s.ClaimTask(ctx, c.ID, a.N, member); err != nil {
			return 0, err
		}
	case OpTaskDone:
		done := *t
		if t.State != Done { // done already when a retry repeats this op
			if done, c, err = s.FinishTask(ctx, c.ID, a.N, member, a.Note); err != nil {
				return 0, err
			}
		}
		if c.Lead != member {
			what := done.Note
			if what == "" {
				what = done.Title
			}
			notice = fmt.Sprintf("@%s task #%d done: %s", c.Lead, done.ID, what)
		}
	case OpTaskDrop:
		if t.State == Claimed { // open already when a retry repeats this op
			if _, err := s.DropTask(ctx, c.ID, a.N, member); err != nil {
				return 0, err
			}
		}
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
