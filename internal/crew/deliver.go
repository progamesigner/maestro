package crew

import (
	"context"
	"strings"
	"time"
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

// cursors maps each member to the last post it was sent. The key "~name" holds, in Unix milliseconds, until
// when one deliverer is typing into that member; member names start with a letter, so the keys never clash.
type cursors map[string]int

func sendingKey(name string) string { return "~" + name }

// sendingFor bounds a claim, so a deliverer that dies mid-send holds up that member only this long.
const sendingFor = 30 * time.Second

// Deliver types a member's undelivered posts into its terminal if it is idle or done.
// The cursor moves before the text goes in, so the courier and a writer racing on the same member
// deliver each post once. The same write claims the member until the send ends and the others leave it alone
// meanwhile, so a failed send can always move the cursor back without losing posts sent after it.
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
	prev, now := cur[name], s.now()
	claim := 0
	if len(lines) > 0 {
		claim = int(now.Add(sendingFor).UnixMilli())
	}
	if _, err := update(ctx, s.Core, cursorDoc(c.ID), func(cur *cursors, _ bool) error {
		if *cur == nil {
			*cur = cursors{}
		}
		if (*cur)[name] != prev || (*cur)[sendingKey(name)] > int(now.UnixMilli()) {
			return errStop // someone else delivered these, or is typing into this member now
		}
		(*cur)[name] = last
		delete(*cur, sendingKey(name))
		if claim != 0 {
			(*cur)[sendingKey(name)] = claim
		}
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
	sendErr := s.Core.Send(ctx, m.Terminal, strings.Join(lines, "\n"), d.Status)
	update(ctx, s.Core, cursorDoc(c.ID), func(cur *cursors, _ bool) error {
		if (*cur)[sendingKey(name)] != claim {
			return errStop // the claim ran out and another deliverer took over
		}
		delete(*cur, sendingKey(name))
		if sendErr != nil {
			(*cur)[name] = prev
		}
		return nil
	})
	if sendErr != nil {
		d.Err = sendErr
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
