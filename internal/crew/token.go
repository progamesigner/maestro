package crew

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/progamesigner/maestro/internal/hc"
)

// Labels put on every terminal that belongs to a crew, so `hc events --label` follows its status.
const (
	LabelCrew   = "maestro.crew"
	LabelMember = "maestro.member"
)

// Token summarizes everything a panel shows: the index, the crew document, the log, the cursors and each
// member's full status record. It changes whenever any of them does, so `baton wait --changed TOKEN` can block
// until it moves. Time alone (an idle member passing 5 minutes, a lease expiring) does not move it, and
// neither do delivery claims, which change the cursor document several times per delivery.
func (s *Store) Token(ctx context.Context, c *Crew) (string, error) {
	h := sha256.New()
	for _, name := range []string{indexDoc, crewDoc(c.ID)} {
		d, err := s.Core.DocGet(ctx, name)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(h, "%s=%d;", name, d.Version)
	}
	cur, _, err := get[cursorState](ctx, s.Core, cursorDoc(c.ID))
	if err != nil {
		return "", err
	}
	fmt.Fprintf(h, "cursors=%v;", cur.At) // fmt sorts map keys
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
		fmt.Fprintf(h, "%s:%s;", name, s.statusKey(ctx, c.Members[name].Terminal))
	}
	return hex.EncodeToString(h.Sum(nil))[:16], nil
}

// statusKey describes a terminal's status record for the token. It reads the whole record when the core
// serves terminals, as every real and fake core does, and only the status word otherwise.
func (s *Store) statusKey(ctx context.Context, terminal string) string {
	if terminal == "" {
		return "-"
	}
	terms, ok := s.Core.(hc.Terminals)
	if !ok {
		st, err := s.Core.Status(ctx, terminal)
		if err != nil {
			return "gone"
		}
		return st
	}
	t, err := terms.Get(ctx, terminal)
	if errors.Is(err, hc.ErrUnreachable) {
		return "?"
	}
	if err != nil || t.State == "finished" {
		return "gone"
	}
	if t.Status == nil {
		return ""
	}
	progress := -1
	if t.Status.Progress != nil {
		progress = *t.Status.Progress
	}
	b, _ := json.Marshal([]any{t.Status.State, t.Status.Kind, t.Status.Msg, progress, t.StatusMS})
	return string(b)
}

// Bind labels a member's terminal with its crew and name. It is best effort: an unlabeled terminal still
// receives posts, the courier just learns of its status changes later.
func Bind(ctx context.Context, t hc.Terminals, crewID string, m *Member) error {
	if m.Terminal == "" {
		return nil
	}
	return t.Label(ctx, m.Terminal, map[string]string{LabelCrew: crewID, LabelMember: m.Name})
}
