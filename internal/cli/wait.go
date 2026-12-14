package cli

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/progamesigner/maestro/internal/crew"
	"github.com/progamesigner/maestro/internal/hc"
)

func init() {
	commands["wait"] = (*runner).wait
	commands["courier"] = (*runner).courier
}

// exitError ends baton with a specific exit code.
type exitError struct {
	code int
	err  error
}

func (e exitError) Error() string { return e.err.Error() }
func (e exitError) Unwrap() error { return e.err }

// errTimeout is how a wait that ran out of time ends: exit 3, so scripts can tell it from a failure.
var errTimeout = exitError{3, errors.New("timed out")}

// courierSweep is how often a courier re-checks every member in case an event was lost.
var courierSweep = 30 * time.Second

// hubPoll is how often waits and couriers re-check under MAESTRO_HUB, where they cannot hear the hub's events.
var hubPoll = 2 * time.Second

func (r *runner) pollHub() {
	if r.Getenv("MAESTRO_HUB") != "" {
		r.st.Poll = hubPoll
	}
}

func (r *runner) wait(args []string) error {
	fs, id := r.flags("wait")
	since := fs.Int("since", -1, "wait for posts after this number (default: after the newest post now)")
	mine := fs.Bool("me", false, "only posts addressed to me")
	changed := fs.String("changed", "", "wait until the snapshot token differs from this one, and print the new token")
	timeout := fs.Duration("timeout", 0, "give up after this long and exit 3 (default 10m, or 25s with --changed)")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	if set["changed"] && (set["since"] || set["me"]) {
		return errors.New("--changed waits for the panel's token; it does not take --since or --me")
	}
	if *timeout <= 0 {
		*timeout = 10 * time.Minute
		if set["changed"] {
			*timeout = 25 * time.Second
		}
	}
	r.pollHub()
	ctx, cancel := context.WithTimeout(r.ctx, *timeout)
	defer cancel()
	if set["changed"] {
		w, current, err := r.panelToken(*id)
		if err != nil {
			return err
		}
		// An empty token never matches, so a panel that lost its token gets a fresh one at once.
		tok, err := r.st.WaitChanged(ctx, r.core, w, *changed, current)
		if err != nil {
			return timedOut(err)
		}
		fmt.Fprintln(r.Stdout, tok)
		return nil
	}
	c, err := r.crew(*id)
	if err != nil {
		return err
	}
	me := r.me(c)
	posts, err := r.st.WaitPosts(ctx, r.core, c, *since, func(p crew.Post) bool { return !*mine || p.Addressed(me) })
	if err != nil {
		return timedOut(err)
	}
	for _, p := range posts {
		fmt.Fprintf(r.Stdout, "%s  %s\n", clock(p.At, r.now()), p.Listing())
	}
	return nil
}

// panelToken picks the crew the way baton snapshot does: the given one, else this terminal's, else the newest
// open crew. With no crew open the panel's token is the index token.
func (r *runner) panelToken(id string) (hc.Watch, func(context.Context) (string, error), error) {
	c, err := r.crew(id)
	if err != nil && id == "" {
		ids, oerr := r.st.Open(r.ctx)
		switch {
		case oerr != nil:
			return hc.Watch{}, nil, oerr
		case len(ids) == 0:
			return crew.IndexWatch(), r.indexToken, nil
		}
		c, err = r.st.Load(r.ctx, ids[0])
	}
	if err != nil {
		return hc.Watch{}, nil, err
	}
	return crew.CrewWatch(c.ID), r.st.CrewToken(c.ID), nil
}

// indexToken is the token baton snapshot reports when no crew is open; it must stay equal to Store.IndexToken.
func (r *runner) indexToken(ctx context.Context) (string, error) {
	return r.st.IndexToken(ctx)
}

func timedOut(err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return errTimeout
	}
	return err
}

func (r *runner) courier(args []string) error {
	fs, id := r.flags("courier")
	remote := fs.String("remote-baton", r.Getenv("MAESTRO_REMOTE_BATON"), "baton's path on remote members' machines (default: ~/.local/bin/baton there if present, else baton)")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	c, err := r.crew(*id)
	if err != nil {
		return err
	}
	r.pollHub()
	var mu sync.Mutex // pull loops log from their own goroutines
	logf := func(format string, a ...any) {
		mu.Lock()
		defer mu.Unlock()
		fmt.Fprintf(r.Stdout, r.now().Local().Format("15:04:05")+"  "+format+"\n", a...)
	}
	fmt.Fprintf(r.Stdout, "Courier for crew %s (%s). It delivers posts when members are idle or done; Ctrl-C stops it.\n", c.ID, crew.Flat(c.Title))
	failed := map[string]string{} // the last error logged for each member, so a gone terminal is not logged every sweep
	err = r.st.Courier(r.ctx, r.core, c.ID, courierSweep, func(d crew.Delivery) {
		switch {
		case d.Err != nil:
			if msg := d.Err.Error(); failed[d.Member] != msg {
				failed[d.Member] = msg
				logf("%s: %s", crew.Flat(orName(d.Member)), crew.Flat(msg))
			}
		case d.Posts > 0:
			delete(failed, d.Member)
			logf("delivered %d post(s) to %s", d.Posts, crew.Flat(d.Member))
		default:
			delete(failed, d.Member)
		}
	}, r.loops(*remote, logf))
	if err != nil {
		return err
	}
	if r.ctx.Err() == nil {
		fmt.Fprintf(r.Stdout, "Crew %s is closed; the courier is done.\n", c.ID)
	}
	return nil
}

// loops runs each remote loop on its own hc connection: an outbox wait holds one for up to crew.RemoteWait,
// which would stall the mirror and every delivery on a shared one.
func (r *runner) loops(remote string, logf func(string, ...any)) crew.Loops {
	return crew.Loops{
		Drain: func(ctx context.Context, c *crew.Crew, m crew.Member) {
			machine := crew.MachineOf(m.Terminal)
			r.ownStore(ctx, logf, m.Name+"'s outbox", func(core hc.Full, st *crew.Store) {
				want := cmp.Or(m.Baton, remote)
				if !retry(ctx, logf, m.Name, func() (err error) {
					st.RemoteBaton, err = crew.BatonOn(ctx, core, machine, want)
					return err
				}) {
					return
				}
				logf("collecting %s's outbox on %s with %s", m.Name, machine, st.RemoteBaton)
				for retry(ctx, logf, m.Name, func() error {
					_, err := st.Drain(ctx, c, machine, m.Name)
					if errors.Is(err, crew.ErrNoBaton) && want == "" {
						// Installed since the last probe, perhaps: look again, so no courier restart is needed.
						if p, perr := crew.BatonOn(ctx, core, machine, ""); perr == nil && p != st.RemoteBaton {
							st.RemoteBaton = p
							logf("collecting %s's outbox on %s with %s", m.Name, machine, p)
						}
					}
					return err
				}) {
				}
				if r.ctx.Err() == nil {
					logf("stopped collecting %s's outbox on %s", m.Name, machine)
				}
			})
		},
		Mirror: func(ctx context.Context, c *crew.Crew, machine string) {
			r.ownStore(ctx, logf, "the copy on "+machine, func(_ hc.Full, st *crew.Store) { st.MirrorLoop(ctx, c, machine) })
		},
	}
}

// ownStore dials a connection of its own for what, retrying until it works or ctx ends, and runs f on it.
func (r *runner) ownStore(ctx context.Context, logf func(string, ...any), what string, f func(hc.Full, *crew.Store)) {
	var core hc.Full
	var closeCore func()
	if !retry(ctx, logf, what, func() (err error) {
		core, closeCore, err = r.Dial(ctx, r.Getenv("MAESTRO_HUB"))
		return err
	}) {
		return
	}
	defer closeCore()
	f(core, &crew.Store{Core: core, Now: r.Now, Poll: r.st.Poll})
}

// loopBackoff is the first wait before a remote loop tries again; it doubles up to 30 s.
var loopBackoff = time.Second

// retry runs try until it succeeds, waiting longer each time and logging each new error once. It reports
// false when ctx ends first.
func retry(ctx context.Context, logf func(string, ...any), who string, try func() error) bool {
	backoff, last := loopBackoff, ""
	for {
		err := try()
		if err == nil {
			return true
		}
		if msg := err.Error(); msg != last && ctx.Err() == nil {
			last = msg
			logf("%s: %s; trying again", who, msg)
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(backoff):
		}
		backoff = min(2*backoff, 30*time.Second)
	}
}

func orName(member string) string {
	if member == "" {
		return "courier"
	}
	return member
}

// startCourier runs `baton courier` for a crew in its own herdr terminal, which outlives the one that started it.
func (r *runner) startCourier(id, baton string) (hc.Terminal, error) {
	spec := hc.RunSpec{
		Argv:          []string{baton, "courier", "--crew", id},
		Labels:        map[string]string{crew.LabelCrew: id, crew.LabelKind: "courier"},
		Name:          crew.CourierName(id),
		OutliveParent: true,
	}
	for _, k := range []string{"BATON_HC", "MAESTRO_REMOTE_BATON"} {
		if v := r.Getenv(k); v != "" && r.Getenv("MAESTRO_HUB") == "" { // both name paths on this machine
			if spec.Env == nil {
				spec.Env = map[string]string{}
			}
			spec.Env[k] = v
		}
	}
	return r.core.Run(r.ctx, spec)
}

// launchCourier starts a crew's courier and says where it runs, or how to start it by hand.
// It returns the courier's terminal, or "" when none started.
func (r *runner) launchCourier(id string) string {
	if hub := r.Getenv("MAESTRO_HUB"); hub != "" {
		// The courier runs on the hub, with the hub's baton; the connection routes Run there.
		baton, err := crew.BatonOn(r.ctx, r.core, hub, "")
		var t hc.Terminal
		if err == nil {
			t, err = r.startCourier(id, baton)
		}
		if err != nil {
			fmt.Fprintf(r.Stderr, "baton: could not start the courier on %s: %v\nRun this there:\n  %s\n", hub, err, r.courierCommand(id, "baton"))
			return ""
		}
		fmt.Fprintf(r.Stdout, "Its courier runs in %s on %s.\n", t.Address, hub)
		return t.Address
	}
	t, err := r.startCourier(id, r.Executable)
	if err != nil {
		fmt.Fprintf(r.Stderr, "baton: could not start the courier: %v\nStart it with: %s\n", err, r.courierCommand(id, r.Executable))
		return ""
	}
	fmt.Fprintf(r.Stdout, "Its courier runs in %s.\n", t.Address)
	return t.Address
}

// courierCommand is how a person starts a crew's courier by hand.
func (r *runner) courierCommand(id, baton string) string {
	return strings.Join([]string{"hc run --bg --outlive-parent --name", crew.CourierName(id),
		"--label", crew.LabelCrew + "=" + id, "--label", crew.LabelKind + "=courier",
		shellQuote(baton), "courier --crew", id}, " ")
}

// courierStatus says whether a crew's courier is live and, if not, how to start one.
func (r *runner) courierStatus(id string) string {
	live, err := crew.Couriers(r.ctx, r.core, id)
	switch {
	case err != nil:
		return fmt.Sprintf("Courier: unknown (%v)", err)
	case len(live) > 0:
		return fmt.Sprintf("Courier: live in %s", live[0].Address)
	}
	if hub := r.Getenv("MAESTRO_HUB"); hub != "" {
		return "Courier: not running; posts reach members only when sent. Start one on " + hub + " with:\n  " + r.courierCommand(id, "baton")
	}
	return "Courier: not running; posts reach members only when sent. Start one with:\n  " + r.courierCommand(id, r.Executable)
}
