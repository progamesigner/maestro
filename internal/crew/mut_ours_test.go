package crew

import (
	"context"
	"testing"
)

// A live terminal of this crew labelled for another member is not this member's, even with a folder on record:
// close and remove must never stop qa's agent as engineer's.
func TestOursNeedsTheMembersOwnLabel(t *testing.T) {
	_, core, c := newCrew(t)
	m := c.Members["engineer"]
	m.Cwd = "/repo"
	core.AddTerminal(m.Terminal, map[string]string{LabelCrew: c.ID, LabelMember: "qa"})
	if ours, owner := Ours(context.Background(), core, c.ID, m); ours || owner != "" {
		t.Fatalf("Ours = %v, %q for a terminal labelled qa", ours, owner)
	}
	core.AddTerminal(m.Terminal, map[string]string{LabelCrew: c.ID, LabelMember: "engineer"})
	if ours, _ := Ours(context.Background(), core, c.ID, m); !ours {
		t.Fatal("engineer's own terminal is not ours")
	}
}
