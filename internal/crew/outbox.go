package crew

import (
	"cmp"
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
	OpTask    = "task"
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
	// TaskArgs is one of task add (Title, To), claim (N), done (N, Note) or drop (N).
	TaskArgs struct {
		Sub   string `json:"sub"`
		N     int    `json:"n,omitempty"`
		Title string `json:"title,omitempty"`
		To    string `json:"to,omitempty"`
		Note  string `json:"note,omitempty"`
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
	sort.SliceStable(out, func(i, j int) bool { return out[i].N < out[j].N })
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

// ErrNoBaton says the machine's shell found no baton to run the outbox wait with.
var ErrNoBaton = errors.New("baton not found")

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
		return 0, s.remirror(ctx, c.ID, machine) // the hub may have changed while nothing was queued
	}
	if res.Code == 127 && !res.TimedOut {
		return 0, fmt.Errorf("%w: %s on %s exited 127: %s", ErrNoBaton, baton, machine, res.Stderr)
	}
	if res.Code != 0 || res.TimedOut {
		return 0, fmt.Errorf("baton outbox wait on %s exited %d: %s", machine, res.Code, res.Stderr)
	}
	var ops []Op
	if err := json.Unmarshal(res.Stdout, &ops); err != nil {
		return 0, fmt.Errorf("baton outbox wait on %s: %w", machine, err)
	}
	n := 0
	var stopped error
	// Look for an op's earlier post from where the record stood when this drain read it. last.Seq moves past
	// posts that a racing drainer, or a run whose record was lost, may already have made for the ops ahead.
	since := last.Seq
	for _, op := range opsAfter(ops, last.Op) {
		if op.N <= last.Op {
			continue // a second op under a number already applied: only the first counts
		}
		// Another drainer may have applied this op since the wait began; the crew may have moved on since.
		now, _, err := get[applied](ctx, s.Core, appliedDoc(c.ID))
		if err != nil {
			stopped = err
			break
		}
		if m := now.Members[member]; m != nil && m.Op >= op.N {
			last = *m
			continue
		}
		cur, err := s.Load(ctx, c.ID)
		if err != nil {
			stopped = err
			break
		}
		seq, applyErr := s.apply(ctx, cur, member, op, since)
		if applyErr != nil && !errors.As(applyErr, new(refusal)) {
			// Not applied: leave it queued and unrecorded, so the next drain retries it.
			stopped = fmt.Errorf("apply #%d from %s: %w", op.N, member, applyErr)
			break
		}
		last.Op, last.Seq = op.N, max(last.Seq, seq)
		if end, err := s.logEnd(ctx, cur); err == nil {
			last.Seq = max(last.Seq, end) // the next op is not applied yet, so its post comes after this
		}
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
			stopped = fmt.Errorf("record #%d from %s: %w", op.N, member, err)
			break
		}
		n++
		if applyErr != nil {
			s.tell(ctx, cur, member, fmt.Sprintf("[maestro] the hub could not apply your queued #%d (%s): %v", op.N, op.Op, applyErr))
		}
	}
	if n > 0 {
		if err := s.ack(ctx, c.ID, machine, member, last.Op); err != nil {
			return n, errors.Join(stopped, err)
		}
	}
	return n, errors.Join(stopped, s.remirror(ctx, c.ID, machine))
}

func (s *Store) remirror(ctx context.Context, id, machine string) error {
	c, err := s.Load(ctx, id)
	if err != nil {
		return err
	}
	_, err = s.Mirror(ctx, c, machine)
	return err
}

// refusal is an op the hub will never apply as queued, such as a post to a stranger or a lease another member
// holds. Other errors, from the core or a racing writer, leave the op queued for the next drain.
type refusal struct{ error }

func refuse(err error) error {
	if err == nil {
		return nil
	}
	return refusal{err}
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
// It checks the op against the crew first, so an error after that check is a failure to apply, not a refusal.
func (s *Store) apply(ctx context.Context, c *Crew, member string, op Op, since int) (int, error) {
	if c.Members[member] == nil {
		return 0, refuse(fmt.Errorf("%s is not in the crew", member))
	}
	key := fmt.Sprintf("%s#%d", member, op.N)
	switch op.Op {
	case OpCue:
		var a CueArgs
		if err := json.Unmarshal(op.Args, &a); err != nil {
			return 0, refuse(err)
		}
		if _, err := c.CheckPost(member, a.Text); err != nil {
			return 0, refuse(err)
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
			return 0, refuse(err)
		}
		ttl, err := time.ParseDuration(a.TTL)
		if err == nil && ttl <= 0 {
			err = errors.New("a lease needs a positive --ttl")
		}
		if err == nil {
			err = ValidGlob(a.Glob)
		}
		if err == nil {
			err = c.heldByOther(member, a.Glob, s.now())
		}
		if err != nil {
			return 0, refuse(err)
		}
		_, err = s.Lease(ctx, c.ID, member, a.Glob, ttl)
		return 0, err
	case OpUnlease:
		var a UnleaseArgs
		if err := json.Unmarshal(op.Args, &a); err != nil {
			return 0, refuse(err)
		}
		_, err := s.Unlease(ctx, c.ID, member, a.Glob)
		return 0, err
	case OpPass:
		var a PassArgs
		if err := json.Unmarshal(op.Args, &a); err != nil {
			return 0, refuse(err)
		}
		if c.Lead != a.To { // already passed when a retry repeats this op
			if member != c.Lead {
				return 0, refuse(fmt.Errorf("only the lead (%s) can pass the baton", c.Lead))
			}
			if a.To != You && c.Members[a.To] == nil {
				return 0, refuse(fmt.Errorf("%s is not in the crew", a.To))
			}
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
	case OpTask:
		var a TaskArgs
		if err := json.Unmarshal(op.Args, &a); err != nil {
			return 0, refuse(err)
		}
		return s.applyTask(ctx, c, member, a, key, since)
	}
	return 0, refuse(fmt.Errorf("unknown op %q", op.Op))
}

// applyTask performs a queued task change and posts what the CLI would have posted. A replay finds the
// change made and the post in the log, and repeats neither.
func (s *Store) applyTask(ctx context.Context, c *Crew, member string, a TaskArgs, key string, since int) (int, error) {
	var text string
	switch a.Sub {
	case "add":
		t, err := s.addTask(ctx, c.ID, member, a.Title, a.To, key)
		if err != nil {
			return 0, err
		}
		if t.Owner != "" && t.Owner != member {
			text = fmt.Sprintf("@%s task #%d: %s", t.Owner, t.ID, t.Title)
		}
	case "claim":
		if _, err := s.ClaimTask(ctx, c.ID, a.N, member); err != nil {
			return 0, err
		}
	case "done":
		if t := c.Task(a.N); t != nil && t.State == Done && t.Owner == member {
			return 0, nil // a replay: it was done already
		}
		t, c2, err := s.FinishTask(ctx, c.ID, a.N, member, a.Note)
		if err != nil {
			return 0, err
		}
		if c = c2; c.Lead != member {
			text = fmt.Sprintf("@%s task #%d done: %s", c.Lead, t.ID, cmp.Or(t.Note, t.Title))
		}
	case "drop":
		if t := c.Task(a.N); t != nil && t.State == Open {
			return 0, nil
		}
		if _, err := s.DropTask(ctx, c.ID, a.N, member); err != nil {
			return 0, err
		}
	default:
		return 0, refuse(fmt.Errorf("unknown task change %q", a.Sub))
	}
	if text == "" {
		return 0, nil
	}
	p, err := s.postOnce(ctx, c, member, text, key, since)
	if err != nil {
		return 0, err
	}
	s.Notify(ctx, c, p)
	return p.Seq, nil
}

// PassNotice is the post that tells a member it leads the crew now.
func PassNotice(to string) string {
	return "@" + to + " You lead this crew now. Run baton status and baton read to catch up."
}

// postOnce posts unless a post carrying key is already in the log after since, as after a crash between
// posting and recording the op.
func (s *Store) postOnce(ctx context.Context, c *Crew, from, text, key string, since int) (Post, error) {
	posts, err := s.tail(ctx, c, since)
	if err != nil {
		return Post{}, err
	}
	if i := slices.IndexFunc(posts, func(p Post) bool { return p.Op == key }); i >= 0 {
		return posts[i], nil
	}
	return s.post(ctx, c, from, text, key)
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

// logEnd returns the seq of the newest post, or 0 for an empty log.
func (s *Store) logEnd(ctx context.Context, c *Crew) (int, error) {
	n, err := s.newest(ctx, c)
	if err != nil {
		return 0, err
	}
	g, _, err := get[segment](ctx, s.Core, segmentDoc(c.ID, n))
	if err != nil || g.First == 0 {
		return 0, err
	}
	return g.First + len(g.Posts) - 1, nil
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

// DrainLoop keeps a remote member's outbox drained until ctx ends. It backs off while the machine cannot be
// reached.
func (s *Store) DrainLoop(ctx context.Context, c *Crew, machine, member string) {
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

// MirrorLoop copies the crew to machine whenever it changes on the hub. It subscribes again when the event
// stream ends and retries a failed copy, each with backoff, until ctx ends.
func (s *Store) MirrorLoop(ctx context.Context, c *Crew, machine string) {
	ev, ok := s.Core.(hc.Events)
	if !ok {
		return
	}
	backoff := mirrorBackoff
	for ctx.Err() == nil {
		if ch, err := ev.Subscribe(ctx, hc.Watch{Docs: []string{crewDoc(c.ID) + "*"}}); err == nil {
			if s.followMirror(ctx, ch, c.ID, machine) {
				backoff = mirrorBackoff // that stream worked; start over
			}
		}
		if !sleep(ctx, backoff) {
			return
		}
		backoff = min(2*backoff, 30*time.Second)
	}
}

const mirrorBackoff = 200 * time.Millisecond

// followMirror mirrors on each burst of events until the stream ends. It reports whether any event came.
func (s *Store) followMirror(ctx context.Context, ch <-chan hc.Event, id, machine string) bool {
	var retry <-chan time.Time
	backoff := mirrorBackoff
	saw := false
	for {
		select {
		case _, open := <-ch:
			if !open {
				return saw
			}
			saw = true
			for len(ch) > 0 {
				<-ch // one copy covers a burst of changes
			}
		case <-retry:
		case <-ctx.Done():
			return saw
		}
		retry = nil
		if err := s.remirror(ctx, id, machine); err != nil {
			retry = time.After(backoff)
			backoff = min(2*backoff, 30*time.Second)
			continue
		}
		backoff = mirrorBackoff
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
