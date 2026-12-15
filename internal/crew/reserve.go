package crew

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// DefaultMaxPlayers is the player limit of an ensemble that never set one.
const DefaultMaxPlayers = 4

// StartTimeout is how long a starting seat may go without a heartbeat before it counts as interrupted.
const StartTimeout = 60 * time.Second

// BeatEvery is how often a start renews its seat's heartbeat.
var BeatEvery = 15 * time.Second

// Starting marks a seat whose agent is being started: the start that holds Token owns it.
type Starting struct {
	Token string    `json:"token"`
	Beat  time.Time `json:"beat"`
}

// Limit is how many players the ensemble may hold, the conductor and exited players included.
func (c *Crew) Limit() int {
	if c.MaxPlayers > 0 {
		return c.MaxPlayers
	}
	return DefaultMaxPlayers
}

// full refuses one more player.
func (c *Crew) full() error {
	if n := len(c.Members); n >= c.Limit() {
		return fmt.Errorf("The ensemble has %d of %d players. Ask @you to run: baton limit %d", n, c.Limit(), n+1)
	}
	return nil
}

// Interrupted reports a starting seat whose start has stopped renewing its heartbeat.
func (m *Member) Interrupted(now time.Time) bool {
	return m.Starting != nil && now.Sub(m.Starting.Beat) > StartTimeout
}

func checkLimit(n int) error {
	if n < 1 || n > MaxMembers {
		return fmt.Errorf("a player limit must be 1 to %d", MaxMembers)
	}
	return nil
}

// Reserve takes a seat for a player before its agent starts, so a refusal starts nothing.
// It returns the token that Seat, Beat and Unreserve must show.
func (s *Store) Reserve(ctx context.Context, id string, m Member) (string, error) {
	if err := checkMember(&m); err != nil {
		return "", err
	}
	token := randomHex(16)
	now := s.now()
	m.Terminal, m.Joined, m.Starting = "", now, &Starting{Token: token, Beat: now}
	_, err := update(ctx, s.Core, crewDoc(id), func(c *Crew, exists bool) error {
		if !exists {
			return fmt.Errorf("no ensemble %s on this core", id)
		}
		if c.Members[m.Name] != nil {
			return fmt.Errorf("%s is already in the ensemble", m.Name)
		}
		if err := c.full(); err != nil {
			return err
		}
		c.Members[m.Name] = &m
		return nil
	})
	return token, err
}

// starting returns the seat that the start holding token owns.
func starting(c *Crew, name, token string) (*Member, error) {
	m := c.Members[name]
	if m == nil || m.Starting == nil || m.Starting.Token != token {
		return nil, fmt.Errorf("the seat reserved for %s was released meanwhile", name)
	}
	return m, nil
}

// Beat renews the heartbeat of the seat that token holds.
func (s *Store) Beat(ctx context.Context, id, name, token string) error {
	now := s.now()
	_, err := update(ctx, s.Core, crewDoc(id), func(c *Crew, exists bool) error {
		m, err := starting(c, name, token)
		if err != nil {
			return err
		}
		m.Starting.Beat = now
		return nil
	})
	return err
}

// Seat finishes a start: the player, as started, takes the seat that token holds.
func (s *Store) Seat(ctx context.Context, id string, m Member, token string) (*Crew, error) {
	if err := checkMember(&m); err != nil {
		return nil, err
	}
	c, err := update(ctx, s.Core, crewDoc(id), func(c *Crew, exists bool) error {
		old, err := starting(c, m.Name, token)
		if err != nil {
			return err
		}
		if other := c.MemberAt(m.Terminal); other != nil {
			return fmt.Errorf("terminal %s already belongs to %s", m.Terminal, other.Name)
		}
		m.Joined, m.Starting = old.Joined, nil
		c.Members[m.Name] = &m
		return nil
	})
	return &c, err
}

// Unreserve frees the seat that token holds, after a start that failed; a seat it no longer holds stays.
func (s *Store) Unreserve(ctx context.Context, id, name, token string) error {
	_, err := update(ctx, s.Core, crewDoc(id), func(c *Crew, exists bool) error {
		if _, err := starting(c, name, token); err != nil {
			return errStop
		}
		delete(c.Members, name)
		return nil
	})
	if errors.Is(err, errStop) {
		return nil
	}
	return err
}

// SetLimit changes how many players the ensemble may hold.
func (s *Store) SetLimit(ctx context.Context, id string, n int) (*Crew, error) {
	if err := checkLimit(n); err != nil {
		return nil, err
	}
	c, err := update(ctx, s.Core, crewDoc(id), func(c *Crew, exists bool) error {
		if !exists {
			return fmt.Errorf("no ensemble %s on this core", id)
		}
		c.MaxPlayers = n
		return nil
	})
	return &c, err
}
