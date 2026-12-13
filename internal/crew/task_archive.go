package crew

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
)

// KeepDone is how many finished tasks the crew document keeps. Once twice as many pile up, the older ones move to
// archive documents, so the crew document, which every command reads, stays small however long the crew runs.
const KeepDone = 20

// Limits on one task archive document.
const (
	archiveMaxTasks = 200
	archiveMaxBytes = 512 << 10
)

func taskArchiveDoc(id string, n int) string { return fmt.Sprintf("maestro-%s-tasks-%04d", id, n) }

type taskArchive struct {
	Tasks []Task `json:"tasks"`
}

func (a *taskArchive) full() bool {
	if len(a.Tasks) >= archiveMaxTasks {
		return true
	}
	b, _ := json.Marshal(a)
	return len(b) >= archiveMaxBytes
}

// archiveDone moves all but the KeepDone most recently finished tasks out of the crew document, once more than
// twice that many are there. The archive is written before the crew document drops them, so a crash in between
// leaves a task in both places; AllTasks then keeps the crew document's copy.
func (s *Store) archiveDone(ctx context.Context, c *Crew) error {
	var done []Task
	for _, t := range c.Tasks {
		if t.State == Done {
			done = append(done, t)
		}
	}
	if len(done) <= 2*KeepDone {
		return nil
	}
	slices.SortFunc(done, func(a, b Task) int {
		return cmp.Or(b.Updated.Compare(a.Updated), cmp.Compare(b.ID, a.ID))
	})
	old := done[KeepDone:]
	n, err := s.archive(ctx, c, old)
	if err != nil {
		return err
	}
	moving := map[int]bool{}
	for _, t := range old {
		moving[t.ID] = true
	}
	_, err = update(ctx, s.Core, crewDoc(c.ID), func(c *Crew, exists bool) error {
		if !exists {
			return errStop
		}
		kept := make([]Task, 0, len(c.Tasks))
		for _, t := range c.Tasks {
			if !moving[t.ID] || t.State != Done {
				kept = append(kept, t)
			}
		}
		if len(kept) == len(c.Tasks) {
			return errStop // a racing finisher moved them already
		}
		c.Archived += len(c.Tasks) - len(kept)
		c.Tasks, c.TaskArchive = kept, max(c.TaskArchive, n)
		return nil
	})
	if errors.Is(err, errStop) {
		err = nil
	}
	return err
}

// archive appends tasks to the newest archive document that has room and returns its number.
func (s *Store) archive(ctx context.Context, c *Crew, tasks []Task) (int, error) {
	for n := max(c.TaskArchive, 1); n < max(c.TaskArchive, 1)+64; n++ {
		full := false
		_, err := update(ctx, s.Core, taskArchiveDoc(c.ID, n), func(a *taskArchive, _ bool) error {
			if a.full() {
				full = true
				return errStop
			}
			for _, t := range tasks {
				if !slices.ContainsFunc(a.Tasks, func(o Task) bool { return o.ID == t.ID }) {
					a.Tasks = append(a.Tasks, t)
				}
			}
			return nil
		})
		if !full {
			return n, err
		}
	}
	return 0, errors.New("the task archive is changing too fast, try again")
}

// AllTasks returns every task in id order, the archived ones too.
func (s *Store) AllTasks(ctx context.Context, c *Crew) ([]Task, error) {
	byID := map[int]Task{}
	for n := 1; ; n++ {
		a, ok, err := get[taskArchive](ctx, s.Core, taskArchiveDoc(c.ID, n))
		if err != nil {
			return nil, err
		}
		if !ok {
			break // archive documents are created in order, each only after the one before is full
		}
		for _, t := range a.Tasks {
			byID[t.ID] = t
		}
	}
	for _, t := range c.Tasks {
		byID[t.ID] = t
	}
	out := make([]Task, 0, len(byID))
	for _, t := range byID {
		out = append(out, t)
	}
	slices.SortFunc(out, func(a, b Task) int { return cmp.Compare(a.ID, b.ID) })
	return out, nil
}

// missingTask explains a task number the crew document does not hold: only finished tasks leave it.
func (c *Crew) missingTask(n int) error {
	if n >= 1 && n <= c.NextTask {
		return fmt.Errorf("task #%d is already done", n)
	}
	return fmt.Errorf("no task #%d", n)
}
