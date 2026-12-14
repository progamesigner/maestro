//go:build e2e && soak

// The soak runs a crew of six stand-ins on two cores for a while with random posts, statuses, leases and
// tasks, kills and restarts the courier, members and core b, and then checks what every member received.
// Run it with: go test -tags 'e2e soak' -run TestSoak -timeout 60m ./e2e
// SOAK_DURATION (default 20m), SOAK_SEED (default: the clock) and SOAK_OUT (default $TMPDIR/maestro-soak-SEED)
// set its length, its random choices and where its logs go. The logs stay after the run.
package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type soakMember struct {
	name   string
	remote bool  // on core b, writing through its outbox
	core   *Core // where its agent runs and its baton calls run
	as     *Core // core with the member's environment
	state  string
	addr   string
}

// chaosSpan is a chaos action that began at from and had ended the terminals of who by to.
type chaosSpan struct {
	who      []string
	from, to time.Time
}

type soakOp struct {
	at     time.Duration
	who    string
	args   []string
	out    string
	err    string
	token  string // p<k> or t<k>, unique per post or task
	queued int    // the outbox number, for a remote member
}

type soak struct {
	t        *testing.T
	hub, lap *Core
	id       string
	members  map[string]*soakMember
	names    []string
	start    time.Time
	out      string

	mu       sync.Mutex
	log      *os.File
	ops      []*soakOp
	notes    []string // chaos and sampler observations
	spans    []chaosSpan
	k        int
	chaosing atomic.Int32 // >0 while a chaos action is in progress
	epoch    atomic.Int64 // bumps at every chaos action
}

const (
	leaseTTL = "1h"
	// Baton reads a member's status, then types; an agent that turns blocked in between can still get the post.
	blockGap = time.Second // a delivery this long after the agent reported blocked is a violation
)

var leaseGlobs = []string{"src/a/**", "src/b/**", "src/**", "docs/**"}

func TestSoak(t *testing.T) {
	dur := 20 * time.Minute
	if v := os.Getenv("SOAK_DURATION"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			t.Fatal(err)
		}
		dur = d
	}
	seed := time.Now().UnixNano()
	if v := os.Getenv("SOAK_SEED"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		seed = n
	}
	out := os.Getenv("SOAK_OUT")
	if out == "" {
		out = filepath.Join(os.TempDir(), fmt.Sprintf("maestro-soak-%d", seed))
	}
	if err := os.MkdirAll(filepath.Join(out, "agents"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Logf("soak: seed %d, %s, logs in %s", seed, dur, out)

	s := setupSoak(t, out)
	defer s.log.Close()
	s.logf("seed %d duration %s crew %s", seed, dur, s.id)

	ctx, cancel := context.WithTimeout(context.Background(), dur)
	defer cancel()
	var wg sync.WaitGroup
	for i, f := range []func(context.Context, *rand.Rand){s.actor, s.flipper, s.chaos, s.sampler} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			f(ctx, rand.New(rand.NewSource(seed+int64(i))))
		}()
	}
	wg.Wait()
	s.logf("load ends; quiescing")
	s.quiesce()
	s.check()
}

func setupSoak(t *testing.T, out string) *soak {
	hub, lap := Pair(t)
	hub.agentsOnPath()
	lap.agentsOnPath()
	if _, err := hub.Run(hub.Dir, "", hub.Baton, "install-remote", "b"); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(out, "actions.log"))
	if err != nil {
		t.Fatal(err)
	}
	s := &soak{t: t, hub: hub, lap: lap, members: map[string]*soakMember{}, start: time.Now(), out: out, log: f}

	pm := hub.Agent("pm", "idle")
	o := hub.Do(pm.Addr, "init", "--title", "Soak", "--lead-self", "--name", "pm", "--agent", "claude")
	m := regexp.MustCompile(`Crew ([a-z0-9]{6})`).FindStringSubmatch(o)
	if m == nil {
		t.Fatalf("init said %q", o)
	}
	s.id = m[1]
	s.add(&soakMember{name: "pm", core: hub, state: pm.state, addr: pm.Addr})
	// eng shares the checkout and far1 has its own worktree, so leases race between members on both cores;
	// the rest are readonly. A member on another machine cannot share the checkout.
	mode := func(name string) string {
		switch name {
		case "eng":
			return "shared"
		case "far1":
			return "worktree"
		}
		return "readonly"
	}
	for i, name := range []string{"eng", "qa", "doc"} {
		a := hub.Spawn(pm.Addr, name, agentNames[i], "idle", "--cwd", hub.Dir, "--mode", mode(name))
		s.add(&soakMember{name: name, core: hub, state: a.state, addr: a.Addr})
	}
	farRepo := lap.Repo() // far1's worktree needs a repository with a commit
	WriteFile(t, farRepo, "README.md", "soak\n")
	WriteFile(t, farRepo, ".gitignore", ".worktrees/\n")
	lap.Git(farRepo, "", "add", ".")
	lap.Git(farRepo, "", "commit", "-qm", "start")
	for i, name := range []string{"far1", "far2"} {
		cwd := lap.home
		if mode(name) == "worktree" {
			cwd = farRepo
		}
		a := lap.control(name)
		a.write("idle")
		o := hub.Do(pm.Addr, "add", name, "--agent", agentNames[i], "--spawn", "--on", "b", "--cwd", cwd, "--mode", mode(name))
		sp := spawned.FindStringSubmatch(o)
		if sp == nil || !strings.HasPrefix(sp[1], "b/") {
			t.Fatalf("add %s --on b: %q", name, o)
		}
		a.Addr = strings.TrimPrefix(sp[1], "b/")
		a.Started(agentNames[i], "idle")
		s.add(&soakMember{name: name, remote: true, core: lap, state: a.state, addr: sp[1]})
	}
	return s
}

func (s *soak) add(m *soakMember) {
	env := []string{"MAESTRO_MEMBER=" + m.name, "MAESTRO_CREW=" + s.id}
	if m.remote {
		env = append(env, "MAESTRO_OUTBOX=1")
	}
	m.as = m.core.WithEnv(env...)
	s.members[m.name] = m
	s.names = append(s.names, m.name)
}

func (s *soak) logf(format string, args ...any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fmt.Fprintf(s.log, "%8.1fs  %s\n", time.Since(s.start).Seconds(), fmt.Sprintf(format, args...))
}

func (s *soak) note(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	s.logf("NOTE %s", msg)
	s.mu.Lock()
	s.notes = append(s.notes, fmt.Sprintf("%.1fs %s", time.Since(s.start).Seconds(), msg))
	s.mu.Unlock()
}

// baton runs baton as member who and records the call.
func (s *soak) baton(who, token string, args ...string) *soakOp {
	m := s.members[who]
	out, err := m.as.Try("", args...)
	op := &soakOp{at: time.Since(s.start), who: who, args: args, out: strings.TrimSpace(out), token: token}
	if err != nil {
		op.err = err.Error()
	}
	if q := regexp.MustCompile(`Queued #(\d+) for the hub`).FindStringSubmatch(out); q != nil {
		op.queued, _ = strconv.Atoi(q[1])
	}
	s.mu.Lock()
	s.ops = append(s.ops, op)
	s.mu.Unlock()
	short := strings.Join(args, " ")
	if len(short) > 90 {
		short = short[:90] + "…"
	}
	if op.err != "" {
		s.logf("%-5s %s → ERROR %s", who, short, op.err)
	} else {
		s.logf("%-5s %s → %s", who, short, strings.ReplaceAll(op.out, "\n", " | "))
	}
	return op
}

func (s *soak) token(kind string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.k++
	return fmt.Sprintf("%s%d", kind, s.k)
}

func pick[T any](r *rand.Rand, xs []T) T { return xs[r.Intn(len(xs))] }

func sleepCtx(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

// actor makes random posts, leases and tasks as random members.
func (s *soak) actor(ctx context.Context, r *rand.Rand) {
	for sleepCtx(ctx, time.Duration(200+r.Intn(1300))*time.Millisecond) {
		who := pick(r, s.names)
		others := slices.DeleteFunc(slices.Clone(s.names), func(n string) bool { return n == who })
		switch x := r.Intn(100); {
		case x < 35:
			tok := s.token("p")
			s.baton(who, tok, "cue", fmt.Sprintf("@%s %s note from %s", pick(r, others), tok, who))
		case x < 45:
			tok := s.token("p")
			a, b := pick(r, others), pick(r, others)
			s.baton(who, tok, "cue", fmt.Sprintf("@%s @%s %s two at once", a, b, tok))
		case x < 55:
			tok := s.token("p")
			s.baton(who, tok, "tutti", tok+" everyone")
		case x < 63:
			tok := s.token("p")
			s.baton(who, tok, "cue", fmt.Sprintf("@%s %s plan: %sEND", pick(r, others), tok, strings.Repeat("detail ", 150+r.Intn(100))))
		case x < 73:
			s.baton(who, "", "lease", pick(r, leaseGlobs), "--ttl", leaseTTL)
		case x < 80:
			// Mostly drop a lease the member holds, so leases come free and other members get their turn.
			var mine []string
			if snap, err := s.snapshot(); err == nil {
				for _, l := range snap.Leases {
					if l.Member == who {
						mine = append(mine, l.Glob)
					}
				}
			}
			switch {
			case r.Intn(4) == 0:
				s.baton(who, "", "unlease")
			case len(mine) > 0 && r.Intn(5) > 0:
				s.baton(who, "", "unlease", pick(r, mine))
			default:
				s.baton(who, "", "unlease", pick(r, leaseGlobs))
			}
		case x < 88:
			tok := s.token("t")
			args := []string{"task", "add", tok + " work item"}
			if r.Intn(2) == 0 {
				args = append(args, "--to", pick(r, others))
			}
			s.baton(who, tok, args...)
		default:
			if n := s.randomTask(r); n > 0 {
				switch r.Intn(3) {
				case 0:
					s.baton(who, "", "task", "claim", strconv.Itoa(n))
				case 1:
					s.baton(who, "", "task", "done", strconv.Itoa(n), "--note", "finished by "+who)
				default:
					s.baton(who, "", "task", "drop", strconv.Itoa(n))
				}
			}
		}
	}
}

type soakTask struct {
	ID    int    `json:"id"`
	Title string `json:"title"`
	Owner string `json:"owner"`
	State string `json:"state"`
}

func (s *soak) tasks() ([]soakTask, error) {
	out, err := s.members["pm"].as.Try("", "task", "list", "--json")
	if err != nil {
		return nil, err
	}
	var ts []soakTask
	return ts, json.Unmarshal([]byte(out), &ts)
}

func (s *soak) randomTask(r *rand.Rand) int {
	ts, err := s.tasks()
	if err != nil || len(ts) == 0 {
		return 0
	}
	return pick(r, ts).ID
}

var soakStatuses = []string{"idle", "idle", "idle", "working", "working", "blocked kind=permission msg=may I run the tests", "done"}

// flipper changes random members' statuses through their control files.
func (s *soak) flipper(ctx context.Context, r *rand.Rand) {
	for sleepCtx(ctx, time.Duration(300+r.Intn(1700))*time.Millisecond) {
		m := s.members[pick(r, s.names)]
		st := pick(r, soakStatuses)
		if err := os.WriteFile(m.state, []byte(st+"\n"), 0o644); err != nil {
			s.note("write %s: %v", m.state, err)
		}
		s.logf("%-5s status %s", m.name, strings.Fields(st)[0])
	}
}

// chaos kills and restarts the courier, kills and revives a member, or restarts core b.
func (s *soak) chaos(ctx context.Context, r *rand.Rand) {
	total := time.Until(deadlineOf(ctx))
	lo, hi := max(total/20, 20*time.Second), max(total/8, 40*time.Second)
	for sleepCtx(ctx, lo+time.Duration(r.Int63n(int64(hi-lo)))) {
		s.chaosing.Add(1)
		s.epoch.Add(1)
		span := chaosSpan{from: time.Now()}
		switch r.Intn(3) {
		case 0:
			s.restartCourier(r)
		case 1:
			name := pick(r, s.names[1:])
			span.who = []string{name}
			span.to = s.killRevive(name, r)
		default:
			for _, n := range s.names {
				if s.members[n].remote {
					span.who = append(span.who, n)
				}
			}
			span.to = s.restartB(r)
		}
		if span.who != nil {
			s.mu.Lock()
			s.spans = append(s.spans, span)
			s.mu.Unlock()
		}
		s.epoch.Add(1)
		s.chaosing.Add(-1)
	}
}

func deadlineOf(ctx context.Context) time.Time {
	d, _ := ctx.Deadline()
	return d
}

func (s *soak) couriers() []string {
	out, err := s.hub.Run("", "", "hc", "ls", "--json", "--label", "maestro.kind=courier")
	if err != nil {
		s.note("hc ls couriers: %v", err)
		return nil
	}
	var ls struct {
		Terminals []struct {
			Address string `json:"address"`
		} `json:"terminals"`
	}
	json.Unmarshal([]byte(out), &ls)
	var addrs []string
	for _, x := range ls.Terminals {
		addrs = append(addrs, x.Address)
	}
	return addrs
}

func (s *soak) saveScreen(c *Core, addr, name string) {
	out, err := c.Run("", "", "hc", "read", addr, "--lines", "20000")
	if err != nil {
		s.note("read %s: %v", addr, err)
		return
	}
	f, err := os.OpenFile(filepath.Join(s.out, name), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "==== %s at %.1fs\n%s\n", addr, time.Since(s.start).Seconds(), out)
}

func (s *soak) startCourier() {
	name := "maestro-" + s.id + "-courier"
	out, err := s.hub.Run("", "", "hc", "run", "--bg", "--json", "--outlive-parent", "--name", name,
		"--label", "maestro.crew="+s.id, "--label", "maestro.kind=courier", s.hub.Baton, "courier", "--crew", s.id)
	if err != nil {
		s.note("start courier: %v", err)
		return
	}
	s.logf("CHAOS courier started: %s", strings.TrimSpace(out))
}

func (s *soak) restartCourier(r *rand.Rand) {
	cs := s.couriers()
	if len(cs) != 1 {
		s.note("before a courier restart: %d live couriers %v", len(cs), cs)
	}
	for _, c := range cs {
		s.saveScreen(s.hub, c, "couriers.txt")
		if _, err := s.hub.Run("", "", "hc", "kill", c); err != nil {
			s.note("kill courier %s: %v", c, err)
		}
		s.logf("CHAOS courier %s killed", c)
	}
	time.Sleep(time.Duration(3+r.Intn(15)) * time.Second)
	s.startCourier()
}

// killRevive returns when the kill had ended the member's terminal.
func (s *soak) killRevive(name string, r *rand.Rand) time.Time {
	s.logf("CHAOS kill and revive %s", name)
	s.baton("pm", "", "kill", name)
	ended := time.Now()
	defer s.revive(name)
	time.Sleep(time.Duration(2+r.Intn(12)) * time.Second)
	return ended
}

// revive revives a member, retrying while the core says a machine is not reachable yet.
func (s *soak) revive(name string) {
	for try := 1; try <= 6; try++ {
		op := s.baton("pm", "", "revive", name)
		if op.err == "" {
			if m := spawned.FindStringSubmatch(op.out); m != nil {
				s.mu.Lock()
				s.members[name].addr = m[1]
				s.mu.Unlock()
			}
			if try > 1 {
				s.note("revive %s took %d tries", name, try)
			}
			return
		}
		time.Sleep(2 * time.Second)
	}
	s.note("revive %s failed 6 times", name)
}

// restartB returns when core b had stopped, ending the remote members' terminals.
func (s *soak) restartB(r *rand.Rand) time.Time {
	s.logf("CHAOS restart core b")
	for _, n := range s.names {
		if m := s.members[n]; m.remote {
			s.saveScreen(s.hub, m.addr, "remote-"+n+".txt")
		}
	}
	if out, err := s.lap.Run("", "", "hc", "server", "stop"); err != nil {
		s.note("stop core b: %v %s", err, out)
	}
	stopped := time.Now()
	time.Sleep(time.Duration(3+r.Intn(10)) * time.Second)
	for _, n := range s.names {
		if s.members[n].remote {
			s.revive(n)
		}
	}
	return stopped
}

type soakSnapshot struct {
	Members []struct {
		Name        string `json:"name"`
		Status      string `json:"status"`
		Terminal    string `json:"terminal"`
		Undelivered int    `json:"undelivered"`
	} `json:"members"`
	Leases []struct {
		Glob   string `json:"glob"`
		Member string `json:"member"`
	} `json:"leases"`
	LastSeq int `json:"last_seq"`
}

func (s *soak) snapshot() (soakSnapshot, error) {
	var snap soakSnapshot
	out, err := s.members["pm"].as.Try("", "snapshot", "--json", "--posts", "1")
	if err != nil {
		return snap, err
	}
	return snap, json.Unmarshal([]byte(out), &snap)
}

// sampler flags members that stay idle with undelivered posts across two samples while no chaos ran.
func (s *soak) sampler(ctx context.Context, r *rand.Rand) {
	type seen struct {
		undelivered int
		epoch       int64
	}
	prev := map[string]seen{}
	for sleepCtx(ctx, 15*time.Second) {
		snap, err := s.snapshot()
		if err != nil {
			s.note("snapshot: %v", err)
			continue
		}
		ep := s.epoch.Load()
		calm := s.chaosing.Load() == 0
		now := map[string]seen{}
		for _, m := range snap.Members {
			if (m.Status == "idle" || m.Status == "done") && m.Undelivered > 0 && calm {
				now[m.Name] = seen{m.Undelivered, ep}
				if p, ok := prev[m.Name]; ok && p.epoch == ep && m.Undelivered >= p.undelivered {
					s.note("stranded? %s is %s with %d undelivered, as 15s ago", m.Name, m.Status, m.Undelivered)
				}
			}
		}
		prev = now
		s.logf("sample: last seq %d", snap.LastSeq)
	}
}

// quiesce restores the courier and every member, makes everyone idle, and waits for queues to drain.
func (s *soak) quiesce() {
	if cs := s.couriers(); len(cs) != 1 {
		s.note("at the end: %d live couriers %v", len(cs), cs)
		if len(cs) == 0 {
			s.startCourier()
		}
	}
	if snap, err := s.snapshot(); err == nil {
		for _, m := range snap.Members {
			if m.Status == "gone" {
				s.note("at the end %s is gone; reviving", m.Name)
				s.revive(m.Name)
			}
		}
	} else {
		s.note("snapshot at the end: %v", err)
	}
	for _, n := range s.names {
		os.WriteFile(s.members[n].state, []byte("idle\n"), 0o644)
	}
	end := time.Now().Add(3 * time.Minute)
	for time.Now().Before(end) {
		if pending := s.undrained(); len(pending) > 0 {
			s.logf("waiting for outboxes: %v", pending)
		} else if missing := s.missingDeliveries(); len(missing) > 0 {
			s.logf("waiting for %d deliveries", len(missing))
		} else {
			s.logf("quiet")
			return
		}
		time.Sleep(3 * time.Second)
	}
	s.note("did not quiesce in 3 minutes")
}

type applied struct {
	Members map[string]*struct {
		Op     int `json:"op"`
		Failed []struct {
			N   int    `json:"n"`
			Op  string `json:"op"`
			Err string `json:"err"`
		} `json:"failed"`
	} `json:"members"`
}

func (s *soak) applied() applied {
	var a struct {
		Value applied `json:"value"`
	}
	raw, err := s.hub.API("doc.get", map[string]any{"name": "maestro-" + s.id + "-applied"})
	if err == nil {
		json.Unmarshal(raw, &a)
	}
	return a.Value
}

// undrained lists remote members whose last queued op the hub has not recorded.
func (s *soak) undrained() []string {
	last := map[string]int{}
	s.mu.Lock()
	for _, op := range s.ops {
		if op.queued > 0 {
			last[op.who] = max(last[op.who], op.queued)
		}
	}
	s.mu.Unlock()
	a := s.applied()
	var out []string
	for who, n := range last {
		if m := a.Members[who]; m == nil || m.Op < n {
			got := 0
			if m != nil {
				got = m.Op
			}
			out = append(out, fmt.Sprintf("%s %d/%d", who, got, n))
		}
	}
	sort.Strings(out)
	return out
}

type soakPost struct {
	Seq  int       `json:"seq"`
	From string    `json:"from"`
	To   []string  `json:"to"`
	Text string    `json:"text"`
	Op   string    `json:"op"`
	At   time.Time `json:"at"`
}

// lostToChaos reports whether p was posted while a chaos action was ending name's terminal, before it ended. A post typed into
// a terminal that ends before the agent reads it is lost: the cursor has moved past it and revive does not
// send it again. Delivery is at most once.
func (s *soak) lostToChaos(p soakPost, name string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, sp := range s.spans {
		if slices.Contains(sp.who, name) && p.At.After(sp.from.Add(-2*time.Second)) && p.At.Before(sp.to) {
			return true
		}
	}
	return false
}

func (s *soak) posts() ([]soakPost, error) {
	out, err := s.members["pm"].as.Try("", "read", "--json")
	if err != nil {
		return nil, err
	}
	var ps []soakPost
	return ps, json.Unmarshal([]byte(out), &ps)
}

func (s *soak) addressees(p soakPost) []string {
	var out []string
	for _, n := range s.names {
		if n != p.From && (slices.Contains(p.To, n) || slices.Contains(p.To, "all")) {
			out = append(out, n)
		}
	}
	return out
}

var leadingMention = regexp.MustCompile(`^@([A-Za-z0-9_-]+)\s+`)

// issuedTo is who a post op addressed: everyone else for tutti, else the leading mentions of its text.
func (s *soak) issuedTo(op *soakOp) []string {
	if op.args[0] == "tutti" {
		return slices.DeleteFunc(slices.Clone(s.names), func(n string) bool { return n == op.who })
	}
	named := map[string]bool{}
	for text := op.args[len(op.args)-1]; ; {
		m := leadingMention.FindStringSubmatch(text)
		if m == nil {
			break
		}
		named[m[1]] = true
		text = text[len(m[0]):]
	}
	var out []string
	for _, n := range s.names {
		if named[n] && n != op.who {
			out = append(out, n)
		}
	}
	return out
}

type receipt struct {
	at    int64
	state string
	since int
	seq   int
	from  string
}

var receivedLine = regexp.MustCompile(`\[maestro #(\d+) from ([^,\]]+)`)

// receipts reads what a member's stand-in received, across all its terminals.
func (s *soak) receipts(name string) []receipt {
	b, _ := os.ReadFile(s.members[name].state + ".log")
	var out []receipt
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.SplitN(line, "\t", 4)
		if len(f) < 4 {
			continue
		}
		m := receivedLine.FindStringSubmatch(f[3])
		if m == nil {
			continue
		}
		at, _ := strconv.ParseInt(f[0], 10, 64)
		since, _ := strconv.Atoi(f[2])
		seq, _ := strconv.Atoi(m[1])
		out = append(out, receipt{at: at, state: f[1], since: since, seq: seq, from: m[2]})
	}
	return out
}

func (s *soak) missingDeliveries() []string {
	ps, err := s.posts()
	if err != nil {
		return []string{"read: " + err.Error()}
	}
	got := map[string]map[int]int{}
	for _, n := range s.names {
		got[n] = map[int]int{}
		for _, rc := range s.receipts(n) {
			got[n][rc.seq]++
		}
	}
	var missing []string
	for _, p := range ps {
		for _, n := range s.addressees(p) {
			if got[n][p.Seq] == 0 && !s.lostToChaos(p, n) {
				missing = append(missing, fmt.Sprintf("#%d to %s", p.Seq, n))
			}
		}
	}
	return missing
}

// check compares what was asked, what the hub recorded and what each stand-in received.
func (s *soak) check() {
	t := s.t
	findings := map[string][]string{}
	add := func(kind, format string, args ...any) {
		findings[kind] = append(findings[kind], fmt.Sprintf(format, args...))
	}

	ps, err := s.posts()
	if err != nil {
		t.Fatalf("read the log: %v", err)
	}
	ap := s.applied()
	failed := map[string]map[int]string{}
	knownFrom := map[string]int{} // queued ops numbered below this may have failed without a record
	for who, m := range ap.Members {
		failed[who] = map[int]string{}
		for _, f := range m.Failed {
			failed[who][f.N] = f.Err
		}
		if len(m.Failed) >= 20 {
			knownFrom[who] = m.Failed[0].N
			for _, f := range m.Failed {
				knownFrom[who] = min(knownFrom[who], f.N)
			}
			add("info", "%s has %d failed remote ops recorded, the most kept; ops before #%d are not checked", who, len(m.Failed), knownFrom[who])
		}
	}
	unknown := func(op *soakOp) bool { return op.err == "" && op.queued > 0 && op.queued < knownFrom[op.who] }
	// An op took effect if it succeeded here, or was queued and the hub did not record it as failed.
	effective := func(op *soakOp) bool {
		if op.err != "" {
			return false
		}
		if op.queued > 0 {
			_, bad := failed[op.who][op.queued]
			return !bad
		}
		return true
	}

	// Posts: each issued post is in the log once, with the right sender.
	byToken := map[string][]soakPost{}
	tokenRe := regexp.MustCompile(`\bp\d+\b`)
	for _, p := range ps {
		if tok := tokenRe.FindString(p.Text); tok != "" {
			byToken[tok] = append(byToken[tok], p)
		}
	}
	tasksByTitle := map[string]int{}
	ts, err := s.tasks()
	if err != nil {
		t.Fatalf("task list: %v", err)
	}
	for _, tk := range ts {
		tasksByTitle[strings.Fields(tk.Title)[0]]++
		if !slices.Contains([]string{"open", "claimed", "done", "dropped"}, tk.State) {
			add("task-state", "task %d %q has state %q", tk.ID, tk.Title, tk.State)
		}
		if (tk.State == "claimed" || tk.State == "done") && s.members[tk.Owner] == nil {
			add("task-owner", "task %d is %s with owner %q", tk.ID, tk.State, tk.Owner)
		}
		if tk.State == "open" && tk.Owner != "" {
			add("task-owner", "task %d is open with owner %q", tk.ID, tk.Owner)
		}
	}
	for _, op := range s.ops {
		if op.token == "" || unknown(op) {
			continue
		}
		n := len(byToken[op.token])
		if strings.HasPrefix(op.token, "t") {
			n = tasksByTitle[op.token]
		}
		want := 0
		if effective(op) {
			want = 1
		}
		if n != want {
			kind := "post-count"
			if strings.HasPrefix(op.token, "t") {
				kind = "task-count"
			}
			add(kind, "%s by %s at %.1fs (queued #%d, err %q, failed %q): %d in the hub, want %d",
				op.token, op.who, op.at.Seconds(), op.queued, op.err, failed[op.who][op.queued], n, want)
		}
		if strings.HasPrefix(op.token, "p") && n > 0 && byToken[op.token][0].From != op.who {
			add("post-sender", "%s is from %s, want %s", op.token, byToken[op.token][0].From, op.who)
		}
	}

	// Recipients: a post we issued goes to the members its text named, whatever the hub recorded as To.
	issued := map[string][]string{}
	for _, op := range s.ops {
		if strings.HasPrefix(op.token, "p") && effective(op) && !unknown(op) {
			issued[op.token] = s.issuedTo(op)
		}
	}
	for tok, want := range issued {
		if got := byToken[tok]; len(got) == 1 && !slices.Equal(s.addressees(got[0]), want) {
			add("post-to", "%s (#%d) is addressed to %v in the hub, want %v", tok, got[0].Seq, s.addressees(got[0]), want)
		}
	}

	// Deliveries: every addressee got every post once, in order, and never while it was blocked.
	bySeq := map[int]soakPost{}
	for _, p := range ps {
		bySeq[p.Seq] = p
	}
	addressed := map[string]map[int]bool{}
	for _, n := range s.names {
		addressed[n] = map[int]bool{}
	}
	for _, p := range ps {
		to := s.addressees(p)
		if tok := tokenRe.FindString(p.Text); tok != "" && issued[tok] != nil {
			to = issued[tok]
		}
		for _, n := range to {
			addressed[n][p.Seq] = true
		}
	}
	strictBlocked := 0
	for _, n := range s.names {
		rcs := s.receipts(n)
		count := map[int]int{}
		lastSeq := 0
		for _, rc := range rcs {
			count[rc.seq]++
			if !addressed[n][rc.seq] {
				add("delivery-unaddressed", "%s received #%d (from %s), not addressed to it", n, rc.seq, rc.from)
			}
			if rc.seq < lastSeq {
				add("delivery-order", "%s received #%d after #%d at %s", n, rc.seq, lastSeq, time.UnixMilli(rc.at).Format("15:04:05.000"))
			}
			lastSeq = max(lastSeq, rc.seq)
			if rc.state == "blocked" {
				strictBlocked++
				if time.Duration(rc.since)*time.Millisecond >= blockGap {
					add("delivery-blocked", "%s received #%d at %s, %dms after it reported blocked", n, rc.seq, time.UnixMilli(rc.at).Format("15:04:05.000"), rc.since)
				}
			}
		}
		for seq, c := range count {
			if c > 1 {
				add("delivery-duplicate", "%s received #%d %d times", n, seq, c)
			}
		}
		for seq := range addressed[n] {
			if count[seq] > 0 {
				continue
			}
			if p := bySeq[seq]; s.lostToChaos(p, n) {
				add("note", "%s never received #%d, posted while chaos ended its terminal", n, seq)
			} else {
				add("delivery-missing", "%s never received #%d", n, seq)
			}
		}
		add("info", "%s received %d posts, %d addressed to it", n, len(rcs), len(addressed[n]))
	}
	if strictBlocked > 0 {
		add("info", "%d deliveries reached an agent whose last report was blocked, counting those within %s", strictBlocked, blockGap)
	}

	// Leases: no two members hold overlapping globs, which baton refuses, and each member holds what its ops
	// left it.
	snap, err := s.snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	held := map[string]map[string]bool{}
	for _, l := range snap.Leases {
		if held[l.Member] == nil {
			held[l.Member] = map[string]bool{}
		}
		held[l.Member][l.Glob] = true
	}
	for i, a := range snap.Leases {
		for _, b := range snap.Leases[i+1:] {
			switch {
			case a.Member != b.Member && a.Glob == b.Glob:
				add("lease-same-glob", "%s and %s both hold %s", a.Member, b.Member, a.Glob)
			case a.Member != b.Member && globsOverlap(a.Glob, b.Glob):
				add("lease-overlap", "%s holds %s and %s holds %s", a.Member, a.Glob, b.Member, b.Glob)
			}
		}
	}
	for _, n := range s.names {
		want := map[string]bool{}
		known := true
		for _, op := range s.ops {
			if op.who == n && unknown(op) && (op.args[0] == "lease" || op.args[0] == "unlease") {
				known = false
			}
			if op.who != n || !effective(op) {
				continue
			}
			switch op.args[0] {
			case "lease":
				want[op.args[1]] = true
			case "unlease":
				if len(op.args) == 1 {
					clear(want)
				} else {
					delete(want, op.args[1])
				}
			}
		}
		if !known {
			add("info", "%s's leases are not checked: some of its lease ops have outcomes the hub no longer records", n)
		} else if !mapsEqual(want, held[n]) {
			add("lease-model", "%s holds %v, its ops leave %v", n, setKeys(held[n]), setKeys(want))
		}
	}

	// Leases race between members only if someone besides the lead ever takes one.
	tried, took := 0, 0
	for _, n := range []string{"eng", "far1"} {
		t, k := 0, 0
		for _, op := range s.ops {
			if op.who == n && op.args[0] == "lease" && !unknown(op) {
				t++
				if effective(op) {
					k++
				}
			}
		}
		add("info", "%s took %d of %d leases", n, k, t)
		tried, took = tried+t, took+k
	}
	if tried >= 5 && took == 0 {
		add("lease-coverage", "eng and far1 tried %d leases and took none", tried)
	}

	if u := s.undrained(); len(u) > 0 {
		add("outbox-undrained", "%v", u)
	}

	s.mu.Lock()
	for _, n := range s.notes {
		add("note", "%s", n)
	}
	s.mu.Unlock()

	s.dump(ps, findings)
	var kinds []string
	for k := range findings {
		kinds = append(kinds, k)
	}
	sort.Strings(kinds)
	for _, k := range kinds {
		v := findings[k]
		msg := fmt.Sprintf("%s: %d, such as %s", k, len(v), strings.Join(v[:min(3, len(v))], "; "))
		if k == "info" || k == "note" {
			t.Log(msg)
		} else {
			t.Error(msg)
		}
	}
	t.Logf("soak: %d ops, %d posts, %d tasks; findings and logs in %s", len(s.ops), len(ps), len(ts), s.out)
}

func (s *soak) dump(ps []soakPost, findings map[string][]string) {
	write := func(name string, v any) {
		b, _ := json.MarshalIndent(v, "", "  ")
		os.WriteFile(filepath.Join(s.out, name), b, 0o644)
	}
	write("posts.json", ps)
	write("applied.json", s.applied())
	if snap, err := s.members["pm"].as.Try("", "snapshot", "--json", "--posts", "0"); err == nil {
		os.WriteFile(filepath.Join(s.out, "snapshot.json"), []byte(snap), 0o644)
	}
	var b strings.Builder
	var kinds []string
	for k := range findings {
		kinds = append(kinds, k)
	}
	sort.Strings(kinds)
	for _, k := range kinds {
		fmt.Fprintf(&b, "## %s (%d)\n", k, len(findings[k]))
		for _, f := range findings[k] {
			fmt.Fprintf(&b, "- %s\n", f)
		}
	}
	os.WriteFile(filepath.Join(s.out, "findings.md"), []byte(b.String()), 0o644)
	for _, n := range s.names {
		m := s.members[n]
		if data, err := os.ReadFile(m.state + ".log"); err == nil {
			os.WriteFile(filepath.Join(s.out, "agents", n+".log"), data, 0o644)
		}
	}
	for _, c := range s.couriers() {
		s.saveScreen(s.hub, c, "couriers.txt")
	}
	for _, n := range s.names {
		s.saveScreen(s.hub, s.members[n].addr, "screen-"+n+".txt")
	}
}

func globsOverlap(a, b string) bool {
	a, b = strings.TrimSuffix(a, "**"), strings.TrimSuffix(b, "**")
	return strings.HasPrefix(a, b) || strings.HasPrefix(b, a)
}

func mapsEqual(a, b map[string]bool) bool {
	if len(a) != len(b) {
		return false
	}
	for k := range a {
		if !b[k] {
			return false
		}
	}
	return true
}

func setKeys(m map[string]bool) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
