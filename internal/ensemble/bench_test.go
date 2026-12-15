package ensemble

import (
	"context"
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/progamesigner/maestro/internal/hc"
	"github.com/progamesigner/maestro/internal/hctest"
)

// countingCore counts the document bytes a command reads, the cost that grows with the log, and which documents.
type countingCore struct {
	*hctest.Core
	bytes int
	read  map[string]bool
}

func (c *countingCore) DocGet(ctx context.Context, name string) (hc.Doc, error) {
	d, err := c.Core.DocGet(ctx, name)
	c.bytes += len(d.Value)
	if c.read != nil {
		c.read[name] = true
	}
	return d, err
}

// benchEnsemble is an ensemble of three whose log holds posts posts, written straight into full segments. Every tenth
// post is from you; each player's cursor sits five posts behind the newest.
func benchEnsemble(b testing.TB, posts int) (*Store, *countingCore, *Ensemble) {
	return longEnsemble(b, posts, 10)
}

// longEnsemble is benchEnsemble with a post from you every youEvery posts, or none when youEvery is zero.
func longEnsemble(b testing.TB, posts, youEvery int) (*Store, *countingCore, *Ensemble) {
	b.Helper()
	ctx := context.Background()
	core := &countingCore{Core: hctest.New()}
	s := &Store{Core: core, Now: func() time.Time { return t0 }}
	c, err := s.Init(ctx, "Bench", "", "pm", &Player{Name: "pm", Agent: "claude", Terminal: "t1"})
	if err != nil {
		b.Fatal(err)
	}
	for _, m := range []Player{{Name: "engineer", Terminal: "t2"}, {Name: "qa", Terminal: "t3"}} {
		if c, err = s.Add(ctx, c.ID, m); err != nil {
			b.Fatal(err)
		}
	}
	for _, t := range []string{"t1", "t2", "t3"} {
		core.Report(t, hc.AgentStatus{State: "working"}, t0)
	}
	core.Statuses = map[string]string{"t1": "working", "t2": "idle", "t3": "working"}
	names := []string{"pm", "engineer", "qa", You}
	n := 0
	for seq := 1; seq <= posts; seq += SegmentMaxPosts {
		n++
		g := segment{First: seq}
		for i := seq; i <= posts && i < seq+SegmentMaxPosts; i++ {
			from, to := names[i%3], names[(i+1)%4]
			if youEvery > 0 && i%youEvery == 0 {
				from, to = You, "all"
			}
			g.Posts = append(g.Posts, Post{Seq: i, From: from, To: []string{to}, Text: fmt.Sprintf("@%s post %d about the cart", to, i), At: t0})
		}
		if _, err := core.DocSet(ctx, segmentDoc(c.ID, n), g, 0); err != nil {
			b.Fatal(err)
		}
	}
	if _, err := core.DocSet(ctx, cursorDoc(c.ID), cursorState{At: map[string]int{"pm": posts - 5, "engineer": posts - 5, "qa": posts - 5}}, 0); err != nil {
		b.Fatal(err)
	}
	s.bumpSegments(ctx, c.ID, n)
	if c, err = s.Load(ctx, c.ID); err != nil {
		b.Fatal(err)
	}
	return s, core, c
}

// sizes are the log lengths each benchmark compares: a cost flat in total posts is the same at both.
var sizes = []int{100, 10000}

func eachSize(b *testing.B, run func(b *testing.B, s *Store, core *countingCore, c *Ensemble, posts int)) {
	for _, posts := range sizes {
		b.Run("posts="+strconv.Itoa(posts), func(b *testing.B) {
			s, core, c := benchEnsemble(b, posts)
			core.bytes = 0
			b.ResetTimer()
			run(b, s, core, c, posts)
			b.ReportMetric(float64(core.bytes)/float64(b.N), "docB/op")
		})
	}
}

func BenchmarkSnapshot(b *testing.B) {
	eachSize(b, func(b *testing.B, s *Store, core *countingCore, c *Ensemble, _ int) {
		for b.Loop() {
			if _, err := s.Snapshot(context.Background(), core, SnapshotOptions{Ensemble: c.ID}); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkReadPost(b *testing.B) {
	eachSize(b, func(b *testing.B, s *Store, _ *countingCore, c *Ensemble, posts int) {
		for b.Loop() {
			if _, _, err := s.Read(context.Background(), c, posts/2+1); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkPostsSince(b *testing.B) {
	eachSize(b, func(b *testing.B, s *Store, _ *countingCore, c *Ensemble, posts int) {
		for b.Loop() {
			if got, err := s.Posts(context.Background(), c, posts-10); err != nil || len(got) != 10 {
				b.Fatal(len(got), err)
			}
		}
	})
}

func BenchmarkDeliver(b *testing.B) {
	eachSize(b, func(b *testing.B, s *Store, core *countingCore, c *Ensemble, posts int) {
		ctx := context.Background()
		for b.Loop() {
			if d := s.Deliver(ctx, c, "engineer"); d.Err != nil || d.Posts == 0 {
				b.Fatal(d)
			}
			b.StopTimer()
			before := core.bytes
			update(ctx, core, cursorDoc(c.ID), func(cur *cursorState, _ bool) error {
				cur.At["engineer"] = posts - 5
				return nil
			})
			core.bytes = before
			b.StartTimer()
		}
	})
}

func BenchmarkToken(b *testing.B) {
	eachSize(b, func(b *testing.B, s *Store, _ *countingCore, c *Ensemble, _ int) {
		for b.Loop() {
			if _, err := s.Token(context.Background(), c); err != nil {
				b.Fatal(err)
			}
		}
	})
}

// BenchmarkTaskDone adds and finishes one task in an ensemble that has finished tasks tasks before.
func BenchmarkTaskDone(b *testing.B) {
	for _, tasks := range []int{100, 3000} {
		b.Run("tasks="+strconv.Itoa(tasks), func(b *testing.B) {
			s, core, c := benchEnsemble(b, 10)
			ctx := context.Background()
			for range tasks {
				t, err := s.AddTask(ctx, c.ID, "pm", "an old task with a title of ordinary length", "engineer")
				if err != nil {
					b.Fatal(err)
				}
				if _, _, err := s.FinishTask(ctx, c.ID, t.ID, "engineer", "merged"); err != nil {
					b.Fatal(err)
				}
			}
			core.bytes = 0
			b.ResetTimer()
			for b.Loop() {
				t, err := s.AddTask(ctx, c.ID, "pm", "a new task", "engineer")
				if err != nil {
					b.Fatal(err)
				}
				if _, _, err := s.FinishTask(ctx, c.ID, t.ID, "engineer", "merged"); err != nil {
					b.Fatal(err)
				}
				if _, err := s.Snapshot(ctx, core, SnapshotOptions{Ensemble: c.ID}); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportMetric(float64(core.bytes)/float64(b.N), "docB/op")
		})
	}
}
