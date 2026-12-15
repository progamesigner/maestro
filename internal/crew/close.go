package crew

import (
	"context"
	"fmt"
	"sort"
	"time"
)

// Close marks a crew closed in its document and in maestro-index. Only the lead or You may close it.
// Closing a closed crew again is not an error, so `baton close --cleanup` can be rerun.
func (s *Store) Close(ctx context.Context, id, by string) (*Crew, error) {
	c, err := update(ctx, s.Core, crewDoc(id), func(c *Crew, exists bool) error {
		if !exists {
			return fmt.Errorf("no ensemble %s on this core", id)
		}
		if by != c.Lead && by != You {
			return fmt.Errorf("only the conductor (%s) or you can close the ensemble", c.Lead)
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
		e, ok := ix.Crews[id]
		if !ok {
			e = IndexEntry{Title: c.Title, Created: c.Created}
		}
		if e.Closed {
			return errStop
		}
		if ix.Crews == nil {
			ix.Crews = map[string]IndexEntry{}
		}
		ix.Closes++
		e.Closed, e.ClosedAt, e.CloseSeq = true, s.now(), ix.Closes
		ix.Crews[id] = e
		return nil
	})
	if err != nil && err != errStop {
		return nil, err
	}
	c.Closed = true
	return &c, nil
}

// LastClosed returns the most recently closed crew that has a member at terminal, else the most recently closed
// crew on this core; here says whether it was the first kind. It lets `baton close --cleanup` run again after the
// crew was closed.
func (s *Store) LastClosed(ctx context.Context, terminal string) (c *Crew, here bool, err error) {
	ix, _, err := get[index](ctx, s.Core, indexDoc)
	if err != nil {
		return nil, false, err
	}
	var ids []string
	for id, e := range ix.Crews {
		if e.Closed {
			ids = append(ids, id)
		}
	}
	when := func(id string) time.Time {
		if e := ix.Crews[id]; !e.ClosedAt.IsZero() {
			return e.ClosedAt
		}
		return ix.Crews[id].Created // closed before ClosedAt was recorded
	}
	sort.Slice(ids, func(i, j int) bool {
		a, b := ix.Crews[ids[i]], ix.Crews[ids[j]]
		if a.CloseSeq != b.CloseSeq {
			return a.CloseSeq > b.CloseSeq
		}
		if !when(ids[i]).Equal(when(ids[j])) {
			return when(ids[i]).After(when(ids[j]))
		}
		return ids[i] < ids[j]
	})
	var newest *Crew
	for _, id := range ids {
		c, err := s.Load(ctx, id)
		if err != nil {
			continue
		}
		if c.MemberAt(terminal) != nil {
			return c, true, nil
		}
		if newest == nil {
			newest = c
		}
	}
	if newest == nil {
		return nil, false, ErrNoCrew
	}
	return newest, false, nil
}
