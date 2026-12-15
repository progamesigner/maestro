package ensemble

import (
	"context"
	"strings"
	"testing"
)

func TestClose(t *testing.T) {
	s, core, c := newEnsemble(t)
	ctx := context.Background()
	if _, err := s.Close(ctx, c.ID, "engineer"); err == nil || !strings.Contains(err.Error(), "only the conductor (pm) or you") {
		t.Fatalf("a player closed the ensemble: %v", err)
	}
	got, err := s.Close(ctx, c.ID, "pm")
	if err != nil || !got.Closed {
		t.Fatalf("close = %+v, %v", got, err)
	}
	if ids, _ := s.Open(ctx); len(ids) != 0 {
		t.Fatalf("still open: %v", ids)
	}
	if !strings.Contains(core.Doc(indexDoc), `"closed":true`) {
		t.Fatalf("index = %s", core.Doc(indexDoc))
	}
	if c, _ := s.Load(ctx, c.ID); !c.Closed || len(c.Players) != 3 {
		t.Fatalf("ensemble after close = %+v", c)
	}
	if _, err := s.Close(ctx, c.ID, You); err != nil {
		t.Fatalf("closing twice: %v", err)
	}
}

func TestCouriersAreOnlyLabeledHelpers(t *testing.T) {
	_, core, c := newEnsemble(t)
	ctx := context.Background()
	core.AddTerminal("t7", map[string]string{LabelEnsemble: c.ID, LabelKind: "courier"})
	core.AddTerminal("t8", map[string]string{LabelEnsemble: "zzzzzz", LabelKind: "courier"})
	core.AddTerminal("t1", map[string]string{LabelEnsemble: c.ID, LabelPlayer: "pm"})
	got, err := Couriers(ctx, core, c.ID)
	if err != nil || len(got) != 1 || got[0].Address != "t7" {
		t.Fatalf("couriers = %+v, %v", got, err)
	}
}

func TestOpenOrdersTiesById(t *testing.T) {
	s, _, c := newEnsemble(t)
	ctx := context.Background()
	other, _ := s.Init(ctx, "Same minute", "", You, nil)
	want := []string{min(c.ID, other.ID), max(c.ID, other.ID)}
	for range 20 {
		if ids, _ := s.Open(ctx); len(ids) != 2 || ids[0] != want[0] || ids[1] != want[1] {
			t.Fatalf("open = %v, want %v", ids, want)
		}
	}
}
