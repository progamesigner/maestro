// Package crew keeps a Maestro crew in herdr-core shared documents.
package crew

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	mrand "math/rand/v2"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/progamesigner/maestro/internal/hc"
)

// You is the person at the keyboard. It is a valid sender, recipient and lead but never a member.
const You = "you"

// Workspace modes.
const (
	Shared   = "shared"
	Worktree = "worktree"
	Readonly = "readonly"
)

const indexDoc = "maestro-index"

func crewDoc(id string) string            { return "maestro-" + id }
func segmentDoc(id string, n int) string  { return fmt.Sprintf("maestro-%s-log-%04d", id, n) }
func cursorDoc(id string) string          { return "maestro-" + id + "-cur" }
func attachmentDoc(id, key string) string { return "maestro-" + id + "-att-" + key }

var (
	idPattern   = regexp.MustCompile(`^[a-z0-9]{6}$`)
	namePattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,11}$`)
)

// Crew is the maestro-<id> document.
type Crew struct {
	ID       string             `json:"id"`
	Title    string             `json:"title"`
	Goal     string             `json:"goal,omitempty"`
	Lead     string             `json:"lead"`
	Members  map[string]*Member `json:"members"`
	Leases   []Lease            `json:"leases,omitempty"`
	Tasks    []Task             `json:"tasks,omitempty"`
	NextTask int                `json:"next_task,omitempty"`
	Segments int                `json:"segments"`
	Created  time.Time          `json:"created"`
	Closed   bool               `json:"closed,omitempty"`
}

// Member is one agent in the crew.
type Member struct {
	Name     string    `json:"name"`
	Agent    string    `json:"agent,omitempty"`
	Role     string    `json:"role,omitempty"`
	Mode     string    `json:"mode"`
	Terminal string    `json:"terminal,omitempty"`
	Joined   time.Time `json:"joined"`
	// Set when baton started the agent: where and how, so revive can start it again.
	Cwd   string `json:"cwd,omitempty"`
	On    string `json:"on,omitempty"`
	Model string `json:"model,omitempty"`
	Base  string `json:"base,omitempty"`  // the commit a worktree member branched from
	Baton string `json:"baton,omitempty"` // baton's path on machine On, when it is not "baton"
}

// MemberNames returns the member names in order.
func (c *Crew) MemberNames() []string {
	names := make([]string, 0, len(c.Members))
	for n := range c.Members {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// MemberAt returns the member bound to a terminal.
func (c *Crew) MemberAt(terminal string) *Member {
	if terminal == "" {
		return nil
	}
	for _, m := range c.Members {
		if m.Terminal == terminal {
			return m
		}
	}
	return nil
}

type index struct {
	Crews  map[string]IndexEntry `json:"crews"`
	Closes int                   `json:"closes,omitempty"` // how many crews were closed, to order them
}

// IndexEntry describes one crew in maestro-index.
type IndexEntry struct {
	Title    string    `json:"title"`
	Created  time.Time `json:"created"`
	Closed   bool      `json:"closed,omitempty"`
	ClosedAt time.Time `json:"closed_at,omitzero"`
	CloseSeq int       `json:"close_seq,omitempty"` // index.Closes when it closed; higher closed later
}

// Store reads and writes crews on one core.
type Store struct {
	Core hc.Core
	Now  func() time.Time
	// RemoteBaton is baton's path on other machines, for `baton outbox wait`; "baton" when empty.
	RemoteBaton string
	// Poll makes waits and couriers also re-check this often, for a core whose events they cannot hear
	// (MAESTRO_HUB: reads go to the hub, but events come only from the local core).
	Poll time.Duration

	mirrorMu sync.Mutex // one Mirror at a time through this Store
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
		d, err := core.DocGet(ctx, name)
		if err != nil {
			return zero, err
		}
		var v T
		if d.Exists() {
			if err := json.Unmarshal(d.Value, &v); err != nil {
				return zero, fmt.Errorf("%s: %w", name, err)
			}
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
	var v T
	d, err := core.DocGet(ctx, name)
	if err != nil || !d.Exists() {
		return v, false, err
	}
	if err := json.Unmarshal(d.Value, &v); err != nil {
		return v, false, fmt.Errorf("%s: %w", name, err)
	}
	return v, true, nil
}

// randomHex makes crew ids and attachment keys. Tests replace it to get stable output.
var randomHex = func(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)[:n]
}

// Init creates a crew. A non-empty lead must be You or a member added in the same call through first.
func (s *Store) Init(ctx context.Context, title, goal, lead string, first *Member) (*Crew, error) {
	title, goal = strings.TrimSpace(Flat(title)), strings.TrimSpace(Clean(goal))
	if title == "" {
		return nil, errors.New("a crew needs a title")
	}
	if err := capped("the title", title, MaxTitle); err != nil {
		return nil, err
	}
	if err := capped("the goal", goal, MaxTitle); err != nil {
		return nil, err
	}
	if lead == "" {
		lead = You
	}
	if first != nil {
		if err := checkMember(first); err != nil {
			return nil, err
		}
	}
	if lead != You && (first == nil || first.Name != lead) {
		return nil, fmt.Errorf("lead %q is not a member", lead)
	}
	now := s.now()
	for range 8 {
		id := randomHex(6)
		c := &Crew{ID: id, Title: title, Goal: goal, Lead: lead, Members: map[string]*Member{}, Segments: 1, Created: now}
		if first != nil {
			m := *first
			m.Joined = now
			c.Members[m.Name] = &m
		}
		if _, err := s.Core.DocSet(ctx, crewDoc(id), c, 0); errors.Is(err, hc.ErrConflict) {
			continue // the id is taken
		} else if err != nil {
			return nil, err
		}
		_, err := update(ctx, s.Core, indexDoc, func(ix *index, _ bool) error {
			if ix.Crews == nil {
				ix.Crews = map[string]IndexEntry{}
			}
			ix.Crews[id] = IndexEntry{Title: title, Created: now}
			return nil
		})
		return c, err
	}
	return nil, errors.New("could not find a free crew id")
}

// Load reads a crew.
func (s *Store) Load(ctx context.Context, id string) (*Crew, error) {
	if !idPattern.MatchString(id) {
		return nil, fmt.Errorf("%q is not a crew id", id)
	}
	c, ok, err := get[Crew](ctx, s.Core, crewDoc(id))
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("no crew %s on this core", id)
	}
	return &c, nil
}

// Open lists the crews that are not closed, newest first.
func (s *Store) Open(ctx context.Context) ([]string, error) {
	ix, _, err := get[index](ctx, s.Core, indexDoc)
	if err != nil {
		return nil, err
	}
	return ix.open(), nil
}

func (ix index) open() []string {
	var ids []string
	for id, e := range ix.Crews {
		if !e.Closed {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool {
		a, b := ix.Crews[ids[i]].Created, ix.Crews[ids[j]].Created
		return a.After(b) || a.Equal(b) && ids[i] < ids[j]
	})
	return ids
}

// Resolve picks the crew for a command: the given id, else the open crew with a member at terminal,
// else the only open crew.
func (s *Store) Resolve(ctx context.Context, id, terminal string) (*Crew, error) {
	if id != "" {
		return s.Load(ctx, id)
	}
	ids, err := s.Open(ctx)
	if err != nil {
		return nil, err
	}
	var only *Crew
	for _, id := range ids {
		c, err := s.Load(ctx, id)
		if err != nil {
			continue
		}
		if c.MemberAt(terminal) != nil {
			return c, nil
		}
		only = c
	}
	switch len(ids) {
	case 0:
		return nil, ErrNoCrew
	case 1:
		if only != nil {
			return only, nil
		}
	}
	return nil, fmt.Errorf("%d crews are open; pick one with --crew or MAESTRO_CREW", len(ids))
}

// ErrNoCrew means no crew is open on this core.
var ErrNoCrew = errors.New(`no crew is open; start one with: baton init --shape trio --title "T" --goal "G"`)

func checkMember(m *Member) error {
	if !namePattern.MatchString(m.Name) || m.Name == You || m.Name == "all" {
		return fmt.Errorf("member name %q: use 1 to 12 lowercase letters, digits or -, starting with a letter; not you or all", m.Name)
	}
	if m.Mode == "" {
		m.Mode = Shared
	}
	if !slices.Contains([]string{Shared, Worktree, Readonly}, m.Mode) {
		return fmt.Errorf("mode %q: use shared, worktree or readonly", m.Mode)
	}
	m.Role = strings.TrimSpace(Flat(m.Role))
	return errors.Join(capped("agent", m.Agent, MaxMemberWord), capped("model", m.Model, MaxMemberWord),
		capped("terminal", m.Terminal, MaxMemberWord), capped("machine", m.On, MaxMemberWord),
		capped("role", m.Role, MaxRole), capped("folder", m.Cwd, MaxCwd))
}

// Add puts a member in the crew.
func (s *Store) Add(ctx context.Context, id string, m Member) (*Crew, error) {
	if err := checkMember(&m); err != nil {
		return nil, err
	}
	m.Joined = s.now()
	c, err := update(ctx, s.Core, crewDoc(id), func(c *Crew, exists bool) error {
		if !exists {
			return fmt.Errorf("no crew %s on this core", id)
		}
		if c.Members[m.Name] != nil {
			return fmt.Errorf("%s is already in the crew", m.Name)
		}
		if len(c.Members) >= MaxMembers {
			return fmt.Errorf("the crew has %d members, the most it can", len(c.Members))
		}
		if other := c.MemberAt(m.Terminal); other != nil {
			return fmt.Errorf("terminal %s already belongs to %s", m.Terminal, other.Name)
		}
		c.Members[m.Name] = &m
		return nil
	})
	return &c, err
}

// Pass hands the lead from one member (or You) to another. Only the current lead or You may pass it.
func (s *Store) Pass(ctx context.Context, id, from, to string) (*Crew, error) {
	c, err := update(ctx, s.Core, crewDoc(id), func(c *Crew, exists bool) error {
		if !exists {
			return fmt.Errorf("no crew %s on this core", id)
		}
		if from != c.Lead && from != You {
			return fmt.Errorf("only the lead (%s) or you can pass the baton", c.Lead)
		}
		if to != You && c.Members[to] == nil {
			return fmt.Errorf("%s is not in the crew", to)
		}
		c.Lead = to
		return nil
	})
	return &c, err
}
