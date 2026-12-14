package crew

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Delivery is what happened when Maestro tried to reach one member.
type Delivery struct {
	Member string
	Posts  int    // posts typed in; zero when nothing was sent
	Status string // the member's status when Maestro first looked
	Cursor int    // the member's cursor when Maestro last looked: posts up to it are delivered or being typed in
	Busy   bool   // another deliverer is typing into this member; it reads the log again before it lets go
	Err    error
}

// Deliverable reports whether Maestro may type into a terminal with this status.
// A blocked agent is waiting for the person, so Maestro never types into it.
func Deliverable(status string) bool { return status == "idle" || status == "done" }

// longestSend bounds one terminal.send on the real core: up to 60 s waiting for a person to send or clear a
// draft, then about 5 s to see whether a turn starts.
const longestSend = 65 * time.Second

// claimFor is how long a deliverer holds a member; a claim held longer is taken to be a crashed deliverer's.
// It must outlast the longest send, or a second deliverer types the same posts while the first still waits.
// Deliver renews it before each send. Writers compare Until with their own clocks, so a machine whose clock
// runs more than claimFor-longestSend (55 s) ahead could take over during a long send.
const claimFor = 2 * time.Minute

// cursorState is the cursor document: how far delivery has got for each member, and who is typing into whom.
type cursorState struct {
	At     map[string]int   `json:"at"`
	Claims map[string]claim `json:"claims,omitempty"`
	Typed  map[string]typed `json:"typed,omitempty"`
}

// KeepTyped is how many of the posts typed last into a member's terminal the cursor document remembers.
const KeepTyped = 5

// typed is what went last into one terminal of a member, so a revive can list what the terminal may have
// taken with it.
type typed struct {
	Terminal string `json:"terminal"`
	Seqs     []int  `json:"seqs"`
}

// claim lets one deliverer at a time type into a member, so its posts go in in order.
type claim struct {
	Holder string    `json:"holder"`
	Until  time.Time `json:"until"`
	More   bool      `json:"more,omitempty"` // someone found the member claimed: read the log again before letting go
}

// UnmarshalJSON also reads the older document, a plain map of cursors, where members named "at" or "claims"
// hold numbers rather than objects.
func (c *cursorState) UnmarshalJSON(b []byte) error {
	var probe map[string]json.RawMessage
	if err := json.Unmarshal(b, &probe); err != nil {
		return err
	}
	if oldCursor(probe["at"]) && oldCursor(probe["claims"]) {
		*c = cursorState{}
		return json.Unmarshal(b, &c.At)
	}
	type plain cursorState
	var v plain
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	*c = cursorState(v)
	return nil
}

// oldCursor reports whether a field of the cursor document fits the older plain map: absent, or a number.
func oldCursor(v json.RawMessage) bool {
	v = bytes.TrimSpace(v)
	return len(v) == 0 || v[0] == '-' || v[0] >= '0' && v[0] <= '9'
}

func (c *cursorState) setClaim(name string, cl claim) {
	if c.Claims == nil {
		c.Claims = map[string]claim{}
	}
	c.Claims[name] = cl
}

// Deliver types a member's undelivered posts into its terminal while it is idle or done.
// It first claims the member in the cursor document; while the claim lasts no other deliverer types into the
// member, so the courier and writers racing on one member deliver posts in order. It sends, then moves the
// cursor past what went in, and keeps going until nothing new is left. A failed send leaves the cursor where it
// was, and a deliverer that dies holding a claim leaves it to run out, so no post is dropped; a post goes in
// twice only if the deliverer dies between its send and the cursor write.
func (s *Store) Deliver(ctx context.Context, c *Crew, name string) Delivery {
	d := Delivery{Member: name}
	m := c.Members[name]
	if m == nil || m.Terminal == "" {
		return d
	}
	me, held := holderID(), false
	defer func() {
		if held {
			s.release(ctx, c.ID, name, me)
		}
	}()
	for first := true; ctx.Err() == nil; first = false {
		status, err := s.Core.Status(ctx, m.Terminal)
		if first {
			d.Status, d.Err = status, err
		}
		if err != nil || !Deliverable(status) {
			return d
		}
		seen, _, err := get[cursorState](ctx, s.Core, cursorDoc(c.ID))
		if err != nil {
			d.Err = err
			return d
		}
		from := seen.At[name]
		posts, err := s.Posts(ctx, c, from)
		if err != nil {
			d.Err = err
			return d
		}
		var lines []string
		var seqs []int
		last := from
		for _, p := range posts {
			last = p.Seq
			if p.Addressed(name) {
				lines = append(lines, p.Line())
				seqs = append(seqs, p.Seq)
			}
		}
		if !held && last == from {
			// Nothing new: write nothing, since every write wakes each panel. A later post brings its own Notify.
			d.Cursor = from
			return d
		}
		cur, err := update(ctx, s.Core, cursorDoc(c.ID), func(cur *cursorState, _ bool) error {
			d.Busy = false
			now := s.now()
			cl, claimed := cur.Claims[name]
			mine := claimed && cl.Holder == me
			if claimed && !mine && now.Before(cl.Until) {
				d.Busy = true
				if cl.More || last <= cur.At[name] {
					return errStop // the holder already looks again, or we know of nothing it may have missed
				}
				cl.More = true // the holder reads the log again before it lets go, and finds the new post
				cur.setClaim(name, cl)
				return nil
			}
			cur.setClaim(name, claim{Holder: me, Until: now.Add(claimFor), More: claimed && cl.More}) // a takeover keeps the request
			return nil
		})
		if err != nil && !errors.Is(err, errStop) {
			d.Err = err
			return d
		}
		d.Cursor = cur.At[name]
		if d.Busy {
			return d
		}
		held = true
		if cur.At[name] != from {
			continue // someone delivered between our read and our claim: read again
		}
		if last == from {
			if held, err = s.letGo(ctx, c.ID, name, me); err != nil {
				d.Err = err
				return d
			}
			if held {
				continue // someone found the member busy after we read the log: read it again
			}
			return d
		}
		if len(lines) > 0 {
			if err := s.send(ctx, m.Terminal, strings.Join(lines, "\n"), status); err != nil {
				d.Err = err
				return d
			}
			d.Posts += len(lines)
		}
		cur, err = s.commit(ctx, c.ID, func(cur *cursorState, _ bool) error {
			if cur.Claims[name].Holder != me {
				return errStop // our claim ran out and someone took over
			}
			if cur.At == nil {
				cur.At = map[string]int{}
			}
			cur.At[name] = last
			if len(seqs) > 0 {
				t := cur.Typed[name]
				if t.Terminal != m.Terminal {
					t = typed{Terminal: m.Terminal}
				}
				t.Seqs = append(t.Seqs, seqs...)
				t.Seqs = t.Seqs[max(0, len(t.Seqs)-KeepTyped):]
				if cur.Typed == nil {
					cur.Typed = map[string]typed{}
				}
				cur.Typed[name] = t
			}
			return nil
		})
		if err != nil && !errors.Is(err, errStop) {
			d.Err = err
			return d
		}
		d.Cursor = cur.At[name]
		if cur.Claims[name].Holder != me {
			held = false
			return d
		}
	}
	return d
}

// send types text into a terminal whose status was just seen. The core checks idle or working itself when the
// text goes in; it cannot check done, so for done the status is read again before the call. The real send then
// waits for quiet (3 s, up to 60 s while a person types), and a prompt submitted in that wait gets the post
// typed into a working agent; the core still refuses a blocked one. herdr-core accepting if: done would close it.
func (s *Store) send(ctx context.Context, terminal, text, status string) error {
	if status != "done" {
		return s.Core.Send(ctx, terminal, text, status)
	}
	if now, err := s.Core.Status(ctx, terminal); err != nil {
		return err
	} else if now != "done" {
		return fmt.Errorf("%s is %q now, not done", terminal, now)
	}
	return s.Core.Send(ctx, terminal, text, "")
}

// LastTyped returns the posts typed last into terminal for member name, up to KeepTyped, oldest first. A
// terminal that ends right after a send takes them with it, since the cursor has moved past them.
func (s *Store) LastTyped(ctx context.Context, c *Crew, name, terminal string) ([]Post, error) {
	cur, _, err := get[cursorState](ctx, s.Core, cursorDoc(c.ID))
	if err != nil {
		return nil, err
	}
	t := cur.Typed[name]
	if t.Terminal != terminal || terminal == "" {
		return nil, nil
	}
	var out []Post
	var g segment
	for _, seq := range t.Seqs {
		if seq < g.First || seq >= g.First+len(g.Posts) {
			var ok bool
			if _, g, ok, err = s.segmentOf(ctx, c, seq); err != nil {
				return nil, err
			} else if !ok {
				continue
			}
		}
		out = append(out, g.Posts[seq-g.First])
	}
	return out, nil
}

// letGo drops our claim when nobody asked us to look again; otherwise it clears the request and keeps the
// claim. It reports whether we still hold the member.
func (s *Store) letGo(ctx context.Context, id, name, holder string) (bool, error) {
	again := false
	_, err := update(ctx, s.Core, cursorDoc(id), func(cur *cursorState, _ bool) error {
		cl := cur.Claims[name]
		again = false
		switch {
		case cl.Holder != holder:
			return errStop
		case cl.More:
			again, cl.More = true, false
			cur.setClaim(name, cl)
		default:
			delete(cur.Claims, name)
		}
		return nil
	})
	if errors.Is(err, errStop) {
		err = nil
	}
	return again, err
}

// holderID names one Deliver call in its claims. Unlike randomHex, tests never replace it.
func holderID() string { return rand.Text() }

// commit writes the cursor document even after ctx ends: the text has gone in, so the cursor must move past it.
func (s *Store) commit(ctx context.Context, id string, fn func(*cursorState, bool) error) (cursorState, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return update(ctx, s.Core, cursorDoc(id), fn)
}

// release drops holder's claim on a member, if it still has one. It runs even after ctx ends.
func (s *Store) release(ctx context.Context, id, name, holder string) {
	s.commit(ctx, id, func(cur *cursorState, _ bool) error {
		if cur.Claims[name].Holder != holder {
			return errStop
		}
		delete(cur.Claims, name)
		return nil
	})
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
