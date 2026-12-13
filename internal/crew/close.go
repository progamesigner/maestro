package crew

import (
	"context"
	"fmt"
)

// Close marks a crew closed in its document and in maestro-index. Only the lead or You may close it.
// Closing a closed crew again is not an error, so `baton close --cleanup` can be rerun.
func (s *Store) Close(ctx context.Context, id, by string) (*Crew, error) {
	c, err := update(ctx, s.Core, crewDoc(id), func(c *Crew, exists bool) error {
		if !exists {
			return fmt.Errorf("no crew %s on this core", id)
		}
		if by != c.Lead && by != You {
			return fmt.Errorf("only the lead (%s) or you can close the crew", c.Lead)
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
		e.Closed = true
		ix.Crews[id] = e
		return nil
	})
	if err != nil && err != errStop {
		return nil, err
	}
	c.Closed = true
	return &c, nil
}
