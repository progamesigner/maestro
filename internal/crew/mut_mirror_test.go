package crew

import (
	"context"
	"testing"
)

// Two hub processes mirror to lap at once. B copies a newer crew and records it while A, which copied an
// older one, is about to record; A's record must keep B's newer version, or the next Mirror copies again.
func TestMirrorRecordKeepsANewerCopyFromAFasterProcess(t *testing.T) {
	s, hub, c, lap := remoteCrew(t)
	ctx := context.Background()
	if _, err := s.Mirror(ctx, c, "lap"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Add(ctx, c.ID, Member{Name: "mid", Terminal: "t8"}); err != nil {
		t.Fatal(err)
	}
	b := &Store{Core: hub, Now: s.Now}
	raced := false
	hub.BeforeSet = func(name string) {
		if name != mirrorDoc(c.ID) || raced {
			return
		}
		raced = true
		if _, err := s.Add(ctx, c.ID, Member{Name: "late", Terminal: "t9"}); err != nil {
			t.Error(err)
		}
		if _, err := b.Mirror(ctx, c, "lap"); err != nil {
			t.Error(err)
		}
	}
	_, err := s.Mirror(ctx, c, "lap")
	hub.BeforeSet = nil
	if err != nil || !raced {
		t.Fatalf("mirror: %v, raced %v", err, raced)
	}
	remote, err := lap.DocGet(ctx, crewDoc(c.ID))
	if err != nil {
		t.Fatal(err)
	}
	rec, _, _ := get[mirrorRecord](ctx, hub, mirrorDoc(c.ID))
	if got := rec.Machines["lap"].Docs[crewDoc(c.ID)].Remote; got != remote.Version {
		t.Fatalf("the record says lap has version %d of the crew; lap has %d", got, remote.Version)
	}
}
