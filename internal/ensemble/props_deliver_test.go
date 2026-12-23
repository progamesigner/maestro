package ensemble

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/progamesigner/maestro/internal/hc"
	"github.com/progamesigner/maestro/internal/hctest"
)

// schedule replays a fuzz input as posts, status changes and deliveries. Its core intercepts each Send and may
// run more of the schedule in the middle of it, as a racing courier or writer would, or change the status so
// the send fails, as a player starting to work at that moment would.
type schedule struct {
	t      *testing.T
	in     []byte
	s      *Store
	c      *Ensemble
	core   *hctest.Core
	depth  int
	posted int
	now    time.Time
	expiry int  // how many times the clock has jumped past every claim
	dead   bool // a deliverer has crashed: its core answers nothing until the step that ran it ends
	sends  []sendRecord
}

// sendRecord is one text that went in. Excused texts are the ones the design allows to repeat or land late:
// a claim ran out while the text was typed, or the deliverer crashed before it moved the cursor.
type sendRecord struct {
	terminal, text string
	excused        bool
}

// crash is the panic that kills a deliverer right after a send.
type crash struct{}

var (
	propPlayers   = []string{"pm", "engineer", "qa"}
	propTerminals = map[string]string{"pm": "t1", "engineer": "t2", "qa": "t3"}
	propStatuses  = []string{"idle", "working", "blocked", "done", "gone", hc.Background}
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
func (sc *schedule) step() (more bool) {
	b, ok := sc.next()
	if !ok {
		return false
	}
	arg, _ := sc.next()
	ctx := context.Background()
	if sc.depth == 0 {
		defer func() {
			if r := recover(); r != nil {
				if _, ok := r.(crash); !ok {
					panic(r)
				}
				sc.dead, more = false, true // a new deliverer starts with the next step
			}
		}()
	}
	switch b % 4 {
	case 0: // a post from someone to the targets in arg's bits
		from := append([]string{You}, propPlayers...)[int(arg>>5)%4]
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
	case 1: // a player's status changes
		sc.setStatus(propPlayers[int(arg)%3], propStatuses[int(arg>>2)%len(propStatuses)])
	case 2: // the courier tries one player
		sc.s.Deliver(ctx, sc.c, propPlayers[int(arg)%3])
	case 3: // time passes until every claim has run out, as when a crashed deliverer's claim expires
		sc.now = sc.now.Add(claimFor + time.Second)
		sc.expiry++
	}
	return true
}

func (sc *schedule) setStatus(player, st string) {
	term := propTerminals[player]
	if st == "gone" {
		sc.core.Kill(context.Background(), term)
		return
	}
	if st == hc.Background {
		sc.core.Report(term, hc.AgentStatus{App: "claude-code", State: "working", Msg: "1 shell still running"}, sc.now)
		return
	}
	sc.core.Report(term, hc.AgentStatus{State: st}, sc.now)
}

// sendCore checks every send and lets the schedule interleave with it. Once a deliverer has crashed, it
// fails every call, so the crashed deliverer can neither commit nor release its claim.
type sendCore struct {
	*hctest.Core
	sc *schedule
}

var errDead = errors.New("the deliverer crashed")

func (sc sendCore) DocGet(ctx context.Context, name string) (hc.Doc, error) {
	if sc.sc.dead {
		return hc.Doc{}, errDead
	}
	return sc.Core.DocGet(ctx, name)
}

func (sc sendCore) DocSet(ctx context.Context, name string, v any, version uint64) (uint64, error) {
	if sc.sc.dead {
		return 0, errDead
	}
	return sc.Core.DocSet(ctx, name, v, version)
}

func (sc sendCore) Status(ctx context.Context, terminal string) (string, error) {
	if sc.sc.dead {
		return "", errDead
	}
	return sc.Core.Status(ctx, terminal)
}

func (sc sendCore) Send(ctx context.Context, terminal, text, ifStatus string) error {
	t := sc.sc.t
	if sc.sc.dead {
		return errDead
	}
	// herdr-core takes only idle or working as a condition; a done player is sent to without one.
	word, _ := sc.Core.Status(ctx, terminal)
	if ifStatus != "idle" && !(ifStatus == "" && word == "done") && !(ifStatus == "working" && word == hc.Background) {
		t.Fatalf("sent to %s (%s) on condition %q", terminal, sc.Core.Statuses[terminal], ifStatus)
	}
	expiry, mode := sc.sc.expiry, byte(0)
	if sc.sc.depth == 0 {
		if b, ok := sc.sc.next(); ok {
			mode = b % 4
			if mode == 2 { // the send waits as long as a real one can, for a person's draft
				sc.sc.now = sc.sc.now.Add(longestSend)
			}
			sc.sc.depth++
			for range int(b>>2) % 4 { // a racing writer or courier runs first
				sc.sc.step()
			}
			sc.sc.depth--
			if mode == 1 { // the player starts working just before the text goes in
				for m, term := range propTerminals {
					if term == terminal {
						sc.sc.setStatus(m, "working")
					}
				}
			}
		}
	}
	if err := sc.Core.Send(ctx, terminal, text, ifStatus); err != nil {
		return err
	}
	sc.sc.sends = append(sc.sc.sends, sendRecord{terminal, text, mode == 3 || sc.sc.expiry != expiry})
	if mode == 3 { // the deliverer dies after the text went in, before it moves the cursor
		sc.sc.dead = true
		panic(crash{})
	}
	return nil
}

var lineSeq = regexp.MustCompile(`(?m)^\[maestro #(\d+) from `)

func checkDelivery(t *testing.T, in []byte) {
	core := hctest.New()
	sc := &schedule{t: t, in: in, core: core, now: t0}
	s := &Store{Core: sendCore{core, sc}, Now: func() time.Time { return sc.now }}
	sc.s = s
	ctx := context.Background()
	c, err := s.Init(ctx, "Props", "", "pm", &Player{Name: "pm", Agent: "claude", Terminal: "t1"})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []Player{{Name: "engineer", Agent: "codex", Terminal: "t2"}, {Name: "qa", Agent: "agy", Terminal: "t3"}} {
		if c, err = s.Add(ctx, c.ID, m); err != nil {
			t.Fatal(err)
		}
	}
	sc.c = c
	for _, m := range propPlayers {
		core.SetStatus(propTerminals[m], "working")
	}
	for sc.step() {
	}
	// Quiescence: every claim has run out, everyone is idle and the courier runs until nothing is left to send.
	sc.now = sc.now.Add(claimFor + time.Second)
	for _, m := range propPlayers {
		core.SetStatus(propTerminals[m], "idle")
	}
	for range 10 {
		moved := false
		for _, m := range propPlayers {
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
	// Each addressed post goes in exactly once, in increasing order, apart from excused texts: those may
	// repeat a post or land late, but a post found only in them has still gone in.
	for _, m := range propPlayers {
		got, excused, prev := map[int]int{}, map[int]int{}, 0
		for _, r := range sc.sends {
			if r.terminal != propTerminals[m] {
				continue
			}
			for _, sm := range lineSeq.FindAllStringSubmatch(r.text, -1) {
				n, _ := strconv.Atoi(sm[1])
				if n < 1 || n > len(posts) {
					t.Fatalf("%s received #%d, which is not in the log", m, n)
				}
				if r.excused {
					excused[n]++
					continue
				}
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
			n := got[p.Seq]
			switch {
			case !p.Addressed(m) && n+excused[p.Seq] > 0:
				t.Fatalf("%s received #%d (%s, from %s), which is not addressed to it", m, p.Seq, p.Text, p.From)
			case p.Addressed(m) && n > 1:
				t.Fatalf("%s received #%d (%s, from %s) %d times", m, p.Seq, p.Text, p.From, n)
			case p.Addressed(m) && n+excused[p.Seq] == 0 && !gone:
				t.Fatalf("%s never received #%d (%s, from %s)", m, p.Seq, p.Text, p.From)
			}
		}
	}
	if len(sc.sends) != len(core.Sent) {
		t.Fatalf("recorded %d sends, the core %d", len(sc.sends), len(core.Sent))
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
	// engineer has only background work left; a post goes in, and while it is typed a writer posts #2.
	{1, 1 | 5<<2, 0, 0b00010, 1 << 2, 0, 0b00010, 2, 1},
	// engineer idle; #1 waits a minute for a person's draft while a writer posts #2 and delivers: the writer
	// must find engineer still claimed.
	{1, 1, 0, 0b00010, 2<<2 | 2, 0, 0b00010, 2, 1},
	// engineer idle; the deliverer dies right after typing #1. Once its claim runs out #1 goes in again.
	{1, 1, 0, 0b00010, 3, 0, 0b00010, 2, 1},
	// engineer idle; every claim runs out while #1 is typed, and a writer posts #2 and delivers.
	{1, 1, 0, 0b00010, 2 << 2, 3, 0, 0, 0b00010},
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
