package ensemble

import (
	"context"
	"slices"
)

// Recent returns the newest n posts after since that keep accepts, oldest first; n <= 0 means all of them.
// It reads the log from the newest segment back and stops once it has n, so a long log costs only what it shows.
func (s *Store) Recent(ctx context.Context, c *Ensemble, since, n int, keep func(Post) bool) ([]Post, error) {
	var out []Post // newest first until the end
	err := s.backward(ctx, c, since, func(p Post) bool {
		if keep == nil || keep(p) {
			out = append(out, p)
		}
		return n <= 0 || len(out) < n
	})
	if err != nil {
		return nil, err
	}
	slices.Reverse(out)
	return out, nil
}

// backward calls more with each post after since, newest first, until more returns false.
// It reads a segment only when it needs a post in it.
func (s *Store) backward(ctx context.Context, c *Ensemble, since int, more func(Post) bool) error {
	seg, err := s.newest(ctx, c)
	if err != nil {
		return err
	}
	for ; seg >= 1; seg-- {
		g, ok, err := get[segment](ctx, s.Core, segmentDoc(c.ID, seg))
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		for i := len(g.Posts) - 1; i >= 0; i-- {
			if g.Posts[i].Seq <= since || !more(g.Posts[i]) {
				return nil
			}
		}
		if g.First <= since+1 {
			return nil
		}
	}
	return nil
}

// newest returns the number of the newest log segment, probing past the ensemble's hint.
func (s *Store) newest(ctx context.Context, c *Ensemble) (int, error) {
	n := max(c.Segments, 1)
	for {
		d, err := s.Core.DocGet(ctx, segmentDoc(c.ID, n+1))
		if err != nil {
			return 0, err
		}
		if !d.Exists() {
			return n, nil
		}
		n++
	}
}

func (s *Store) tail(ctx context.Context, c *Ensemble, since int) ([]Post, error) {
	return s.Recent(ctx, c, since, 0, nil)
}
