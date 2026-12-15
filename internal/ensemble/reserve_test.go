package ensemble

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/progamesigner/maestro/internal/hctest"
)

func TestReserveKeepsToThePlayerLimit(t *testing.T) {
	s, _, c := newEnsemble(t) // pm, engineer, qa
	ctx := context.Background()
	if c.Limit() != DefaultMaxPlayers {
		t.Fatalf("limit = %d, want the default %d", c.Limit(), DefaultMaxPlayers)
	}
	if _, err := s.Reserve(ctx, c.ID, Player{Name: "ui", Agent: "claude"}); err != nil {
		t.Fatal(err)
	}
	full := "The ensemble has 4 of 4 players. Ask @you to run: baton limit 5"
	if _, err := s.Reserve(ctx, c.ID, Player{Name: "docs", Agent: "claude"}); err == nil || err.Error() != full {
		t.Fatalf("a fifth reservation: %v", err)
	}
	if _, err := s.Add(ctx, c.ID, Player{Name: "docs", Agent: "claude", Terminal: "t9"}); err == nil || err.Error() != full {
		t.Fatalf("a fifth player bound by terminal: %v", err)
	}
	if _, err := s.SetLimit(ctx, c.ID, 5); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Reserve(ctx, c.ID, Player{Name: "docs", Agent: "claude"}); err != nil {
		t.Fatalf("after baton limit 5: %v", err)
	}
	if _, err := s.SetLimit(ctx, c.ID, 0); err == nil {
		t.Fatal("a limit of 0 was taken")
	}
	if _, err := s.SetLimit(ctx, c.ID, MaxPlayers+1); err == nil {
		t.Fatal("a limit over MaxPlayers was taken")
	}
}

func TestConcurrentReservesTakeOneLastSeat(t *testing.T) {
	s, _, c := newEnsemble(t)
	ctx := context.Background()
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, name := range []string{"ui", "docs"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = s.Reserve(ctx, c.ID, Player{Name: name, Agent: "claude"})
		}()
	}
	wg.Wait()
	if (errs[0] == nil) == (errs[1] == nil) {
		t.Fatalf("want exactly one seat: %v / %v", errs[0], errs[1])
	}
}

func TestSeatAndUnreserveNeedTheToken(t *testing.T) {
	s, _, c := newEnsemble(t)
	ctx := context.Background()
	tok, err := s.Reserve(ctx, c.ID, Player{Name: "ui", Agent: "claude", Mode: Worktree})
	if err != nil {
		t.Fatal(err)
	}
	got, _ := s.Load(ctx, c.ID)
	if m := got.Players["ui"]; m.Starting == nil || m.Terminal != "" || m.Mode != Worktree {
		t.Fatalf("reserved seat = %+v", m)
	}
	if _, err := s.Seat(ctx, c.ID, Player{Name: "ui", Terminal: "t7"}, "wrong"); err == nil {
		t.Fatal("seated with a wrong token")
	}
	if err := s.Unreserve(ctx, c.ID, "ui", "wrong"); err != nil {
		t.Fatal(err)
	}
	if got, _ = s.Load(ctx, c.ID); got.Players["ui"] == nil {
		t.Fatal("a wrong token freed the seat")
	}
	if _, err := s.Seat(ctx, c.ID, Player{Name: "ui", Agent: "claude", Mode: Worktree, Terminal: "t7", Cwd: "/w"}, tok); err != nil {
		t.Fatal(err)
	}
	got, _ = s.Load(ctx, c.ID)
	if m := got.Players["ui"]; m.Starting != nil || m.Terminal != "t7" || m.Cwd != "/w" || !m.Joined.Equal(t0) {
		t.Fatalf("seated = %+v", m)
	}
	if err := s.Unreserve(ctx, c.ID, "ui", tok); err != nil {
		t.Fatal(err)
	}
	if got, _ = s.Load(ctx, c.ID); got.Players["ui"] == nil {
		t.Fatal("unreserve removed a seated player")
	}
}

func TestAStartingSeatIsRemovedOnlyOnceItsStartStopsBeating(t *testing.T) {
	s, _, c := newEnsemble(t)
	ctx := context.Background()
	now := t0
	s.Now = func() time.Time { return now }
	old, err := s.Reserve(ctx, c.ID, Player{Name: "ui", Agent: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Remove(ctx, c.ID, "ui"); err == nil || !strings.Contains(err.Error(), "ui is still starting") {
		t.Fatalf("removed a starting seat: %v", err)
	}
	// A slow checkout keeps beating: three minutes in, the seat is still starting.
	for range 12 {
		now = now.Add(15 * time.Second)
		if err := s.Beat(ctx, c.ID, "ui", old); err != nil {
			t.Fatal(err)
		}
	}
	got, _ := s.Load(ctx, c.ID)
	if got.Players["ui"].Interrupted(now) {
		t.Fatal("a 180-second start that keeps beating counts as interrupted")
	}
	if _, err := s.Remove(ctx, c.ID, "ui"); err == nil {
		t.Fatal("removed a seat whose start still beats")
	}
	now = now.Add(StartTimeout + time.Second)
	if _, err := s.Remove(ctx, c.ID, "ui"); err != nil {
		t.Fatalf("remove after the start went quiet: %v", err)
	}
	// The same name is reserved again; the old start's late steps must not touch the new seat.
	fresh, err := s.Reserve(ctx, c.ID, Player{Name: "ui", Agent: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Seat(ctx, c.ID, Player{Name: "ui", Agent: "claude", Terminal: "t8"}, old); err == nil {
		t.Fatal("the old start took the new seat")
	}
	if err := s.Beat(ctx, c.ID, "ui", old); err == nil {
		t.Fatal("the old start beat on the new seat")
	}
	if err := s.Unreserve(ctx, c.ID, "ui", old); err != nil {
		t.Fatal(err)
	}
	got, _ = s.Load(ctx, c.ID)
	if m := got.Players["ui"]; m == nil || m.Agent != "codex" || m.Starting == nil || m.Starting.Token != fresh {
		t.Fatalf("new seat = %+v", m)
	}
}

func TestInitKeepsTheRepositoryAndLimit(t *testing.T) {
	s := &Store{Core: hctest.New(), Now: func() time.Time { return t0 }}
	c, err := s.InitWith(context.Background(), InitOptions{Title: "Shop", Goal: "Ship", Repo: "/src/shop", MaxPlayers: 6})
	if err != nil {
		t.Fatal(err)
	}
	if c.Repo != "/src/shop" || c.Limit() != 6 || c.Conductor != You {
		t.Fatalf("ensemble = %+v", c)
	}
	if _, err := s.InitWith(context.Background(), InitOptions{Title: "Shop", MaxPlayers: MaxPlayers + 1}); err == nil {
		t.Fatal("init took a limit over MaxPlayers")
	}
}

func TestSnapshotShowsStartingSeats(t *testing.T) {
	s, core, c := newEnsemble(t)
	ctx := context.Background()
	now := t0
	s.Now = func() time.Time { return now }
	if _, err := s.Reserve(ctx, c.ID, Player{Name: "ui", Agent: "claude"}); err != nil {
		t.Fatal(err)
	}
	view := func() (PlayerView, []Need, *EnsembleInfo) {
		snap, err := s.Snapshot(ctx, core, SnapshotOptions{Ensemble: c.ID})
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range snap.Players {
			if m.Name == "ui" {
				return m, snap.NeedsYou, snap.Ensemble
			}
		}
		t.Fatal("ui is missing")
		return PlayerView{}, nil, nil
	}
	m, needs, info := view()
	if m.Status != "starting" || m.StartingMS == nil || *m.StartingMS != t0.UnixMilli() || len(needs) != 0 {
		t.Fatalf("starting seat = %+v, needs %+v", m, needs)
	}
	if info.MaxPlayers != DefaultMaxPlayers || info.Repo != "" {
		t.Fatalf("ensemble info = %+v", info)
	}
	now = now.Add(StartTimeout + time.Second)
	m, needs, _ = view()
	if m.Status != "gone" || m.StartingMS != nil || len(needs) != 1 || needs[0].Msg != "its start was interrupted" {
		t.Fatalf("interrupted seat = %+v, needs %+v", m, needs)
	}
}
