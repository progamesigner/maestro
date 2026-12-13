package crew

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/progamesigner/maestro/internal/hctest"
)

// schedule replays a fuzz input as posts, status changes and deliveries. Its core intercepts each Send and may
// run more of the schedule in the middle of it, as a racing courier or writer would, or change the status so
// the send fails, as a member starting to work at that moment would.
type schedule struct {
	t      *testing.T
	in     []byte
	s      *Store
	c      *Crew
	core   *hctest.Core
	depth  int
	posted int
}

var (
	propMembers   = []string{"pm", "engineer", "qa"}
	propTerminals = map[string]string{"pm": "t1", "engineer": "t2", "qa": "t3"}
	propStatuses  = []string{"idle", "working", "blocked", "done", "gone"}
	propTargets   = []string{"pm", "engineer", "qa", "all", "you"}
)

func (sc *schedule) next() (byte, bool) {
	if len(sc.in) == 0 {
		return 0, false
	}
	b := sc.in[0]
	sc.in = sc.in[1:]
	return b, true
}

// step runs one action. It reports false when the input is used up.
func (sc *schedule) step() bool {
	b, ok := sc.next()
	if !ok {
		return false
	}
	arg, _ := sc.next()
	ctx := context.Background()
	switch b % 3 {
	case 0: // a post from someone to the targets in arg's bits
		from := append([]string{You}, propMembers...)[int(arg>>5)%4]
		var to []string
		for i, n := range propTargets {
			if arg&(1<<i) != 0 {
				to = append(to, "@"+n)
			}
		}
		if len(to) == 0 {
			to = []string{"@all"}
		}
		sc.posted++
		p, err := sc.s.Post(ctx, sc.c, from, fmt.Sprintf("%s note %d", strings.Join(to, " "), sc.posted))
		if err != nil {
			sc.t.Fatalf("post: %v", err)
		}
		sc.s.Notify(ctx, sc.c, p)
	case 1: // a member's status changes
		sc.setStatus(propMembers[int(arg)%3], propStatuses[int(arg>>2)%len(propStatuses)])
	case 2: // the courier tries one member
		sc.s.Deliver(ctx, sc.c, propMembers[int(arg)%3])
	}
	return true
}

func (sc *schedule) setStatus(member, st string) {
	term := propTerminals[member]
	if st == "gone" {
		sc.core.Kill(context.Background(), term)
		return
	}
	sc.core.SetStatus(term, st)
}

// sendCore checks every send and lets the schedule interleave with it.
type sendCore struct {
	*hctest.Core
	sc *schedule
}

func (sc sendCore) Send(ctx context.Context, terminal, text, ifStatus string) error {
	t := sc.sc.t
	// herdr-core takes only idle or working as a condition; a done member is sent to without one.
	if ifStatus != "idle" && !(ifStatus == "" && sc.Core.Statuses[terminal] == "done") {
		t.Fatalf("sent to %s (%s) on condition %q", terminal, sc.Core.Statuses[terminal], ifStatus)
	}
	if sc.sc.depth == 0 {
		if b, ok := sc.sc.next(); ok {
			sc.sc.depth++
			for range int(b>>2) % 4 { // a racing writer or courier runs first
				sc.sc.step()
			}
			sc.sc.depth--
			if b%4 == 1 { // the member starts working just before the text goes in
				for m, term := range propTerminals {
					if term == terminal {
						sc.sc.setStatus(m, "working")
					}
				}
			}
		}
	}
	return sc.Core.Send(ctx, terminal, text, ifStatus)
}

var lineSeq = regexp.MustCompile(`(?m)^\[maestro #(\d+) from `)

func checkDelivery(t *testing.T, in []byte) {
	core := hctest.New()
	sc := &schedule{t: t, in: in, core: core}
	s := &Store{Core: sendCore{core, sc}, Now: func() time.Time { return t0 }}
	sc.s = s
	ctx := context.Background()
	c, err := s.Init(ctx, "Props", "", "pm", &Member{Name: "pm", Agent: "claude", Terminal: "t1"})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []Member{{Name: "engineer", Agent: "codex", Terminal: "t2"}, {Name: "qa", Agent: "agy", Terminal: "t3"}} {
		if c, err = s.Add(ctx, c.ID, m); err != nil {
			t.Fatal(err)
		}
	}
	sc.c = c
	for _, m := range propMembers {
		core.SetStatus(propTerminals[m], "working")
	}
	for sc.step() {
	}
	// Quiescence: everyone is idle and the courier runs until nothing is left to send.
	for _, m := range propMembers {
		core.SetStatus(propTerminals[m], "idle")
	}
	for range 10 {
		moved := false
		for _, m := range propMembers {
			if d := s.Deliver(ctx, c, m); d.Posts > 0 || d.Err != nil {
				moved = true
			}
		}
		if !moved {
			break
		}
	}

	posts, err := s.Posts(ctx, c, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range propMembers {
		got, prev := map[int]int{}, 0
		for _, text := range core.SentTo(propTerminals[m]) {
			for _, sm := range lineSeq.FindAllStringSubmatch(text, -1) {
				n, _ := strconv.Atoi(sm[1])
				got[n]++
				if n <= prev {
					t.Fatalf("%s received #%d after #%d", m, n, prev)
				}
				prev = n
			}
		}
		// A killed terminal stays finished, as on a real core, so it gets nothing after it ended.
		gone := finished(core, propTerminals[m])
		for _, p := range posts {
			want := 0
			if p.Addressed(m) {
				want = 1
			}
			if got[p.Seq] != want && !(gone && got[p.Seq] == 0) {
				t.Fatalf("%s received #%d (%s, from %s) %d times, want %d", m, p.Seq, p.Text, p.From, got[p.Seq], want)
			}
		}
		for n := range got {
			if n < 1 || n > len(posts) {
				t.Fatalf("%s received #%d, which is not in the log", m, n)
			}
		}
	}
}

func finished(core *hctest.Core, terminal string) bool {
	t, err := core.Get(context.Background(), terminal)
	return err == nil && t.State == "finished"
}

var deliverySeeds = [][]byte{
	{},
	{0, 0b00010, 2, 1},              // a post to engineer, who is working; the courier tries
	{1, 1, 0, 0b00110, 2, 1, 2, 1},  // engineer idle, a post, delivered, then tried again
	{1, 2 | 2<<2, 0, 0b00100, 2, 2}, // qa blocked: nothing may go in
	// engineer idle; a post goes in, but while it is typed a racing writer posts again and the courier
	// delivers that one; then engineer starts working, so the first send fails.
	{1, 1, 0, 0b00010, 1<<2 | 1, 0, 0b00010, 0},
	// engineer done; a post goes in without a send condition.
	{1, 1 | 3<<2, 0, 0b00010, 2, 1},
	// engineer idle; while #1 is typed a writer posts #2 and tries to deliver it: #2 must not go first.
	{1, 1, 0, 0b00010, 1 << 2, 0, 0b00010},
}

func TestDeliverySeeds(t *testing.T) {
	for _, in := range deliverySeeds {
		checkDelivery(t, in)
	}
}

func FuzzDelivery(f *testing.F) {
	for _, in := range deliverySeeds {
		f.Add(in)
	}
	f.Fuzz(checkDelivery)
}
