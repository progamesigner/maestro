package crew

import (
	"testing"
	"time"
)

// A lease left behind by a member no longer in the crew is not live; one held for the person is.
func TestLiveIgnoresLeasesOfFormerMembers(t *testing.T) {
	_, _, c := newCrew(t)
	later := t0.Add(time.Hour)
	c.Leases = []Lease{
		{Glob: "gone/**", Member: "ghost", Expires: later},
		{Glob: "mine/**", Member: You, Expires: later},
		{Glob: "eng/**", Member: "engineer", Expires: later},
	}
	l := c.Live(t0)
	if len(l) != 2 || l[0].Member != You || l[1].Member != "engineer" {
		t.Fatalf("live = %+v", l)
	}
}
