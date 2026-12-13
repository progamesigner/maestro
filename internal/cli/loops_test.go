package cli

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/progamesigner/maestro/internal/crew"
	"github.com/progamesigner/maestro/internal/hc"
)

// serialConn answers one call at a time, like hc.Client, whose lock spans a whole request.
type serialConn struct {
	hc.Full
	mu *sync.Mutex
}

func (s serialConn) Exec(ctx context.Context, spec hc.ExecSpec) (hc.ExecResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.Full.Exec(ctx, spec)
}

func (s serialConn) DocGet(ctx context.Context, name string) (hc.Doc, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.Full.DocGet(ctx, name)
}

func (s serialConn) DocSet(ctx context.Context, name string, value any, version uint64) (uint64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.Full.DocSet(ctx, name, value, version)
}

func (s serialConn) On(machine string) hc.Core {
	return serialCore{s.Full.(hc.Machines).On(machine), s.mu}
}

type serialCore struct {
	hc.Core
	mu *sync.Mutex
}

func (s serialCore) DocGet(ctx context.Context, name string) (hc.Doc, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.Core.DocGet(ctx, name)
}

func (s serialCore) DocSet(ctx context.Context, name string, value any, version uint64) (uint64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.Core.DocSet(ctx, name, value, version)
}

// remoteMember adds lap at lap/t7, recording baton's path there when given.
func remoteMember(h *harness, id, baton string) {
	h.t.Helper()
	m := crew.Member{Name: "lap", Terminal: "lap/t7", Mode: crew.Worktree, On: "lap", Cwd: "/srv", Agent: "codex", Baton: baton}
	if _, err := (&crew.Store{Core: h.core}).Add(context.Background(), id, m); err != nil {
		h.t.Fatal(err)
	}
}

// outboxWaits answers each outbox wait only when its ctx ends, and records which baton ran it; the probe
// is answered by probe.
func outboxWaits(h *harness, probe func() (hc.ExecResult, error)) func() []string {
	var mu sync.Mutex
	var ran []string
	h.core.ExecFunc = func(ctx context.Context, spec hc.ExecSpec) (hc.ExecResult, error) {
		if spec.Argv[0] == "sh" {
			return probe()
		}
		mu.Lock()
		ran = append(ran, spec.Argv[0])
		mu.Unlock()
		<-ctx.Done()
		return hc.ExecResult{}, ctx.Err()
	}
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(ran)
	}
}

func fastLoops(t *testing.T) {
	old := loopBackoff
	loopBackoff = 5 * time.Millisecond
	t.Cleanup(func() { loopBackoff = old })
}

func soon(t *testing.T, k *bg, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Second); !cond(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("never: %s; courier said %q", what, k.out.String())
		}
	}
}

// An open outbox wait must not hold up the mirror: a post on the hub reaches lap while lap's wait runs.
func TestCourierMirrorsWhileAnOutboxWaitIsOpen(t *testing.T) {
	h := newHarness(t)
	id := h.crew()
	lap := h.core.AddMachine("lap")
	remoteMember(h, id, "")
	h.conn = func(f hc.Full) hc.Full { return serialConn{f, &sync.Mutex{}} }
	waits := outboxWaits(h, func() (hc.ExecResult, error) { return hc.ExecResult{Code: 1}, nil })
	k := h.start("courier", "--crew", id)
	defer k.stop()
	soon(t, k, "an outbox wait", func() bool { return len(waits()) > 0 })
	h.ok("cue", "@lap", "while you wait")
	soon(t, k, "the post on lap", func() bool {
		c, err := (&crew.Store{Core: lap}).Load(context.Background(), id)
		if err != nil {
			return false
		}
		posts, _ := (&crew.Store{Core: lap}).Posts(context.Background(), c, 0)
		return len(posts) == 1
	})
}

// A dial or a probe that fails is tried again; the outbox wait then runs with the installed baton.
func TestCourierRetriesTheDialAndTheProbe(t *testing.T) {
	fastLoops(t)
	h := newHarness(t)
	id := h.crew()
	h.core.AddMachine("lap")
	remoteMember(h, id, "")
	var mu sync.Mutex
	dials, probes := 0, 0
	h.dialErr = func() error {
		mu.Lock()
		defer mu.Unlock()
		if dials++; dials == 2 { // the first is the courier's own; the next, a loop's
			return errors.New("hc connect: core is starting")
		}
		return nil
	}
	waits := outboxWaits(h, func() (hc.ExecResult, error) {
		mu.Lock()
		defer mu.Unlock()
		if probes++; probes == 1 {
			return hc.ExecResult{}, errors.New("machine lap is asleep")
		}
		return hc.ExecResult{Stdout: []byte("/home/me/.local/bin/baton")}, nil
	})
	k := h.start("courier", "--crew", id)
	defer k.stop()
	soon(t, k, "an outbox wait with the installed baton", func() bool {
		return slices.Contains(waits(), "/home/me/.local/bin/baton")
	})
	if out := k.out.String(); !strings.Contains(out, "core is starting; trying again") || !strings.Contains(out, "lap is asleep; trying again") {
		t.Fatalf("courier said %q", out)
	}
	if slices.Contains(waits(), "baton") {
		t.Fatalf("waited with plain baton after a failed probe: %q", waits())
	}
}

// The path given to add --remote-baton is recorded, and a courier started without it collects with it.
func TestCourierUsesTheMembersBaton(t *testing.T) {
	h := newHarness(t)
	id := h.crew()
	h.core.AddMachine("lap")
	probeAnswers(h, "")
	h.ok("add", "lap", "--agent", "codex", "--spawn", "--on", "lap", "--mode", "readonly", "--cwd", "/srv", "--remote-baton", "/opt/bin/baton")
	if m := h.member(id, "lap"); m.Baton != "/opt/bin/baton" {
		t.Fatalf("recorded %q", m.Baton)
	}
	h.core.SetStatus(h.member(id, "lap").Terminal, "idle")
	waits := outboxWaits(h, func() (hc.ExecResult, error) { return hc.ExecResult{Code: 1}, nil })
	k := h.start("courier", "--crew", id)
	defer k.stop()
	soon(t, k, "an outbox wait with /opt/bin/baton", func() bool { return slices.Contains(waits(), "/opt/bin/baton") })
}

// A remote member started again is told where baton is, as its first brief was.
func TestReviveOnAMachineKeepsTheBatonNote(t *testing.T) {
	h := newHarness(t)
	id := h.crew()
	h.core.AddMachine("box")
	probeAnswers(h, "/home/me/.local/bin/baton")
	h.ok("add", "qa", "--agent", "codex", "--spawn", "--on", "box", "--mode", "readonly", "--cwd", "/srv/shop")
	h.ok("kill", "qa", "--force")
	h.ok("revive", "qa")
	run := h.core.Runs[len(h.core.Runs)-1]
	if brief := run.Spec.Argv[len(run.Spec.Argv)-1]; !strings.Contains(brief, "baton is /home/me/.local/bin/baton") {
		t.Fatalf("revived brief lacks the path:\n%s", brief)
	}
	if m := h.member(id, "qa"); m.Terminal != run.Address {
		t.Fatalf("qa at %s, ran %s", m.Terminal, run.Address)
	}
}

// An outbox wait that finds no baton is logged once, not swallowed, and the next probe's path is used.
func TestCourierLogsAMissingBatonAndProbesAgain(t *testing.T) {
	fastLoops(t)
	h := newHarness(t)
	id := h.crew()
	h.core.AddMachine("lap")
	remoteMember(h, id, "")
	var mu sync.Mutex
	probes, missing := 0, 0
	var ran []string
	h.core.ExecFunc = func(ctx context.Context, spec hc.ExecSpec) (hc.ExecResult, error) {
		mu.Lock()
		defer mu.Unlock()
		if spec.Argv[0] == "sh" {
			if probes++; probes < 4 { // installed only after a few failed waits
				return hc.ExecResult{Code: 1}, nil
			}
			return hc.ExecResult{Stdout: []byte("/home/me/.local/bin/baton")}, nil
		}
		ran = append(ran, spec.Argv[0])
		if spec.Argv[0] == "baton" {
			missing++
			return hc.ExecResult{Code: 127, Stderr: []byte("sh: baton: not found")}, nil
		}
		mu.Unlock()
		<-ctx.Done()
		mu.Lock()
		return hc.ExecResult{}, ctx.Err()
	}
	k := h.start("courier", "--crew", id)
	defer k.stop()
	soon(t, k, "an outbox wait with the installed baton", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return slices.Contains(ran, "/home/me/.local/bin/baton")
	})
	mu.Lock()
	n := missing
	mu.Unlock()
	out := k.out.String()
	if n < 2 || strings.Count(out, "baton not found") != 1 || !strings.Contains(out, "sh: baton: not found") {
		t.Fatalf("after %d failed waits the courier said %q", n, out)
	}
	if !strings.Contains(out, "outbox on lap with /home/me/.local/bin/baton") {
		t.Fatalf("courier said %q", out)
	}
}

// Revive records the baton it found, so the courier collects with it without probing on its own.
func TestReviveRecordsTheBatonItFinds(t *testing.T) {
	h := newHarness(t)
	id := h.crew()
	h.core.AddMachine("box")
	probeAnswers(h, "")
	h.ok("add", "qa", "--agent", "codex", "--spawn", "--on", "box", "--mode", "readonly", "--cwd", "/srv/shop")
	if m := h.member(id, "qa"); m.Baton != "" {
		t.Fatalf("recorded %q before baton was installed", m.Baton)
	}
	h.ok("kill", "qa", "--force")
	probeAnswers(h, "/home/me/.local/bin/baton")
	h.ok("revive", "qa")
	if m := h.member(id, "qa"); m.Baton != "/home/me/.local/bin/baton" {
		t.Fatalf("revive recorded %q", m.Baton)
	}
}
