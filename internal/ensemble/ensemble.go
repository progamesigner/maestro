// Package ensemble keeps a Maestro ensemble in herdr-core shared documents.
package ensemble

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	mrand "math/rand/v2"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/progamesigner/maestro/internal/hc"
	"github.com/progamesigner/maestro/internal/tasksource"
)

// You is the person at the keyboard. It is a valid sender, recipient and conductor but never a player.
const You = "you"

// Workspace modes.
const (
	Shared   = "shared"
	Worktree = "worktree"
	Readonly = "readonly"
)

const indexDoc = "maestro-ensembles"

func ensembleDoc(id string) string        { return "maestro-v2-" + id }
func segmentDoc(id string, n int) string  { return fmt.Sprintf("maestro-v2-%s-log-%04d", id, n) }
func activityDoc(id string) string        { return ensembleDoc(id) + "-activity" }
func cursorDoc(id string) string          { return "maestro-v2-" + id + "-cur" }
func attachmentDoc(id, key string) string { return "maestro-v2-" + id + "-att-" + key }

var (
	idPattern   = regexp.MustCompile(`^[a-z0-9]{6}$`)
	namePattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,11}$`)
)

// Ensemble is the maestro-v2-<id> document.
type Ensemble struct {
	TaskSource *tasksource.Config `json:"task_source,omitempty"`
	Dispatches map[int]dispatch   `json:"dispatches,omitempty"`
	Snoozes    []Snooze           `json:"snoozes,omitempty"`
	ID         string             `json:"id"`
	Title      string             `json:"title"`
	Goal       string             `json:"goal,omitempty"`
	Repo       string             `json:"repo,omitempty"` // the folder new players work in by default
	Conductor  string             `json:"conductor"`
	Players    map[string]*Player `json:"players"`
	Leases     []Lease            `json:"leases,omitempty"`
	Tasks      []Task             `json:"tasks,omitempty"`
	NextTask   int                `json:"next_task,omitempty"`
	Segments   int                `json:"segments"`
	Created    time.Time          `json:"created"`
	Closed     bool               `json:"closed,omitempty"`
	// MaxPlayers caps the players; 0 means DefaultMaxPlayers.
	MaxPlayers int `json:"max_players,omitempty"`
}

// Player is one agent in the ensemble.
type Player struct {
	Name     string    `json:"name"`
	Agent    string    `json:"agent,omitempty"`
	Role     string    `json:"role,omitempty"`
	Mode     string    `json:"mode"`
	Terminal string    `json:"terminal,omitempty"`
	Joined   time.Time `json:"joined"`
	// Set when baton started the agent: where and how, so revive can start it again.
	Cwd   string `json:"cwd,omitempty"`
	Model string `json:"model,omitempty"`
	Base  string `json:"base,omitempty"` // the commit a worktree player branched from
	// Starting is set while baton starts the agent; the seat has no terminal yet.
	Starting *Starting `json:"starting,omitempty"`
}

// PlayerNames returns the player names in order.
func (c *Ensemble) PlayerNames() []string {
	names := make([]string, 0, len(c.Players))
	for n := range c.Players {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// PlayerAt returns the player bound to a terminal.
func (c *Ensemble) PlayerAt(terminal string) *Player {
	if terminal == "" {
		return nil
	}
	for _, m := range c.Players {
		if m.Terminal == terminal {
			return m
		}
	}
	return nil
}

type index struct {
	Ensembles map[string]IndexEntry `json:"ensembles"`
	Closes    int                   `json:"closes,omitempty"` // how many ensembles were closed, to order them
}

// IndexEntry describes one ensemble in maestro-ensembles.
type IndexEntry struct {
	Title    string    `json:"title"`
	Created  time.Time `json:"created"`
	Closed   bool      `json:"closed,omitempty"`
	ClosedAt time.Time `json:"closed_at,omitzero"`
	CloseSeq int       `json:"close_seq,omitempty"` // index.Closes when it closed; higher closed later
}

// Store reads and writes ensembles on one core.
type Store struct {
	Warn func(error)
	Core hc.Core
	Now  func() time.Time
	// Poll makes waits and couriers also re-check this often, for a core whose events they cannot hear.
	Poll time.Duration
}

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

var errStop = errors.New("stop")

// update reads a document, lets fn change it, and writes it back with the version it read, retrying on conflict.
// fn returning errStop ends the update without writing.
func update[T any](ctx context.Context, core hc.Core, name string, fn func(v *T, exists bool) error) (T, error) {
	var zero T
	for attempt := range 64 {
		if attempt > 0 {
			// Writers that collided back off for a random while so they stop colliding.
			backoff := time.Duration(mrand.Int64N(int64(time.Millisecond) << min(attempt, 6)))
			select {
			case <-time.After(backoff):
			case <-ctx.Done():
				return zero, ctx.Err()
			}
		}
		v, d, err := readDoc[T](ctx, core, name)
		if err != nil {
			return zero, err
		}
		if err := fn(&v, d.Exists()); err != nil {
			return v, err
		}
		if _, err := core.DocSet(ctx, name, v, d.Version); errors.Is(err, hc.ErrConflict) {
			continue
		} else if err != nil {
			return zero, err
		}
		return v, nil
	}
	return zero, fmt.Errorf("%s: too many concurrent writers, try again", name)
}

func get[T any](ctx context.Context, core hc.Core, name string) (T, bool, error) {
	v, d, err := readDoc[T](ctx, core, name)
	return v, d.Exists() && err == nil, err
}

func readDoc[T any](ctx context.Context, core hc.Core, name string) (T, hc.Doc, error) {
	var v T
	d, err := core.DocGet(ctx, name)
	if err != nil || !d.Exists() {
		return v, d, err
	}
	// Reserve room for repeated records. JSON decoding still determines their actual count.
	switch x := any(&v).(type) {
	case *segment:
		x.Posts = make([]Post, 0, min(SegmentMaxPosts, 1+bytes.Count(d.Value, []byte(`"seq":`))))
	case *Ensemble:
		if n := bytes.Count(d.Value, []byte(`"updated":`)); n > 0 {
			x.Tasks = make([]Task, 0, n+1)
		}
	}
	if err := json.Unmarshal(d.Value, &v, jsontext.AllowDuplicateNames(true)); err != nil {
		return v, d, fmt.Errorf("%s: %w", name, err)
	}
	return v, d, nil
}

func (s *Store) updateEnsemble(ctx context.Context, id string, fn func(*Ensemble, bool) error) (Ensemble, error) {
	return update(ctx, s.Core, ensembleDoc(id), func(c *Ensemble, exists bool) error {
		if len(c.Snoozes) > 0 {
			now := s.now()
			c.Snoozes = slices.DeleteFunc(c.Snoozes, func(x Snooze) bool { return !now.Before(x.Until) })
		}
		return fn(c, exists)
	})
}

func (s *Store) change(ctx context.Context, id string, fn func(*Ensemble) error) (Ensemble, error) {
	return s.updateEnsemble(ctx, id, func(c *Ensemble, exists bool) error {
		if !exists {
			return fmt.Errorf("no ensemble %s on this core", id)
		}
		return fn(c)
	})
}

// randomHex makes ensemble ids and attachment keys. Tests replace it to get stable output.
var randomHex = func(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)[:n]
}

// Init creates an ensemble. A non-empty conductor must be You or a player added in the same call through first.
func (s *Store) Init(ctx context.Context, title, goal, conductor string, first *Player) (*Ensemble, error) {
	return s.InitWith(ctx, InitOptions{Title: title, Goal: goal, Conductor: conductor, First: first})
}

// InitOptions describes a new ensemble.
type InitOptions struct {
	TaskSource                   *tasksource.Config
	SourceItems                  []tasksource.Item
	Title, Goal, Conductor, Repo string
	First                        *Player // the conductor, when it joins at once
	MaxPlayers                   int     // 0 means DefaultMaxPlayers
}

// InitWith starts an ensemble.
func (s *Store) InitWith(ctx context.Context, o InitOptions) (*Ensemble, error) {
	title, goal, conductor, first := o.Title, o.Goal, o.Conductor, o.First
	if o.MaxPlayers != 0 {
		if err := checkLimit(o.MaxPlayers); err != nil {
			return nil, err
		}
	}
	title, goal = strings.TrimSpace(Flat(title)), strings.TrimSpace(Clean(goal))
	if title == "" {
		return nil, errors.New("an ensemble needs a title")
	}
	if err := capped("the title", title, MaxTitle); err != nil {
		return nil, err
	}
	if err := capped("the goal", goal, MaxTitle); err != nil {
		return nil, err
	}
	if conductor == "" {
		conductor = You
	}
	if first != nil {
		if err := checkPlayer(first); err != nil {
			return nil, err
		}
	}
	if conductor != You && (first == nil || first.Name != conductor) {
		return nil, fmt.Errorf("conductor %q is not a player", conductor)
	}
	now := s.now()
	for range 8 {
		id := randomHex(6)
		c := &Ensemble{ID: id, Title: title, Goal: goal, Repo: o.Repo, Conductor: conductor, Players: map[string]*Player{}, Segments: 1, Created: now,
			MaxPlayers: o.MaxPlayers}
		if first != nil {
			m := *first
			m.Joined = now
			c.Players[m.Name] = &m
		}
		if _, err := c.applySource(o.TaskSource, o.SourceItems, now); err != nil {
			return nil, err
		}
		if _, err := s.Core.DocSet(ctx, ensembleDoc(id), c, 0); errors.Is(err, hc.ErrConflict) {
			continue // the id is taken
		} else if err != nil {
			return nil, err
		}
		_, err := update(ctx, s.Core, indexDoc, func(ix *index, _ bool) error {
			if ix.Ensembles == nil {
				ix.Ensembles = map[string]IndexEntry{}
			}
			ix.Ensembles[id] = IndexEntry{Title: title, Created: now}
			return nil
		})
		return c, err
	}
	return nil, errors.New("could not find a free ensemble id")
}

// Load reads an ensemble.
func (s *Store) Load(ctx context.Context, id string) (*Ensemble, error) {
	if !idPattern.MatchString(id) {
		return nil, fmt.Errorf("%q is not an ensemble id", id)
	}
	c, ok, err := get[Ensemble](ctx, s.Core, ensembleDoc(id))
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("no ensemble %s on this core", id)
	}
	return &c, nil
}

// Open lists the ensembles that are not closed, newest first.
func (s *Store) Open(ctx context.Context) ([]string, error) {
	ix, _, err := get[index](ctx, s.Core, indexDoc)
	if err != nil {
		return nil, err
	}
	return ix.open(), nil
}

func (ix index) open() []string {
	var ids []string
	for id, e := range ix.Ensembles {
		if !e.Closed {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool {
		a, b := ix.Ensembles[ids[i]].Created, ix.Ensembles[ids[j]].Created
		return a.After(b) || a.Equal(b) && ids[i] < ids[j]
	})
	return ids
}

// Search newest first, preferring the ensemble bound to this terminal.
func (s *Store) find(ctx context.Context, ids []string, terminal string) (*Ensemble, bool) {
	var newest *Ensemble
	for _, id := range ids {
		c, err := s.Load(ctx, id)
		if err != nil {
			continue
		}
		if c.PlayerAt(terminal) != nil {
			return c, true
		}
		if newest == nil {
			newest = c
			if terminal == "" {
				break
			}
		}
	}
	return newest, false
}

// Resolve picks the ensemble for a command: the given id, else the open ensemble with a player at terminal,
// else the only open ensemble.
func (s *Store) Resolve(ctx context.Context, id, terminal string) (*Ensemble, error) {
	if id != "" {
		return s.Load(ctx, id)
	}
	ids, err := s.Open(ctx)
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, ErrNoEnsemble
	}
	if c, here := s.find(ctx, ids, terminal); here || len(ids) == 1 && c != nil {
		return c, nil
	}
	return nil, fmt.Errorf("%d ensembles are open; pick one with --ensemble or MAESTRO_ENSEMBLE", len(ids))
}

// ErrNoEnsemble means no ensemble is open on this core.
var ErrNoEnsemble = errors.New(`no ensemble is open; start one with: baton init --conductor claude --title "T" --goal "G"`)

func checkPlayer(m *Player) error {
	if !namePattern.MatchString(m.Name) || m.Name == You || m.Name == "all" {
		return fmt.Errorf("player name %q: use 1 to 12 lowercase letters, digits or -, starting with a letter; not you or all", m.Name)
	}
	if m.Mode == "" {
		m.Mode = Shared
	}
	if !slices.Contains([]string{Shared, Worktree, Readonly}, m.Mode) {
		return fmt.Errorf("mode %q: use shared, worktree or readonly", m.Mode)
	}
	m.Role = strings.TrimSpace(Flat(m.Role))
	return errors.Join(capped("agent", m.Agent, MaxPlayerWord), capped("model", m.Model, MaxPlayerWord),
		capped("terminal", m.Terminal, MaxPlayerWord),
		capped("role", m.Role, MaxRole), capped("folder", m.Cwd, MaxCwd))
}

// Add puts a player in the ensemble.
func (s *Store) Add(ctx context.Context, id string, m Player) (*Ensemble, error) {
	if err := checkPlayer(&m); err != nil {
		return nil, err
	}
	m.Joined = s.now()
	c, err := s.change(ctx, id, func(c *Ensemble) error {
		if c.Players[m.Name] != nil {
			return fmt.Errorf("%s is already in the ensemble", m.Name)
		}
		if err := c.full(); err != nil {
			return err
		}
		if other := c.PlayerAt(m.Terminal); other != nil {
			return fmt.Errorf("terminal %s already belongs to %s", m.Terminal, other.Name)
		}
		c.Players[m.Name] = &m
		return nil
	})
	return &c, err
}

// Pass hands the baton from one player (or You) to another. Only the current conductor or You may pass it.
func (s *Store) Pass(ctx context.Context, id, from, to string) (*Ensemble, error) {
	c, err := s.change(ctx, id, func(c *Ensemble) error {
		if from != c.Conductor && from != You {
			return fmt.Errorf("only the conductor (%s) or you can pass the baton", c.Conductor)
		}
		if to != You && c.Players[to] == nil {
			return fmt.Errorf("%s is not in the ensemble", to)
		}
		c.Conductor = to
		return nil
	})
	return &c, err
}
