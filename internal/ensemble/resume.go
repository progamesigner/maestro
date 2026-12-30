package ensemble

import (
	"context"
	"errors"
	"fmt"

	"github.com/progamesigner/maestro/internal/hc"
)

func (c *Ensemble) resumeOwner(t *Task, d dispatch) bool {
	if c.Closed || t == nil || t.State != Claimed || t.Owner != d.Name ||
		t.ReviewState == "pending" || t.ReviewState == "escalated" {
		return false
	}
	return !d.Pending && c.Dispatches[t.ID] == d && d.matches(c.Players[t.Owner]) && !t.ReviewDue
}

// Only a sweep with an old auto claim can need the panel's bounded activity scan.
func (s *Store) resumeStalled(ctx context.Context, c *Ensemble, report func(Delivery), busy map[string]bool) {
	terms, ok := s.Core.(hc.Terminals)
	if !ok || len(c.Dispatches) == 0 {
		return
	}
	cutoff := s.now().Add(-StalledAfter).UnixMilli()
	var snap *Snapshot
	for i := range c.Tasks {
		t := &c.Tasks[i]
		d, ok := c.Dispatches[t.ID]
		if !ok || busy[t.Owner] || t.ResumeAttempted || t.Updated.UnixMilli() > cutoff || !c.resumeOwner(t, d) {
			continue
		}
		term, err := terms.Get(ctx, d.Terminal)
		if err != nil || term.State != "live" || term.Status == nil || term.StatusMS > cutoff ||
			term.Labels[LabelEnsemble] != c.ID || term.Labels[LabelPlayer] != t.Owner ||
			(term.Status.State != "idle" && term.Status.State != "done") {
			continue
		}
		if snap == nil {
			snap, err = s.Snapshot(ctx, terms, SnapshotOptions{Ensemble: c.ID})
			if err != nil {
				report(Delivery{Err: err})
				return
			}
		}
		for _, n := range snap.NeedsYou {
			if n.Type != NeedStalled || n.Task != t.ID || n.Player != t.Owner {
				continue
			}
			if err := s.resumeTask(ctx, c.ID, t, d, term.Status.State); err != nil {
				report(Delivery{Player: t.Owner, Err: err})
			}
			break
		}
	}
}

func (s *Store) resumeTask(ctx context.Context, id string, t *Task, d dispatch, status string) error {
	var markErr error
	_, err := s.sendReady(ctx, id, d.Name, d.Terminal, status, func(_ *Ensemble) string {
		// Spend the one attempt before typing. A crash must leave Needs you intact.
		_, markErr = s.change(ctx, id, func(c *Ensemble) error {
			current := c.Task(t.ID)
			if !c.resumeOwner(current, d) || current.ResumeAttempted || !current.Updated.Equal(t.Updated) {
				return errStop
			}
			current.ResumeAttempted = true
			return nil
		})
		if markErr != nil {
			return ""
		}
		// A manual handoff can land just after the marker was written.
		var latest *Ensemble
		latest, markErr = s.Load(ctx, id)
		if markErr != nil {
			return ""
		}
		current := latest.Task(t.ID)
		if !latest.resumeOwner(current, d) || !current.ResumeAttempted || !current.Updated.Equal(t.Updated) {
			return ""
		}
		return fmt.Sprintf("Run baton task list --json and baton read. If you still own task #%d and it needs work, "+
			"check the review notes, worktree and test results. Resume from the latest evidence or report blockers to @you.", t.ID)
	})
	if markErr != nil && !errors.Is(markErr, errStop) {
		return markErr
	}
	return err
}
