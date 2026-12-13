package crew

import (
	"context"
	"strings"
)

// Delivery is what happened when Maestro tried to reach one member.
type Delivery struct {
	Member string
	Posts  int    // posts typed in; zero when nothing was sent
	Status string // the member's status when Maestro looked
	Err    error
}

// Deliverable reports whether Maestro may type into a terminal with this status.
// A blocked agent is waiting for the person, so Maestro never types into it.
func Deliverable(status string) bool { return status == "idle" || status == "done" }

type cursors map[string]int

// Deliver types a member's undelivered posts into its terminal if it is idle or done.
// The cursor moves before the text goes in, so the courier and a writer racing on the same member
// deliver each post once; a failed send moves it back.
func (s *Store) Deliver(ctx context.Context, c *Crew, name string) Delivery {
	d := Delivery{Member: name}
	m := c.Members[name]
	if m == nil || m.Terminal == "" {
		return d
	}
	d.Status, d.Err = s.Core.Status(ctx, m.Terminal)
	if d.Err != nil || !Deliverable(d.Status) {
		return d
	}
	cur, _, err := get[cursors](ctx, s.Core, cursorDoc(c.ID))
	if err != nil {
		d.Err = err
		return d
	}
	posts, err := s.Posts(ctx, c, cur[name])
	if err != nil {
		d.Err = err
		return d
	}
	var lines []string
	last := cur[name]
	for _, p := range posts {
		last = p.Seq
		if p.Addressed(name) {
			lines = append(lines, p.Line())
		}
	}
	if last == cur[name] {
		return d
	}
	prev := cur[name]
	if _, err := update(ctx, s.Core, cursorDoc(c.ID), func(cur *cursors, _ bool) error {
		if *cur == nil {
			*cur = cursors{}
		}
		if (*cur)[name] != prev {
			return errStop // someone else delivered these
		}
		(*cur)[name] = last
		return nil
	}); err != nil {
		if err != errStop {
			d.Err = err
		}
		return d
	}
	if len(lines) == 0 {
		return d
	}
	if err := s.Core.Send(ctx, m.Terminal, strings.Join(lines, "\n"), d.Status); err != nil {
		d.Err = err
		update(ctx, s.Core, cursorDoc(c.ID), func(cur *cursors, _ bool) error {
			if (*cur)[name] != last {
				return errStop
			}
			(*cur)[name] = prev
			return nil
		})
		return d
	}
	d.Posts = len(lines)
	return d
}

// Notify tries to deliver a new post to each of its recipients now.
func (s *Store) Notify(ctx context.Context, c *Crew, p Post) []Delivery {
	var out []Delivery
	for _, name := range c.MemberNames() {
		if p.Addressed(name) {
			out = append(out, s.Deliver(ctx, c, name))
		}
	}
	return out
}
