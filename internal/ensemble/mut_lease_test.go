package ensemble

import (
	"testing"
	"time"
)

// A lease left behind by a player no longer in the ensemble is not live; one held for the person is.
func TestLiveIgnoresLeasesOfFormerPlayers(t *testing.T) {
	_, _, c := newEnsemble(t)
	later := t0.Add(time.Hour)
	c.Leases = []Lease{
		{Glob: "gone/**", Player: "ghost", Expires: later},
		{Glob: "mine/**", Player: You, Expires: later},
		{Glob: "eng/**", Player: "engineer", Expires: later},
	}
	l := c.Live(t0)
	if len(l) != 2 || l[0].Player != You || l[1].Player != "engineer" {
		t.Fatalf("live = %+v", l)
	}
}
