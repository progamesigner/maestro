package ensemble

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

type ReviewFields struct {
	Reviewer    string `json:"reviewer,omitempty"`
	ReviewState string `json:"review_state,omitempty"`
	Evidence    string `json:"evidence,omitempty"`
	ReviewNote  string `json:"review_note,omitempty"`
	ReviewBy    string `json:"review_by,omitempty"`
	Rejections  int    `json:"rejections,omitempty"`
	Submission  string `json:"submission,omitempty"`
	ReviewDue   bool   `json:"review_due,omitempty"`
}

func (s *Store) RequireReview(ctx context.Context, id string, n int, by, reviewer string) (Task, error) {
	t, _, err := s.changeTask(ctx, id, n, func(c *Ensemble, t *Task) error {
		if by != You && by != c.Conductor {
			return errors.New("only the conductor or you can require review")
		}
		if t.State != Open || strings.TrimSpace(strings.Join(t.Acceptance, "")) == "" {
			return fmt.Errorf("task #%d must be open and have acceptance criteria", n)
		}
		if m := c.Players[reviewer]; reviewer == You || m == nil || m.Starting != nil {
			return errors.New("choose a player as reviewer")
		}
		t.Reviewer = reviewer
		if t.ReviewState == "" {
			t.ReviewState = "required"
		}
		return nil
	})
	return t, err
}

func (t *Task) submitReview(who, note string) error {
	if t.State != Claimed || who != t.Owner || who == t.Reviewer {
		return fmt.Errorf("only the assigned owner can submit task #%d for review", t.ID)
	}
	if t.ReviewState != "required" && t.ReviewState != "revision" {
		return fmt.Errorf("task #%d review is %s; wait for a decision", t.ID, t.ReviewState)
	}
	if note == "" {
		return fmt.Errorf("submit evidence with baton task done %d --note TEXT", t.ID)
	}
	t.Submission = randomHex(16)
	t.ReviewState, t.Evidence, t.ReviewDue = "pending", note, true
	return nil
}

func (s *Store) DecideReview(ctx context.Context, id string, n int, by, action, note, submission string) (Task, *Ensemble, error) {
	note = strings.TrimSpace(Clean(note))
	if note == "" {
		return Task{}, nil, errors.New("explain the review decision with --note TEXT")
	}
	if err := capped("the review note", note, MaxNote); err != nil {
		return Task{}, nil, err
	}

	return s.changeTask(ctx, id, n, func(c *Ensemble, t *Task) error {
		if t.State != Claimed || t.Reviewer == "" || t.Submission == "" || t.Submission != submission {
			return errors.New("check the latest submission with baton task list --json before deciding")
		}
		if by != You && (by != t.Reviewer || by == t.Owner || c.Players[by] == nil) {
			return fmt.Errorf("only %s or you can review task #%d", t.Reviewer, n)
		}
		switch t.ReviewState {
		case "pending":
			if action != "approve" && action != "reject" {
				return errors.New("approve or reject a pending review")
			}
		case "escalated":
			if by != You || (action != "approve" && action != "retry") {
				return errors.New("only you can approve or retry an escalated review")
			}
		default:
			return fmt.Errorf("task #%d has no pending review", n)
		}
		c.clearRoute(t)
		t.ReviewNote, t.ReviewBy = note, by
		t.ReviewDue = action != "approve"
		switch action {
		case "approve":
			t.State, t.Note, t.ReviewState = Done, t.Evidence, "approved"
		case "retry":
			t.Rejections, t.ReviewState = 0, "revision"
		case "reject":
			t.Rejections++
			t.ReviewState = "revision"
			if t.Rejections >= 2 {
				t.ReviewState = "escalated"
			}
		}
		return nil
	})
}

func (c *Ensemble) checkReviewTransition(old Task, t *Task) error {
	if t.Reviewer == "" {
		return nil
	}
	if t.Reviewer == t.Owner || t.Reviewer == t.AutoTo {
		return fmt.Errorf("task #%d needs a different owner and reviewer", t.ID)
	}
	if c.Players[t.Reviewer] == nil && t.State != Open {
		return fmt.Errorf("add reviewer %s before reopening task #%d", t.Reviewer, t.ID)
	}
	if old.State == Done && t.State != Done {
		t.ReviewFields = ReviewFields{Reviewer: t.Reviewer, ReviewState: "required"}
	}
	if old.Owner != t.Owner {
		if err := t.releaseReview(); err != nil {
			return err
		}
	}
	return nil
}

func (t *Task) releaseReview() error {
	switch t.ReviewState {
	case "pending", "escalated":
		return fmt.Errorf("resolve the review of task #%d before changing its owner", t.ID)
	case "revision":
		t.ReviewDue = false
	}
	return nil
}

func (c *Ensemble) removeReviewPlayer(name string) error {
	for i := range c.Tasks {
		t := &c.Tasks[i]
		if t.Reviewer == name && t.State != Done {
			return fmt.Errorf("task #%d needs %s; finish it or use baton review require %d NAME while open", t.ID, name, t.ID)
		}
		if t.State == Claimed && t.Owner == name {
			if err := t.releaseReview(); err != nil {
				return err
			}
		}
	}
	return nil
}

func (t Task) reviewCue() (from, text string) {
	switch t.ReviewState {
	case "pending":
		return t.Owner, fmt.Sprintf("@%s check task #%d against its acceptance criteria. Verify the evidence before deciding. "+
			"Run baton review approve %[2]d --submission %[3]s --note TEXT or baton review reject %[2]d --submission %[3]s --note TEXT. "+
			"Task: %[4]s. Evidence: %[5]s", t.Reviewer, t.ID, t.Submission, t.Summary(), Flat(t.Evidence))
	case "revision":
		return t.ReviewBy, fmt.Sprintf("@%s check baton task list --json. If task #%d still needs revision for submission %s, revise and resubmit with baton task done %d --note TEXT. Review: %s", t.Owner, t.ID, t.Submission, t.ID, Flat(t.ReviewNote))
	case "escalated":
		return t.ReviewBy, fmt.Sprintf("@you task #%d failed review twice. Revisions stopped. Run baton review retry %[1]d --note TEXT or baton review approve %[1]d --note TEXT. Review: %[2]s", t.ID, Flat(t.ReviewNote))
	}
	return "", ""
}

// A crash between the log append and the acknowledgement can duplicate a cue.
func (s *Store) PostReview(ctx context.Context, c *Ensemble, t Task, via string) (Post, error) {
	current, err := s.Load(ctx, c.ID)
	if err != nil {
		return Post{}, err
	}
	same := func(c *Ensemble) bool {
		now := c.Task(t.ID)
		return now != nil && now.ReviewDue && now.ReviewFields == t.ReviewFields && now.Updated.Equal(t.Updated)
	}
	if current.Closed || !same(current) {
		return Post{}, nil
	}
	if len(t.Submission) != 16 || strings.Trim(t.Submission, "0123456789abcdef") != "" {
		return Post{}, fmt.Errorf("invalid submission for task #%d", t.ID)
	}
	from, text := t.reviewCue()
	post := s.Notice
	if t.ReviewState == "escalated" {
		post = s.PostVia
	}
	p, err := post(ctx, current, from, via, text)
	if err != nil {
		return Post{}, err
	}
	_, err = s.change(ctx, c.ID, func(c *Ensemble) error {
		if !same(c) {
			return errStop
		}
		c.Task(t.ID).ReviewDue = false
		return nil
	})
	if errors.Is(err, errStop) {
		err = nil
	}
	return p, err
}

func (s *Store) flushReviews(ctx context.Context, c *Ensemble) error {
	var errs []error
	for _, t := range c.Tasks {
		// Give the writer a chance to post from its own terminal before recovery.
		if t.ReviewDue && s.now().Sub(t.Updated) >= 5*time.Second {
			if _, err := s.PostReview(ctx, c, t, ""); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}
