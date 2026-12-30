package cli

import (
	"errors"
	"fmt"

	"github.com/progamesigner/maestro/internal/ensemble"
)

const reviewUsage = "usage: baton review require N REVIEWER | approve N --note TEXT | reject N --note TEXT | retry N --note TEXT"

func (r *runner) review(args []string) error {
	if len(args) == 0 {
		return errors.New(reviewUsage)
	}
	sub := args[0]
	fs, id := r.flags("review " + sub)
	var note, token string
	switch sub {
	case "require":
	case "approve", "reject":
		fs.Func("submission", "only decide this submission", func(v string) error {
			if v == "" {
				return errors.New("supply a submission ID")
			}
			token = v
			return nil
		})
		fallthrough
	case "retry":
		fs.StringVar(&note, "note", "", "what you verified or what needs revision")
	default:
		return errors.New(reviewUsage)
	}
	c, pos, err := r.target(fs, id, args[1:], "")
	if err != nil {
		return err
	}
	if len(pos) != 1+btoi(sub == "require") {
		return errors.New(reviewUsage)
	}
	n, err := taskNumber(pos[0])
	if err != nil {
		return err
	}
	me, err := r.sender(c)
	if err != nil {
		return err
	}
	if sub == "require" {
		t, err := r.st.RequireReview(r.ctx, c.ID, n, me, pos[1])
		if err != nil {
			return err
		}
		fmt.Fprintf(r.Stdout, "Task #%d requires review by %s.\n", n, ensemble.Flat(t.Reviewer))
		return nil
	}
	if t := c.Task(n); t != nil && token == "" {
		token = t.Submission
	}
	t, c, err := r.st.DecideReview(r.ctx, c.ID, n, me, sub, note, token)
	if err != nil {
		return err
	}
	if t.State == ensemble.Done {
		fmt.Fprintf(r.Stdout, "Task #%d approved and done.\n", n)
		if c.Conductor != me {
			r.tell(c, me, ensemble.TaskDoneNotice(c.Conductor, n, t.Note))
		}
		return nil
	}
	return r.submitted(c, t)
}

func (r *runner) submitted(c *ensemble.Ensemble, t ensemble.Task) error {
	switch t.ReviewState {
	case "pending":
		fmt.Fprintf(r.Stdout, "Task #%d submitted to %s for review.\n", t.ID, ensemble.Flat(t.Reviewer))
	case "revision":
		fmt.Fprintf(r.Stdout, "Task #%d returned to %s for revision.\n", t.ID, ensemble.Flat(t.Owner))
	case "escalated":
		fmt.Fprintf(r.Stdout, "Task #%d escalated to you after two rejections. Revisions stopped.\n", t.ID)
	}
	p, err := r.st.PostReview(r.ctx, c, t, r.terminalID())
	if err != nil {
		fmt.Fprintln(r.Stderr, "baton: review saved, notification pending. The courier will retry:", err)
	}
	if p.Seq != 0 {
		r.reportPost(c, p, r.st.Notify(r.ctx, c, p))
	}
	return nil
}
