package crew

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"

	"github.com/progamesigner/maestro/internal/hc"
)

// Labels put on every terminal that belongs to a crew, so `hc events --label` follows its status.
const (
	LabelCrew   = "maestro.crew"
	LabelMember = "maestro.member"
)

// Token summarizes everything a panel shows: the crew document, the log, the cursors and each member's status.
// It changes whenever any of them does, so `baton wait --changed TOKEN` can block until it moves.
func (s *Store) Token(ctx context.Context, c *Crew) (string, error) {
	h := sha256.New()
	for _, name := range []string{crewDoc(c.ID), cursorDoc(c.ID)} {
		d, err := s.Core.DocGet(ctx, name)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(h, "%s=%d;", name, d.Version)
	}
	for n := max(c.Segments, 1); ; n++ {
		d, err := s.Core.DocGet(ctx, segmentDoc(c.ID, n))
		if err != nil {
			return "", err
		}
		if !d.Exists() {
			break
		}
		fmt.Fprintf(h, "log%d=%d;", n, d.Version)
	}
	for _, name := range c.MemberNames() {
		m := c.Members[name]
		st := "-"
		if m.Terminal != "" {
			if got, err := s.Core.Status(ctx, m.Terminal); err != nil {
				st = "gone"
			} else {
				st = got
			}
		}
		fmt.Fprintf(h, "%s:%s;", name, st)
	}
	return hex.EncodeToString(h.Sum(nil))[:16], nil
}

// Bind labels a member's terminal with its crew and name. It is best effort: an unlabeled terminal still
// receives posts, the courier just learns of its status changes later.
func Bind(ctx context.Context, t hc.Terminals, crewID string, m *Member) error {
	if m.Terminal == "" {
		return nil
	}
	return t.Label(ctx, m.Terminal, map[string]string{LabelCrew: crewID, LabelMember: m.Name})
}
