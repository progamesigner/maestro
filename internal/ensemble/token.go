package ensemble

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"

	"github.com/progamesigner/maestro/internal/hc"
)

// Labels put on every terminal that belongs to an ensemble, so `hc events --label` follows its status.
const (
	LabelEnsemble = "maestro.ensemble"
	LabelPlayer   = "maestro.player"
)

// Token summarizes everything a panel shows: the index, the ensemble document, the log, the cursors and each
// player's full status record. It changes whenever any of them does, so `baton wait --changed TOKEN` can block
// until it moves. Time alone (an idle player passing 5 minutes, a lease expiring) does not move it, and
// neither do delivery claims, which change the cursor document several times per delivery.
func (s *Store) Token(ctx context.Context, c *Ensemble) (string, error) {
	h := sha256.New()
	for _, name := range []string{indexDoc, ensembleDoc(c.ID)} {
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
	if terms, ok := s.Core.(hc.Terminals); ok {
		_, active, err := s.activity(ctx, terms, c.ID)
		if err != nil {
			return "", err
		}
		if active {
			fmt.Fprint(h, "tracking;")
		}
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
	for _, name := range c.PlayerNames() {
		fmt.Fprintf(h, "%s:%s;", name, s.statusKey(ctx, c.Players[name].Terminal))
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
	if err != nil {
		return "gone"
	}
	if t.State == "finished" {
		return fmt.Sprintf("finished:%d", t.FinishedMS)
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

// Bind labels a player's terminal with its ensemble and name. It is best effort: an unlabeled terminal still
// receives posts, the courier just learns of its status changes later.
func Bind(ctx context.Context, t hc.Terminals, ensembleID string, m *Player) error {
	if m.Terminal == "" {
		return nil
	}
	return t.Label(ctx, m.Terminal, map[string]string{LabelEnsemble: ensembleID, LabelPlayer: m.Name})
}
