package ensemble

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
	"github.com/progamesigner/maestro/internal/tasksource"
)

// IdleAfter is how long a player may sit idle or done with nothing to do before it needs you.
const IdleAfter = 5 * time.Minute
const StalledAfter = 30 * time.Minute

type TaskView struct {
	Task
	QuietMS *int64 `json:"quiet_ms"`
}

// NeedsLookback is how many posts back a snapshot looks for undelivered posts and posts to you.
const NeedsLookback = 1000

// DefaultSnapshotPosts is how many posts a snapshot carries unless asked otherwise.
const DefaultSnapshotPosts = 100

// Snapshot is everything the panel draws, in the format of docs/panel.md ("Snapshot format", version 2).
type Snapshot struct {
	Snoozed   []Need        `json:"snoozed"`
	V         int           `json:"v"`
	Token     string        `json:"token"`
	Me        string        `json:"me"`
	Ensembles []EnsembleRef `json:"ensembles"`
	Ensemble  *EnsembleInfo `json:"ensemble"`
	Players   []PlayerView  `json:"players"`
	NeedsYou  []Need        `json:"needs_you"`
	Posts     []PostView    `json:"posts"`
	LastSeq   int           `json:"last_seq"`
	Tasks     []TaskView    `json:"tasks"`
	Leases    []Lease       `json:"leases"`
}

// EnsembleRef names one open ensemble, for the panel's switcher.
type EnsembleRef struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

// EnsembleInfo is the selected ensemble's header.
type EnsembleInfo struct {
	TaskSource       *tasksource.Config `json:"task_source,omitempty"`
	ActivityTracking bool               `json:"activity_tracking"`
	ID               string             `json:"id"`
	Title            string             `json:"title"`
	Goal             string             `json:"goal"`
	Conductor        string             `json:"conductor"`
	Created          time.Time          `json:"created"`
	Repo             string             `json:"repo"`        // where new players work by default; empty when unset
	MaxPlayers       int                `json:"max_players"` // how many players the ensemble may hold
}

// PlayerView is one player with the status herdr-core reports for its terminal.
type PlayerView struct {
	Name        string `json:"name"`
	Agent       string `json:"agent"`
	Role        string `json:"role"`
	Mode        string `json:"mode"`
	Terminal    string `json:"terminal"`
	Status      string `json:"status"`
	Kind        string `json:"kind"`
	Msg         string `json:"msg"`
	Progress    *int   `json:"progress"`
	Conductor   bool   `json:"conductor"`
	Task        *int   `json:"task"`
	Undelivered int    `json:"undelivered"`
	Leases      int    `json:"leases"`
	StartingMS  *int64 `json:"starting_ms"` // when a starting player's start began; null otherwise
}

// PostView is a post with every field present, so the panel never meets a missing key.
type PostView struct {
	Options
	Answer
	Seq    int       `json:"seq"`
	From   string    `json:"from"`
	To     []string  `json:"to"`
	Text   string    `json:"text"`
	Att    string    `json:"att"`
	Size   int       `json:"size"`
	At     time.Time `json:"at"`
	Via    string    `json:"via,omitempty"`
	Notice bool      `json:"notice,omitempty"`
}

// Need types, in the order the panel lists them.
const (
	NeedBlocked = "blocked"
	NeedPost    = "post"
	NeedIdle    = "idle"
	NeedError   = "error"
	NeedStalled = "stalled"
)

// Need is one item under "Needs you". Which fields it carries depends on Type; every type carries SinceMS.
type Need struct {
	Key   string    `json:"key"`
	Until time.Time `json:"until,omitzero"`
	Task  int
	Options
	Type    string
	Player  string
	Kind    string
	Msg     string
	Seq     int
	From    string
	Text    string
	Since   time.Time
	SinceMS int64 `json:"since_ms"` // when it began to wait, in Unix milliseconds; zero when unknown
}

// MarshalJSON writes exactly the keys docs/panel.md lists for each type.
func (n Need) MarshalJSON() ([]byte, error) {
	stamp := Snooze{n.key(), n.SinceMS, n.Until}
	switch n.Type {
	case NeedBlocked:
		return json.Marshal(struct {
			Type   string `json:"type"`
			Player string `json:"player"`
			Kind   string `json:"kind"`
			Msg    string `json:"msg"`
			Snooze
		}{n.Type, n.Player, n.Kind, n.Msg, stamp})
	case NeedPost:
		return json.Marshal(struct {
			Options
			Type string `json:"type"`
			Seq  int    `json:"seq"`
			From string `json:"from"`
			Text string `json:"text"`
			Snooze
		}{n.Options, n.Type, n.Seq, n.From, n.Text, stamp})
	case NeedIdle:
		return json.Marshal(struct {
			Type   string    `json:"type"`
			Player string    `json:"player"`
			Since  time.Time `json:"since"`
			Snooze
		}{n.Type, n.Player, n.Since, stamp})
	case NeedStalled:
		return json.Marshal(struct {
			Type   string `json:"type"`
			Player string `json:"player"`
			Task   int    `json:"task"`
			Snooze
		}{n.Type, n.Player, n.Task, stamp})
	case NeedError:
		return json.Marshal(struct {
			Type   string `json:"type"`
			Player string `json:"player"`
			Msg    string `json:"msg"`
			Snooze
		}{n.Type, n.Player, n.Msg, stamp})
	}
	return nil, fmt.Errorf("unknown need type %q", n.Type)
}

// SnapshotOptions picks the ensemble and the viewer.
type SnapshotOptions struct {
	Ensemble string // an ensemble id; empty picks the ensemble of Terminal, else the newest open ensemble
	Terminal string // HC_TERMINAL_ID of the caller
	Player   string // MAESTRO_PLAYER of the caller
	Posts    int    // how many recent posts to include; zero means DefaultSnapshotPosts
}

// Snapshot assembles what the panel shows. With no open ensemble it returns ensemble null and empty lists.
func (s *Store) Snapshot(ctx context.Context, terms hc.Terminals, o SnapshotOptions) (*Snapshot, error) {
	if o.Posts <= 0 {
		o.Posts = DefaultSnapshotPosts
	}
	snap := &Snapshot{V: 2, Me: You, Ensembles: []EnsembleRef{}, Players: []PlayerView{}, NeedsYou: []Need{}, Snoozed: []Need{}, Posts: []PostView{}, Tasks: []TaskView{}, Leases: []Lease{}}
	c, err := s.PanelEnsemble(ctx, o.Ensemble, o.Terminal)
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
	ix, _, err := get[index](ctx, s.Core, indexDoc)
	if err != nil {
		return nil, err
	}
	for _, id := range ix.open() {
		snap.Ensembles = append(snap.Ensembles, EnsembleRef{ID: id, Title: ix.Ensembles[id].Title})
	}
	if c == nil {
		return snap, nil
	}
	if c, err = s.Load(ctx, c.ID); err != nil {
		return nil, err
	}
	if o.Player != "" {
		snap.Me = o.Player
	} else if m := c.PlayerAt(o.Terminal); m != nil {
		snap.Me = m.Name
	}
	snap.Ensemble = &EnsembleInfo{TaskSource: c.TaskSource, ID: c.ID, Title: c.Title, Goal: c.Goal, Conductor: c.Conductor, Created: c.Created,
		Repo: c.Repo, MaxPlayers: c.Limit()}

	cur, _, err := get[cursorState](ctx, s.Core, cursorDoc(c.ID))
	if err != nil {
		return nil, err
	}
	tracked, active, err := s.activity(ctx, terms, c.ID)
	if err != nil {
		return nil, err
	}
	snap.Ensemble.ActivityTracking = active
	activity := map[string]int64{}
	now := s.now()
	live := c.Live(now)
	if live != nil {
		snap.Leases = live
	}
	running := map[string]bool{}

	snap.Players = make([]PlayerView, 0, len(c.Players))
	var blocked, idle, broken []Need
	idleSince := map[string]int64{}
	for _, name := range c.PlayerNames() {
		m := c.Players[name]
		v := PlayerView{Name: name, Agent: m.Agent, Role: m.Role, Mode: m.Mode, Terminal: m.Terminal, Conductor: name == c.Conductor}
		var sinceMS int64
		switch {
		case m.Interrupted(now):
			if !m.Joined.IsZero() {
				sinceMS = m.Joined.UnixMilli()
			}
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
				sinceMS = t.FinishedMS
				v.Status = "gone"
			case t.Status != nil:
				v.Status, v.Kind, v.Msg, v.Progress = t.Status.State, t.Status.Kind, t.Status.Msg, t.Status.Progress
				if t.StatusMS > 0 {
					sinceMS = t.StatusMS
				}
			}
		}
		if t := c.TaskOf(name); t != nil {
			v.Task = &t.ID
		}

		for _, l := range live {
			if l.Player == name {
				v.Leases++
			}
		}
		snap.Players = append(snap.Players, v)

		activity[name] = sinceMS
		if a := tracked.Activity[name]; a.Terminal == m.Terminal {
			activity[name] = max(sinceMS, a.ChangedMS)
		}
		running[name] = v.Status == "working" || v.Status == "idle" || v.Status == "done"
		switch v.Status {
		case "blocked":
			blocked = append(blocked, Need{Type: NeedBlocked, Player: name, Kind: v.Kind, Msg: v.Msg, SinceMS: sinceMS})
		case "idle", "done":
			if sinceMS > 0 && v.Task == nil {
				idleSince[name] = sinceMS
			}
		case "gone":
			msg := "exited"
			if m.Starting != nil {
				msg = "its start was interrupted"
			}
			broken = append(broken, Need{Type: NeedError, Player: name, Msg: msg, SinceMS: sinceMS})
		case "error":
			msg := v.Msg
			if msg == "" {
				msg = "the agent reported an error"
			}
			broken = append(broken, Need{Type: NeedError, Player: name, Msg: msg, SinceMS: sinceMS})
		}
	}

	posts, err := s.snapshotPosts(ctx, c, cur.At, o.Posts, activity, running)
	if err != nil {
		return nil, err
	}
	needs := posts[max(0, len(posts)-NeedsLookback):] // what counts toward needs does not depend on --posts
	for i := range snap.Players {
		v := &snap.Players[i]
		v.Undelivered = undelivered(needs, cur, v.Name)
		if ms := idleSince[v.Name]; ms > 0 && v.Undelivered == 0 {
			since := time.UnixMilli(ms).UTC()
			if now.Sub(since) > IdleAfter {
				idle = append(idle, Need{Type: NeedIdle, Player: v.Name, Since: since, SinceMS: ms})
			}
		}
	}
	targeted := map[int]bool{}
	answered := map[string]int{}
	all := 0
	for _, p := range needs {
		if p.From != You || p.Notice {
			continue
		}
		if p.Answers != 0 {
			targeted[p.Answers] = true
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
		if !targeted[p.Seq] && p.Seq > max(answered[p.From], all) && p.From != You && slices.Contains(p.To, You) {
			toYou = append(toYou, Need{Options: p.Options, Type: NeedPost, Seq: p.Seq, From: p.From, Text: p.Text, SinceMS: p.At.UnixMilli()})
		}
	}
	errored := map[string]bool{}
	for _, n := range broken {
		errored[n.Player] = true
	}
	broken = append(broken, refusedNeeds(needs, live, errored)...)
	for _, group := range [][]Need{blocked, toYou, idle, broken} {
		snap.NeedsYou = append(snap.NeedsYou, group...)
	}

	for _, n := range broken {
		delete(running, n.Player)
	}
	for _, task := range c.Tasks {
		view := TaskView{Task: task}
		if task.State == Claimed {
			quiet := max(task.Updated.UnixMilli(), activity[task.Owner])
			view.QuietMS = &quiet
			since := quiet + StalledAfter.Milliseconds()
			if active && running[task.Owner] && now.UnixMilli() >= since {
				snap.NeedsYou = append(snap.NeedsYou, Need{Type: NeedStalled, Player: task.Owner, Task: task.ID, SinceMS: since})
			}
		}
		snap.Tasks = append(snap.Tasks, view)
	}
	snap.splitSnoozed(c.Snoozes, now)
	if len(posts) > 0 {
		snap.LastSeq = posts[len(posts)-1].Seq
	}
	snap.Posts = make([]PostView, 0, min(len(posts), o.Posts))
	for _, p := range posts[max(0, len(posts)-o.Posts):] {
		to := p.To
		if to == nil {
			to = []string{}
		}
		snap.Posts = append(snap.Posts, PostView{Options: p.Options, Answer: p.Answer, Seq: p.Seq, From: p.From, To: to, Text: p.Text, Att: p.Att, Size: p.Size, At: p.At.UTC(), Via: p.Via, Notice: p.Notice})
	}
	return snap, nil
}

// snapshotPosts reads the log back from the newest post, oldest first in the result, only as far as the snapshot
// needs: the shown posts, every player's undelivered posts and the posts to you back to your last post to @all,
// but no more than max(shown, NeedsLookback).
func (s *Store) snapshotPosts(ctx context.Context, c *Ensemble, cur map[string]int, shown int, activity map[string]int64, running map[string]bool) ([]Post, error) {
	pending := map[string]bool{}
	var oldest int64
	for _, task := range c.Tasks {
		if task.State == Claimed && running[task.Owner] {
			since := max(task.Updated.UnixMilli(), activity[task.Owner])
			if len(pending) == 0 || since < oldest {
				oldest = since
			}
			pending[task.Owner] = true
		}
	}
	floor := c.oldestCursor(cur)
	limit := max(shown, NeedsLookback)
	posts := make([]Post, 0, min(shown, SegmentMaxPosts))
	// Only your post to @all answers every older post to you: a removed player's question has no one else
	// to prove it answered, so short of one the snapshot reads back the whole NeedsLookback.
	all := false
	scanned := 0
	collecting := true
	err := s.backward(ctx, c, 0, func(p Post) bool {
		// Keep looking for owner activity past the visible window without retaining older posts.
		scanned++
		if scanned <= NeedsLookback && pending[p.From] {
			activity[p.From] = max(activity[p.From], p.At.UnixMilli())
			delete(pending, p.From)
		}
		if collecting {
			posts = append(posts, p)
			all = all || (p.From == You && !p.Notice && slices.Contains(p.To, "all"))
			collecting = len(posts) < limit && (len(posts) < shown || (floor >= 0 && p.Seq > floor+1) || !all)
		}
		return collecting || (scanned < NeedsLookback && len(pending) > 0 && p.At.UnixMilli() > oldest)
	})
	slices.Reverse(posts)
	return posts, err
}

// PanelEnsemble lets snapshot and wait follow the same ensemble, or the index when none is open.
func (s *Store) PanelEnsemble(ctx context.Context, id, terminal string) (*Ensemble, error) {
	if id != "" {
		return s.Load(ctx, id)
	}
	ids, err := s.Open(ctx)
	if err != nil {
		return nil, err
	}
	c, _ := s.find(ctx, ids, terminal)
	return c, nil
}

// IndexToken is the change token when no ensemble is open: it moves when maestro-ensembles does, so a waiting panel
// learns that an ensemble has started.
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

func (c *Ensemble) oldestCursor(at map[string]int) int {
	oldest := -1
	for name := range c.Players {
		if oldest < 0 || at[name] < oldest {
			oldest = at[name]
		}
	}
	return oldest
}

// Undelivered counts, for each player of c, the posts addressed to it that have not reached it yet.
func (s *Store) Undelivered(ctx context.Context, c *Ensemble) (map[string]int, error) {
	cur, _, err := get[cursorState](ctx, s.Core, cursorDoc(c.ID))
	if err != nil {
		return nil, err
	}
	lowest := c.oldestCursor(cur.At)
	// Only the segments past the furthest-behind player matter.
	posts, err := s.tail(ctx, c, max(lowest, 0))
	if err != nil {
		return nil, err
	}
	out := map[string]int{}
	for name := range c.Players {
		out[name] = undelivered(posts, cur, name)
	}
	return out, nil
}
