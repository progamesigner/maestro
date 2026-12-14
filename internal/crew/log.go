package crew

import (
	"context"
	"slices"
)

// Recent returns the newest n posts after since that keep accepts, oldest first; n <= 0 means all of them.
// It reads the log from the newest segment back and stops once it has n, so a long log costs only what it shows.
func (s *Store) Recent(ctx context.Context, c *Crew, since, n int, keep func(Post) bool) ([]Post, error) {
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
func (s *Store) backward(ctx context.Context, c *Crew, since int, more func(Post) bool) error {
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

// tail returns the posts after since, reading only the segments that hold them: it finds the newest
// segment and walks back, where Posts reads the log from the start.
func (s *Store) tail(ctx context.Context, c *Crew, since int) ([]Post, error) {
	n, err := s.newest(ctx, c)
	if err != nil {
		return nil, err
	}
	var out []Post
	for ; n >= 1; n-- {
		g, ok, err := get[segment](ctx, s.Core, segmentDoc(c.ID, n))
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		var newer []Post
		for _, p := range g.Posts {
			if p.Seq > since {
				newer = append(newer, p)
			}
		}
		out = append(newer, out...)
		if g.First <= since+1 {
			break
		}
	}
	return out, nil
}

// newest returns the number of the newest log segment, probing past the crew's hint.
func (s *Store) newest(ctx context.Context, c *Crew) (int, error) {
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
