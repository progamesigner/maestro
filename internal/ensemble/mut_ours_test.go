package ensemble

import (
	"context"
	"testing"
)

// A live terminal of this ensemble labelled for another player is not this player's, even with a folder on record:
// close and remove must never stop qa's agent as engineer's.
func TestOursNeedsThePlayersOwnLabel(t *testing.T) {
	_, core, c := newEnsemble(t)
	m := c.Players["engineer"]
	m.Cwd = "/repo"
	core.AddTerminal(m.Terminal, map[string]string{LabelEnsemble: c.ID, LabelPlayer: "qa"})
	if ours, owner := Ours(context.Background(), core, c.ID, m); ours || owner != "" {
		t.Fatalf("Ours = %v, %q for a terminal labelled qa", ours, owner)
	}
	core.AddTerminal(m.Terminal, map[string]string{LabelEnsemble: c.ID, LabelPlayer: "engineer"})
	if ours, _ := Ours(context.Background(), core, c.ID, m); !ours {
		t.Fatal("engineer's own terminal is not ours")
	}
}
