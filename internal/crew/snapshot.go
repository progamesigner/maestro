package crew

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/progamesigner/maestro/internal/hc"
)

// IdleAfter is how long a member may sit idle or done with nothing to do before it needs you.
const IdleAfter = 5 * time.Minute

// NeedsLookback is how many posts back a snapshot looks for undelivered posts and posts to you.
const NeedsLookback = 1000

// DefaultSnapshotPosts is how many posts a snapshot carries unless asked otherwise.
const DefaultSnapshotPosts = 100

// Snapshot is everything the panel draws, in the format of docs/panel.md ("Snapshot format", version 1).
type Snapshot struct {
	V        int          `json:"v"`
	Token    string       `json:"token"`
	Me       string       `json:"me"`
	Crews    []CrewRef    `json:"crews"`
	Crew     *CrewInfo    `json:"crew"`
	Members  []MemberView `json:"members"`
	NeedsYou []Need       `json:"needs_you"`
	Posts    []PostView   `json:"posts"`
	LastSeq  int          `json:"last_seq"`
	Tasks    []Task       `json:"tasks"`
	Leases   []Lease      `json:"leases"`
}

// CrewRef names one open crew, for the panel's switcher.
type CrewRef struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

// CrewInfo is the selected crew's header.
type CrewInfo struct {
	ID         string    `json:"id"`
	Title      string    `json:"title"`
	Goal       string    `json:"goal"`
	Lead       string    `json:"lead"`
	Created    time.Time `json:"created"`
	Repo       string    `json:"repo"`        // where new players work by default; empty when unset
	MaxPlayers int       `json:"max_players"` // how many players the ensemble may hold
}

// MemberView is one member with the status herdr-core reports for its terminal.
type MemberView struct {
	Name        string `json:"name"`
	Agent       string `json:"agent"`
	Role        string `json:"role"`
	Mode        string `json:"mode"`
	Terminal    string `json:"terminal"`
	Status      string `json:"status"`
	Kind        string `json:"kind"`
	Msg         string `json:"msg"`
	Progress    *int   `json:"progress"`
	Lead        bool   `json:"lead"`
	Task        *int   `json:"task"`
	Undelivered int    `json:"undelivered"`
	Leases      int    `json:"leases"`
	StartingMS  *int64 `json:"starting_ms"` // when a starting player's start began; null otherwise
}

// PostView is a post with every field present, so the panel never meets a missing key.
type PostView struct {
	Seq  int       `json:"seq"`
	From string    `json:"from"`
	To   []string  `json:"to"`
	Text string    `json:"text"`
	Att  string    `json:"att"`
	Size int       `json:"size"`
	At   time.Time `json:"at"`
	Via  string    `json:"via,omitempty"`
}

// Need types, in the order the panel lists them.
const (
	NeedBlocked = "blocked"
	NeedPost    = "post"
	NeedIdle    = "idle"
	NeedError   = "error"
)

// Need is one item under "Needs you". Which fields it carries depends on Type; every type carries SinceMS.
type Need struct {
	Type    string
	Member  string
	Kind    string
	Msg     string
	Seq     int
	From    string
	Text    string
	Since   time.Time
	SinceMS int64 // when it began to wait, in Unix milliseconds; zero when unknown
}

// MarshalJSON writes exactly the keys docs/panel.md lists for each type.
func (n Need) MarshalJSON() ([]byte, error) {
	switch n.Type {
	case NeedBlocked:
		return json.Marshal(struct {
			Type    string `json:"type"`
			Member  string `json:"member"`
			Kind    string `json:"kind"`
			Msg     string `json:"msg"`
			SinceMS int64  `json:"since_ms"`
		}{n.Type, n.Member, n.Kind, n.Msg, n.SinceMS})
	case NeedPost:
		return json.Marshal(struct {
			Type    string `json:"type"`
			Seq     int    `json:"seq"`
			From    string `json:"from"`
			Text    string `json:"text"`
			SinceMS int64  `json:"since_ms"`
		}{n.Type, n.Seq, n.From, n.Text, n.SinceMS})
	case NeedIdle:
		return json.Marshal(struct {
			Type    string    `json:"type"`
			Member  string    `json:"member"`
			Since   time.Time `json:"since"`
			SinceMS int64     `json:"since_ms"`
		}{n.Type, n.Member, n.Since, n.SinceMS})
	case NeedError:
		return json.Marshal(struct {
			Type    string `json:"type"`
			Member  string `json:"member"`
			Msg     string `json:"msg"`
			SinceMS int64  `json:"since_ms"`
		}{n.Type, n.Member, n.Msg, n.SinceMS})
	}
	return nil, fmt.Errorf("unknown need type %q", n.Type)
}

// SnapshotOptions picks the crew and the viewer.
type SnapshotOptions struct {
	Crew     string // a crew id; empty picks the crew of Terminal, else the newest open crew
	Terminal string // HC_TERMINAL_ID of the caller
	Member   string // MAESTRO_PLAYER of the caller
	Posts    int    // how many recent posts to include; zero means DefaultSnapshotPosts
}

// Snapshot assembles what the panel shows. With no open crew it returns crew null and empty lists.
func (s *Store) Snapshot(ctx context.Context, terms hc.Terminals, o SnapshotOptions) (*Snapshot, error) {
	if o.Posts <= 0 {
		o.Posts = DefaultSnapshotPosts
	}
	snap := &Snapshot{V: 1, Me: You, Crews: []CrewRef{}, Members: []MemberView{}, NeedsYou: []Need{}, Posts: []PostView{}, Tasks: []Task{}, Leases: []Lease{}}
	ix, _, err := get[index](ctx, s.Core, indexDoc)
	if err != nil {
		return nil, err
	}
	c, err := s.pick(ctx, ix.open(), o)
	if err != nil {
		return nil, err
	}
	if c == nil {
		snap.Token, err = s.IndexToken(ctx)
	} else {
		snap.Token, err = s.Token(ctx, c)
	}
	if err != nil {
		return nil, err
	}
	// Everything shown is read after the token, so a change landing in between leaves the token behind
	// (the panel's wait wakes at once) and never the snapshot.
	if ix, _, err = get[index](ctx, s.Core, indexDoc); err != nil {
		return nil, err
	}
	for _, id := range ix.open() {
		snap.Crews = append(snap.Crews, CrewRef{ID: id, Title: ix.Crews[id].Title})
	}
	if c == nil {
		return snap, nil
	}
	if c, err = s.Load(ctx, c.ID); err != nil {
		return nil, err
	}
	if o.Member != "" {
		snap.Me = o.Member
	} else if m := c.MemberAt(o.Terminal); m != nil {
		snap.Me = m.Name
	}
	snap.Crew = &CrewInfo{ID: c.ID, Title: c.Title, Goal: c.Goal, Lead: c.Lead, Created: c.Created,
		Repo: c.Repo, MaxPlayers: c.Limit()}

	cur, _, err := get[cursorState](ctx, s.Core, cursorDoc(c.ID))
	if err != nil {
		return nil, err
	}
	posts, err := s.snapshotPosts(ctx, c, cur.At, o.Posts)
	if err != nil {
		return nil, err
	}
	needs := posts[max(0, len(posts)-NeedsLookback):] // what counts toward needs does not depend on --posts
	now := s.now()
	live := c.Live(now)
	if live != nil {
		snap.Leases = live
	}
	snap.Tasks = append(snap.Tasks, c.Tasks...)

	var blocked, idle, broken []Need
	for _, name := range c.MemberNames() {
		m := c.Members[name]
		v := MemberView{Name: name, Agent: m.Agent, Role: m.Role, Mode: m.Mode, Terminal: m.Terminal, Lead: name == c.Lead}
		var since time.Time
		var sinceMS int64
		switch {
		case m.Interrupted(now):
			v.Status = "gone"
		case m.Starting != nil:
			v.Status = "starting"
			ms := m.Joined.UnixMilli()
			v.StartingMS = &ms
		case m.Terminal != "":
			t, err := terms.Get(ctx, m.Terminal)
			var he *hc.Error
			switch {
			case errors.As(err, &he) && he.Kind == "not_found":
				v.Status = "gone"
			case err != nil:
				return nil, fmt.Errorf("terminal %s of %s: %w", m.Terminal, name, err)
			case t.State == "finished":
				v.Status = "gone"
			case t.Status != nil:
				v.Status, v.Kind, v.Msg, v.Progress = t.Status.State, t.Status.Kind, t.Status.Msg, t.Status.Progress
				if t.StatusMS > 0 {
					since, sinceMS = time.UnixMilli(t.StatusMS).UTC(), t.StatusMS
				}
			}
		}
		if t := c.TaskOf(name); t != nil {
			v.Task = &t.ID
		}
		v.Undelivered = undelivered(needs, cur, name)
		for _, l := range live {
			if l.Member == name {
				v.Leases++
			}
		}
		snap.Members = append(snap.Members, v)

		switch v.Status {
		case "blocked":
			blocked = append(blocked, Need{Type: NeedBlocked, Member: name, Kind: v.Kind, Msg: v.Msg, SinceMS: sinceMS})
		case "idle", "done":
			if !since.IsZero() && now.Sub(since) > IdleAfter && v.Task == nil && v.Undelivered == 0 {
				idle = append(idle, Need{Type: NeedIdle, Member: name, Since: since, SinceMS: sinceMS})
			}
		case "gone":
			msg := "exited"
			if m.Starting != nil {
				msg = "its start was interrupted"
			}
			broken = append(broken, Need{Type: NeedError, Member: name, Msg: msg})
		case "error":
			msg := v.Msg
			if msg == "" {
				msg = "the agent reported an error"
			}
			broken = append(broken, Need{Type: NeedError, Member: name, Msg: msg, SinceMS: sinceMS})
		}
	}

	// A post to you counts until you write to its sender (or @all) after it; a reply answers only its recipients.
	answered := map[string]int{}
	all := 0
	for _, p := range needs {
		if p.From != You || p.Notice {
			continue
		}
		for _, to := range p.To {
			answered[to] = p.Seq
		}
		if slices.Contains(p.To, "all") {
			all = p.Seq
		}
	}
	var toYou []Need
	for _, p := range needs {
		if p.Seq > max(answered[p.From], all) && p.From != You && slices.Contains(p.To, You) {
			toYou = append(toYou, Need{Type: NeedPost, Seq: p.Seq, From: p.From, Text: p.Text, SinceMS: p.At.UnixMilli()})
		}
	}
	errored := map[string]bool{}
	for _, n := range broken {
		errored[n.Member] = true
	}
	broken = append(broken, refusedNeeds(needs, live, errored)...)
	for _, group := range [][]Need{blocked, toYou, idle, broken} {
		snap.NeedsYou = append(snap.NeedsYou, group...)
	}

	if len(posts) > 0 {
		snap.LastSeq = posts[len(posts)-1].Seq
	}
	for _, p := range posts[max(0, len(posts)-o.Posts):] {
		to := p.To
		if to == nil {
			to = []string{}
		}
		snap.Posts = append(snap.Posts, PostView{Seq: p.Seq, From: p.From, To: to, Text: p.Text, Att: p.Att, Size: p.Size, At: p.At.UTC(), Via: p.Via})
	}
	return snap, nil
}

// snapshotPosts reads the log back from the newest post, oldest first in the result, only as far as the snapshot
// needs: the shown posts, every member's undelivered posts and the posts to you back to your last post to @all,
// but no more than max(shown, NeedsLookback).
func (s *Store) snapshotPosts(ctx context.Context, c *Crew, cur map[string]int, shown int) ([]Post, error) {
	floor := -1 // the oldest member cursor, -1 with no members: the posts after it count as undelivered
	for name := range c.Members {
		if floor < 0 || cur[name] < floor {
			floor = cur[name]
		}
	}
	limit := max(shown, NeedsLookback)
	var posts []Post // newest first until the end
	// Only your post to @all answers every older post to you: a removed member's question has no one else
	// to prove it answered, so short of one the snapshot reads back the whole NeedsLookback.
	all := false
	err := s.backward(ctx, c, 0, func(p Post) bool {
		posts = append(posts, p)
		all = all || (p.From == You && !p.Notice && slices.Contains(p.To, "all"))
		return len(posts) < limit && (len(posts) < shown || (floor >= 0 && p.Seq > floor+1) || !all)
	})
	slices.Reverse(posts)
	return posts, err
}

// pick chooses the crew a snapshot shows, or nil when none is open.
func (s *Store) pick(ctx context.Context, open []string, o SnapshotOptions) (*Crew, error) {
	if o.Crew != "" {
		return s.Load(ctx, o.Crew)
	}
	var newest *Crew
	for _, id := range open {
		c, err := s.Load(ctx, id)
		if err != nil {
			continue
		}
		if c.MemberAt(o.Terminal) != nil {
			return c, nil
		}
		if newest == nil {
			newest = c
		}
	}
	return newest, nil
}

// IndexToken is the change token when no crew is open: it moves when maestro-index does, so a waiting panel
// learns that a crew has started.
func (s *Store) IndexToken(ctx context.Context) (string, error) {
	d, err := s.Core.DocGet(ctx, indexDoc)
	if err != nil {
		return "", err
	}
	h := sha256.Sum256(fmt.Appendf(nil, "%s=%d;", indexDoc, d.Version))
	return hex.EncodeToString(h[:])[:16], nil
}

// undelivered counts the posts for name past its delivery cursor. Snapshot and Undelivered share it.
func undelivered(posts []Post, cur cursorState, name string) int {
	n := 0
	for _, p := range posts {
		if p.Seq > cur.At[name] && p.Addressed(name) {
			n++
		}
	}
	return n
}

// Undelivered counts, for each member of c, the posts addressed to it that have not reached it yet.
func (s *Store) Undelivered(ctx context.Context, c *Crew) (map[string]int, error) {
	cur, _, err := get[cursorState](ctx, s.Core, cursorDoc(c.ID))
	if err != nil {
		return nil, err
	}
	lowest := -1
	for name := range c.Members {
		if lowest < 0 || cur.At[name] < lowest {
			lowest = cur.At[name]
		}
	}
	// Only the segments past the furthest-behind member matter.
	posts, err := s.tail(ctx, c, max(lowest, 0))
	if err != nil {
		return nil, err
	}
	out := map[string]int{}
	for name := range c.Members {
		out[name] = undelivered(posts, cur, name)
	}
	return out, nil
}
