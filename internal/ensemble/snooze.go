package ensemble

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/progamesigner/maestro/internal/hc"
)

type Snooze struct {
	Key     string    `json:"key"`
	SinceMS int64     `json:"since_ms"`
	Until   time.Time `json:"until,omitzero"`
}

func (n Need) key() string {
	switch n.Type {
	case NeedPost:
		return "post:" + strconv.Itoa(n.Seq)
	case NeedStalled:
		return "stalled:" + strconv.Itoa(n.Task)
	}
	if n.Key != "" {
		return n.Key
	}
	return n.Type + ":" + n.Player
}

func (snap *Snapshot) splitSnoozed(entries []Snooze, now time.Time) {
	active := make(map[string]Snooze, len(entries))
	for _, entry := range entries {
		if entry.SinceMS > 0 && now.Before(entry.Until) {
			active[entry.Key] = entry
		}
	}
	needs := snap.NeedsYou
	snap.NeedsYou = needs[:0]
	for _, n := range needs {
		n.Key = n.key()
		if entry, ok := active[n.Key]; ok && n.Type != NeedBlocked && entry.SinceMS == n.SinceMS {
			n.Until = entry.Until
			snap.Snoozed = append(snap.Snoozed, n)
		} else {
			snap.NeedsYou = append(snap.NeedsYou, n)
		}
	}
}

// A zero duration clears a snooze even if the original need has since resolved.
func (s *Store) Snooze(ctx context.Context, terms hc.Terminals, id, key string, duration time.Duration) error {
	var entry Snooze
	if duration != 0 {
		snap, err := s.Snapshot(ctx, terms, SnapshotOptions{Ensemble: id, Posts: 1})
		if err != nil {
			return err
		}
		for _, n := range append(snap.NeedsYou, snap.Snoozed...) {
			if n.Key != key {
				continue
			}
			if n.Type == NeedBlocked {
				return errors.New("cannot snooze a blocked player waiting for you")
			}
			if n.SinceMS <= 0 {
				return errors.New("cannot snooze without a start time")
			}
			entry = Snooze{Key: key, SinceMS: n.SinceMS, Until: s.now().Add(duration)}
			break
		}
		if entry.Key == "" {
			return fmt.Errorf("no current need %q", key)
		}
	}
	_, err := s.change(ctx, id, func(c *Ensemble) error {
		c.Snoozes = slices.DeleteFunc(c.Snoozes, func(x Snooze) bool { return x.Key == key })
		if duration != 0 {
			c.Snoozes = append(c.Snoozes, entry)
		}
		return nil
	})
	return err
}
