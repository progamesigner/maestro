package crew

import (
	"context"
	"slices"
)

// Recent returns the newest n posts after since that keep accepts, oldest first; n <= 0 means all of them.
// It reads the log from the newest segment back and stops once it has n, so a long log costs only what it shows.
func (s *Store) Recent(ctx context.Context, c *Crew, since, n int, keep func(Post) bool) ([]Post, error) {
	seg, err := s.newest(ctx, c)
	if err != nil {
		return nil, err
	}
	var out []Post // newest first until the end
	for ; seg >= 1; seg-- {
		g, ok, err := get[segment](ctx, s.Core, segmentDoc(c.ID, seg))
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		for i := len(g.Posts) - 1; i >= 0; i-- {
			p := g.Posts[i]
			if p.Seq <= since || (n > 0 && len(out) == n) {
				break
			}
			if keep == nil || keep(p) {
				out = append(out, p)
			}
		}
		if (n > 0 && len(out) == n) || g.First <= since+1 {
			break
		}
	}
	slices.Reverse(out)
	return out, nil
}
