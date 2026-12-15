package ensemble

import (
	"context"
	"errors"
	"time"

	"github.com/progamesigner/maestro/internal/hc"
)

// errStreamEnded means herdr-core closed the event stream while the context was still live.
var errStreamEnded = errors.New("the herdr-core event stream ended")

// follow subscribes and calls on for each event until on reports done, ctx ends or the stream fails.
// The first event is "subscribed", once the stream is live; with sweep > 0 a "sweep" event comes every sweep,
// and "missed" means events were lost. On all three, callers re-read everything.
func follow(ctx context.Context, ev hc.Events, w hc.Watch, sweep time.Duration, on func(hc.Event) (bool, error)) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	ch, err := ev.Subscribe(ctx, w)
	if err != nil {
		return err
	}
	var tick <-chan time.Time
	if sweep > 0 {
		t := time.NewTicker(sweep)
		defer t.Stop()
		tick = t.C
	}
	for {
		var e hc.Event
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick:
			e = hc.Event{Type: "sweep"}
		case got, ok := <-ch:
			if !ok {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				return errStreamEnded
			}
			e = got
		}
		if done, err := on(e); err != nil || done {
			return err
		}
	}
}

// LastSeq returns the number of the newest post, or 0 when the log is empty.
func (s *Store) LastSeq(ctx context.Context, c *Ensemble) (int, error) {
	last := 0
	for n := max(c.Segments, 1); ; n++ {
		g, ok, err := get[segment](ctx, s.Core, segmentDoc(c.ID, n))
		if err != nil {
			return 0, err
		}
		if !ok {
			return last, nil
		}
		last = g.First + len(g.Posts) - 1
	}
}

// WaitPosts blocks until the log holds posts after since that keep accepts, and returns them.
// A negative since means after the newest post now. It returns ctx.Err() when ctx ends first.
func (s *Store) WaitPosts(ctx context.Context, ev hc.Events, c *Ensemble, since int, keep func(Post) bool) ([]Post, error) {
	if since < 0 {
		last, err := s.LastSeq(ctx, c)
		if err != nil {
			return nil, err
		}
		since = last
	}
	var out []Post
	w := hc.Watch{Docs: []string{ensembleDoc(c.ID) + "-log-*"}}
	err := follow(ctx, ev, w, s.Poll, func(hc.Event) (bool, error) {
		posts, err := s.Posts(ctx, c, since)
		if err != nil {
			return false, err
		}
		for _, p := range posts {
			since = p.Seq // posts nobody wants need not be read again
			if keep == nil || keep(p) {
				out = append(out, p)
			}
		}
		return len(out) > 0, nil
	})
	return out, err
}

// EnsembleWatch selects the events that can move an ensemble's Token: the index, the ensemble's documents and the status
// of its labeled terminals.
func EnsembleWatch(id string) hc.Watch {
	return hc.Watch{Docs: []string{indexDoc, ensembleDoc(id) + "*"}, Labels: map[string]string{LabelEnsemble: id}}
}

// IndexWatch selects the events that can move the token of a panel with no ensemble open.
func IndexWatch() hc.Watch { return hc.Watch{Docs: []string{indexDoc}} }

// EnsembleToken reads an ensemble afresh and returns its Token.
func (s *Store) EnsembleToken(id string) func(context.Context) (string, error) {
	return func(ctx context.Context) (string, error) {
		c, err := s.Load(ctx, id)
		if err != nil {
			return "", err
		}
		return s.Token(ctx, c)
	}
}

// WaitChanged blocks until current returns something other than token, and returns that.
// It returns at once when the token already differs, and ctx.Err() when ctx ends first.
func (s *Store) WaitChanged(ctx context.Context, ev hc.Events, w hc.Watch, token string, current func(context.Context) (string, error)) (string, error) {
	var now string
	err := follow(ctx, ev, w, s.Poll, func(hc.Event) (bool, error) {
		var err error
		if now, err = current(ctx); err != nil {
			return false, err
		}
		return now != token, nil
	})
	return now, err
}
