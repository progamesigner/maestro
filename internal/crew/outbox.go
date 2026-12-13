package crew

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"time"

	"github.com/progamesigner/maestro/internal/hc"
)

func outboxDoc(id, member string) string { return "maestro-" + id + "-out-" + member }
func appliedDoc(id string) string        { return "maestro-" + id + "-applied" }

// Ops a remote member can queue, and their arguments.
const (
	OpCue     = "cue"
	OpLease   = "lease"
	OpUnlease = "unlease"
	OpPass    = "pass"
)

type (
	CueArgs struct {
		Text string `json:"text"`
	}
	LeaseArgs struct {
		Glob string `json:"glob"`
		TTL  string `json:"ttl"`
	}
	UnleaseArgs struct {
		Glob string `json:"glob,omitempty"`
	}
	PassArgs struct {
		To string `json:"to"`
	}
)

// Op is one write a remote member queued for the hub.
type Op struct {
	N    int             `json:"n"`
	Op   string          `json:"op"`
	Args json.RawMessage `json:"args"`
	At   time.Time       `json:"at"`
}

// outbox is maestro-<id>-out-<member> on the member's own core. The hub removes ops once it has applied them.
type outbox struct {
	Ops  []Op `json:"ops"`
	Next int  `json:"next"`
}

// RemoteWait is how long one `baton outbox wait` blocks on the member's machine.
const RemoteWait = 25 * time.Second

// Queue appends an op to member's outbox on this core, the member's own, and returns its number.
func (s *Store) Queue(ctx context.Context, id, member, op string, args any) (int, error) {
	raw, err := json.Marshal(args)
	if err != nil {
		return 0, err
	}
	n := 0
	_, err = update(ctx, s.Core, outboxDoc(id, member), func(o *outbox, _ bool) error {
		n = max(o.Next, 1)
		o.Ops = append(o.Ops, Op{N: n, Op: op, Args: raw, At: s.now()})
		o.Next = n + 1
		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("queue for the hub: %w", err)
	}
	return n, nil
}

// OutboxWait blocks until member's outbox on this core holds ops numbered above after, and returns them in order.
// It returns ctx's error when ctx ends first.
func (s *Store) OutboxWait(ctx context.Context, id, member string, after int) ([]Op, error) {
	ev, ok := s.Core.(hc.Events)
	if !ok {
		return nil, errors.New("this core cannot follow document changes")
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	ch, err := ev.Subscribe(ctx, hc.Watch{Docs: []string{outboxDoc(id, member)}})
	if err != nil {
		return nil, err
	}
	for {
		// Read after subscribing, so a change between the read and the wait still wakes us.
		o, _, err := get[outbox](ctx, s.Core, outboxDoc(id, member))
		if err != nil {
			return nil, err
		}
		if ops := opsAfter(o.Ops, after); len(ops) > 0 {
			return ops, nil
		}
		select {
		case _, open := <-ch:
			if !open {
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				return nil, errors.New("the document event stream ended")
			}
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func opsAfter(ops []Op, after int) []Op {
	out := []Op{}
	for _, op := range ops {
		if op.N > after {
			out = append(out, op)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].N < out[j].N })
	return out
}

// applied is maestro-<id>-applied on the hub: the last op applied from each remote member.
type applied struct {
	Members map[string]*appliedMember `json:"members"`
}

type appliedMember struct {
	Op     int      `json:"op"`
	Seq    int      `json:"seq"` // the log reached at least this post when Op was recorded
	Failed []Failed `json:"failed,omitempty"`
}

// Failed is a queued op the hub could not apply, such as a lease another member took first.
type Failed struct {
	N   int       `json:"n"`
	Op  string    `json:"op"`
	Err string    `json:"err"`
	At  time.Time `json:"at"`
}

const keepFailed = 20

type execer interface {
	Exec(ctx context.Context, spec hc.ExecSpec) (hc.ExecResult, error)
}

// Drain waits on machine for ops that member queued, applies each on the hub once and in order, acknowledges
// them, and mirrors the result back. It returns how many ops it applied; zero when the wait timed out.
func (s *Store) Drain(ctx context.Context, c *Crew, machine, member string) (int, error) {
	ex, ok := s.Core.(execer)
	if !ok {
		return 0, errors.New("this core cannot run commands on other machines")
	}
	rec, _, err := get[applied](ctx, s.Core, appliedDoc(c.ID))
	if err != nil {
		return 0, err
	}
	last := appliedMember{}
	if m := rec.Members[member]; m != nil {
		last = *m
	}
	baton := s.RemoteBaton
	if baton == "" {
		baton = "baton"
	}
	res, err := ex.Exec(ctx, hc.ExecSpec{
		On:      machine,
		Argv:    []string{baton, "outbox", "wait", "--crew", c.ID, "--member", member, "--after", strconv.Itoa(last.Op), "--timeout", RemoteWait.String()},
		Timeout: (RemoteWait + 15*time.Second).Seconds(),
	})
	if err != nil {
		return 0, fmt.Errorf("wait for %s on %s: %w", member, machine, err)
	}
	if res.Code == 3 {
		return 0, nil
	}
	if res.Code != 0 || res.TimedOut {
		return 0, fmt.Errorf("baton outbox wait on %s exited %d: %s", machine, res.Code, res.Stderr)
	}
	var ops []Op
	if err := json.Unmarshal(res.Stdout, &ops); err != nil {
		return 0, fmt.Errorf("baton outbox wait on %s: %w", machine, err)
	}
	n := 0
	for _, op := range opsAfter(ops, last.Op) {
		cur, err := s.Load(ctx, c.ID)
		if err != nil {
			return n, err
		}
		seq, applyErr := s.apply(ctx, cur, member, op, last.Seq)
		last.Op, last.Seq = op.N, max(last.Seq, seq)
		if applyErr != nil {
			last.Failed = append(last.Failed, Failed{N: op.N, Op: op.Op, Err: applyErr.Error(), At: s.now()})
			if len(last.Failed) > keepFailed {
				last.Failed = last.Failed[len(last.Failed)-keepFailed:]
			}
		}
		if _, err := update(ctx, s.Core, appliedDoc(c.ID), func(a *applied, _ bool) error {
			if a.Members == nil {
				a.Members = map[string]*appliedMember{}
			}
			if m := a.Members[member]; m != nil && m.Op >= op.N {
				return errStop // another drainer recorded it
			}
			rec := last
			a.Members[member] = &rec
			return nil
		}); err != nil && err != errStop {
			return n, fmt.Errorf("record #%d from %s: %w", op.N, member, err)
		}
		n++
		if applyErr != nil {
			s.tell(ctx, cur, member, fmt.Sprintf("[maestro] the hub could not apply your queued #%d (%s): %v", op.N, op.Op, applyErr))
		}
	}
	if err := s.ack(ctx, c.ID, machine, member, last.Op); err != nil {
		return n, err
	}
	cur, err := s.Load(ctx, c.ID)
	if err != nil {
		return n, err
	}
	_, err = s.Mirror(ctx, cur, machine)
	return n, err
}

// ack removes the applied ops from the member's outbox.
func (s *Store) ack(ctx context.Context, id, machine, member string, upto int) error {
	rc, err := s.remote(machine)
	if err != nil {
		return err
	}
	_, err = update(ctx, rc, outboxDoc(id, member), func(o *outbox, exists bool) error {
		keep := opsAfter(o.Ops, upto)
		if !exists || len(keep) == len(o.Ops) {
			return errStop
		}
		o.Ops = keep
		return nil
	})
	if err != nil && err != errStop {
		return fmt.Errorf("acknowledge %s's ops on %s: %w", member, machine, err)
	}
	return nil
}

// apply performs one queued op as member. It returns the seq of the post it made, or 0.
func (s *Store) apply(ctx context.Context, c *Crew, member string, op Op, since int) (int, error) {
	if c.Members[member] == nil {
		return 0, fmt.Errorf("%s is not in the crew", member)
	}
	key := fmt.Sprintf("%s#%d", member, op.N)
	switch op.Op {
	case OpCue:
		var a CueArgs
		if err := json.Unmarshal(op.Args, &a); err != nil {
			return 0, err
		}
		p, err := s.postOnce(ctx, c, member, a.Text, key, since)
		if err != nil {
			return 0, err
		}
		s.Notify(ctx, c, p)
		return p.Seq, nil
	case OpLease:
		var a LeaseArgs
		if err := json.Unmarshal(op.Args, &a); err != nil {
			return 0, err
		}
		ttl, err := time.ParseDuration(a.TTL)
		if err != nil {
			return 0, err
		}
		_, err = s.Lease(ctx, c.ID, member, a.Glob, ttl)
		return 0, err
	case OpUnlease:
		var a UnleaseArgs
		if err := json.Unmarshal(op.Args, &a); err != nil {
			return 0, err
		}
		_, err := s.Unlease(ctx, c.ID, member, a.Glob)
		return 0, err
	case OpPass:
		var a PassArgs
		if err := json.Unmarshal(op.Args, &a); err != nil {
			return 0, err
		}
		if c.Lead != a.To { // already passed when a retry repeats this op
			var err error
			if c, err = s.Pass(ctx, c.ID, member, a.To); err != nil {
				return 0, err
			}
		}
		if a.To == You {
			return 0, nil
		}
		p, err := s.postOnce(ctx, c, member, PassNotice(a.To), key, since)
		if err != nil {
			return 0, err
		}
		s.Notify(ctx, c, p)
		return p.Seq, nil
	}
	return 0, fmt.Errorf("unknown op %q", op.Op)
}

// PassNotice is the post that tells a member it leads the crew now.
func PassNotice(to string) string {
	return "@" + to + " You lead this crew now. Run baton status and baton read to catch up."
}

// postOnce posts unless a post carrying key is already in the log after since, as after a crash between
// posting and recording the op.
func (s *Store) postOnce(ctx context.Context, c *Crew, from, text, key string, since int) (Post, error) {
	posts, err := s.Posts(ctx, c, since)
	if err != nil {
		return Post{}, err
	}
	if i := slices.IndexFunc(posts, func(p Post) bool { return p.Op == key }); i >= 0 {
		return posts[i], nil
	}
	return s.post(ctx, c, from, text, key)
}

// tell types a short notice into a member's terminal if it can take input now. It is best effort.
func (s *Store) tell(ctx context.Context, c *Crew, member, text string) {
	m := c.Members[member]
	if m == nil || m.Terminal == "" {
		return
	}
	if st, err := s.Core.Status(ctx, m.Terminal); err == nil && Deliverable(st) {
		s.Core.Send(ctx, m.Terminal, text, st)
	}
}

// PullLoop keeps a remote member's outbox drained until ctx ends, and keeps the machine's mirror current
// when the crew changes on the hub. It backs off while the machine cannot be reached.
func (s *Store) PullLoop(ctx context.Context, c *Crew, machine, member string) {
	go s.mirrorLoop(ctx, c, machine)
	backoff := time.Second
	for ctx.Err() == nil {
		if _, err := s.Drain(ctx, c, machine, member); err != nil {
			if !sleep(ctx, backoff) {
				break
			}
			backoff = min(2*backoff, 30*time.Second)
			continue
		}
		backoff = time.Second
	}
}

func (s *Store) mirrorLoop(ctx context.Context, c *Crew, machine string) {
	ev, ok := s.Core.(hc.Events)
	if !ok {
		return
	}
	ch, err := ev.Subscribe(ctx, hc.Watch{Docs: []string{crewDoc(c.ID) + "*"}})
	if err != nil {
		return
	}
	for range ch {
		for len(ch) > 0 {
			<-ch // one mirror covers a burst of changes
		}
		if cur, err := s.Load(ctx, c.ID); err == nil {
			s.Mirror(ctx, cur, machine)
		}
	}
}

func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}
