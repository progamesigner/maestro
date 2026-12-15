package ensemble

import (
	"context"
	"fmt"
	"sort"
	"time"
)

// Close marks an ensemble closed in its document and in maestro-ensembles. Only the conductor or You may close it.
// Closing a closed ensemble again is not an error, so `baton close --cleanup` can be rerun.
func (s *Store) Close(ctx context.Context, id, by string) (*Ensemble, error) {
	c, err := s.change(ctx, id, func(c *Ensemble) error {
		if by != c.Conductor && by != You {
			return fmt.Errorf("only the conductor (%s) or you can close the ensemble", c.Conductor)
		}
		if c.Closed {
			return errStop
		}
		c.Closed = true
		return nil
	})
	if err != nil && err != errStop {
		return nil, err
	}
	_, err = update(ctx, s.Core, indexDoc, func(ix *index, _ bool) error {
		e, ok := ix.Ensembles[id]
		if !ok {
			e = IndexEntry{Title: c.Title, Created: c.Created}
		}
		if e.Closed {
			return errStop
		}
		if ix.Ensembles == nil {
			ix.Ensembles = map[string]IndexEntry{}
		}
		ix.Closes++
		e.Closed, e.ClosedAt, e.CloseSeq = true, s.now(), ix.Closes
		ix.Ensembles[id] = e
		return nil
	})
	if err != nil && err != errStop {
		return nil, err
	}
	c.Closed = true
	return &c, nil
}

// LastClosed returns the most recently closed ensemble that has a player at terminal, else the most recently closed
// ensemble on this core; here says whether it was the first kind. It lets `baton close --cleanup` run again after the
// ensemble was closed.
func (s *Store) LastClosed(ctx context.Context, terminal string) (c *Ensemble, here bool, err error) {
	ix, _, err := get[index](ctx, s.Core, indexDoc)
	if err != nil {
		return nil, false, err
	}
	var ids []string
	for id, e := range ix.Ensembles {
		if e.Closed {
			ids = append(ids, id)
		}
	}
	when := func(id string) time.Time {
		if e := ix.Ensembles[id]; !e.ClosedAt.IsZero() {
			return e.ClosedAt
		}
		return ix.Ensembles[id].Created // closed before ClosedAt was recorded
	}
	sort.Slice(ids, func(i, j int) bool {
		a, b := ix.Ensembles[ids[i]], ix.Ensembles[ids[j]]
		if a.CloseSeq != b.CloseSeq {
			return a.CloseSeq > b.CloseSeq
		}
		if !when(ids[i]).Equal(when(ids[j])) {
			return when(ids[i]).After(when(ids[j]))
		}
		return ids[i] < ids[j]
	})
	c, here = s.find(ctx, ids, terminal)
	if c == nil {
		return nil, false, ErrNoEnsemble
	}
	return c, here, nil
}
