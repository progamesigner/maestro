package ensemble

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"testing"
	"time"

	"github.com/progamesigner/maestro/internal/hc"
)

// snapshotBody is a snapshot without its token: everything the panel draws.
func snapshotBody(t *testing.T, snap *Snapshot) string {
	t.Helper()
	cp := *snap
	cp.Token = ""
	b, err := json.Marshal(cp)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestTokenMovesWithEverySnapshotChange applies random changes of every kind the panel shows. Whenever the
// snapshot changes, its token must change too; reading the same state again must give the same token. The
// clock stands still: time alone (an idle player passing IdleAfter, a lease running out) is documented not to
// move the token.
func TestTokenMovesWithEverySnapshotChange(t *testing.T) {
	for seed := range uint64(12) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			r := rand.New(rand.NewPCG(seed, 1))
			s, core, c, _ := snapshotEnsemble(t)
			ctx := context.Background()
			players := []string{"pm", "engineer", "qa"}
			terms := []string{"t1", "t2", "t3"}
			pick := func(xs []string) string { return xs[r.IntN(len(xs))] }
			states := []string{"idle", "working", "blocked", "done", "error"}
			changes := []struct {
				name string
				do   func()
			}{
				{"post", func() {
					p, err := s.Post(ctx, c, pick(append(players, You)), "@"+pick(append(players, "all", You))+" hi")
					if err == nil {
						s.Notify(ctx, c, p)
					}
				}},
				{"deliver", func() { s.Deliver(ctx, c, pick(players)) }},
				{"status", func() {
					p := r.IntN(3) * 50
					st := hc.AgentStatus{State: pick(states), Kind: pick([]string{"", "permission", "question"}), Msg: pick([]string{"", "reading", "testing"})}
					if r.IntN(2) == 0 {
						st.Progress = &p
					}
					core.Report(pick(terms), st, t0.Add(time.Duration(r.IntN(4))*time.Second))
				}},
				{"task", func() { s.AddTask(ctx, c.ID, "pm", fmt.Sprintf("task %d", r.IntN(100)), pick(append(players, ""))) }},
				{"claim", func() { s.ClaimTask(ctx, c.ID, 1+r.IntN(4), pick(players)) }},
				{"finish", func() { s.FinishTask(ctx, c.ID, 1+r.IntN(4), pick(players), "ok") }},
				{"lease", func() { s.Lease(ctx, c.ID, pick(players), pick([]string{"src/**", "docs/**", "README.md"}), time.Hour) }},
				{"unlease", func() { s.Unlease(ctx, c.ID, pick(players), "") }},
				{"pass", func() { s.Pass(ctx, c.ID, c.Conductor, pick(append(players, You))) }},
				{"ensemble", func() { s.Init(ctx, fmt.Sprintf("Other %d", r.IntN(100)), "", You, nil) }},
				{"kill", func() { core.Kill(ctx, pick(terms)) }},
				{"join", func() {
					n := r.IntN(3)
					term := fmt.Sprintf("t%d", 7+n)
					core.Report(term, hc.AgentStatus{State: "idle"}, t0)
					s.Add(ctx, c.ID, Player{Name: fmt.Sprintf("extra%d", n), Agent: "pi", Terminal: term})
				}},
			}
			snap := func() *Snapshot {
				got, err := s.Snapshot(ctx, core, SnapshotOptions{Ensemble: c.ID})
				if err != nil {
					t.Fatal(err)
				}
				return got
			}
			prev := snap()
			changed := 0
			defer func() {
				if changed < 50 {
					t.Errorf("only %d of 150 steps changed the snapshot; the test checks too little", changed)
				}
			}()
			for i := range 150 {
				ch := changes[r.IntN(len(changes))]
				ch.do()
				var err error
				if c, err = s.Load(ctx, c.ID); err != nil {
					t.Fatal(err)
				}
				next := snap()
				if again := snap(); again.Token != next.Token || snapshotBody(t, again) != snapshotBody(t, next) {
					t.Fatalf("step %d (%s): the same state read twice gave tokens %s and %s", i, ch.name, next.Token, again.Token)
				}
				if snapshotBody(t, next) != snapshotBody(t, prev) {
					changed++
				}
				if next.Token == prev.Token && snapshotBody(t, next) != snapshotBody(t, prev) {
					t.Fatalf("step %d (%s): the snapshot changed but the token stayed %s\nbefore: %s\nafter:  %s", i, ch.name, next.Token, snapshotBody(t, prev), snapshotBody(t, next))
				}
				prev = next
			}
		})
	}
}
