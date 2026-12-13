package cli

import (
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
		fmt.Fprintf(r.Stdout, "%s  %s\n", p.At.Local().Format("15:04"), p.Line())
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
	fmt.Fprintf(r.Stdout, "Courier for crew %s (%s). It delivers posts when members are idle or done; Ctrl-C stops it.\n", c.ID, c.Title)
	failed := map[string]string{} // the last error logged for each member, so a gone terminal is not logged every sweep
	err = r.st.Courier(r.ctx, r.core, c.ID, courierSweep, func(d crew.Delivery) {
		switch {
		case d.Err != nil:
			if msg := d.Err.Error(); failed[d.Member] != msg {
				failed[d.Member] = msg
				logf("%s: %s", orName(d.Member), msg)
			}
		case d.Posts > 0:
			delete(failed, d.Member)
			logf("delivered %d post(s) to %s", d.Posts, d.Member)
		default:
			delete(failed, d.Member)
		}
	}, r.puller(*remote, logf))
	if err != nil {
		return err
	}
	if r.ctx.Err() == nil {
		fmt.Fprintf(r.Stdout, "Crew %s is closed; the courier is done.\n", c.ID)
	}
	return nil
}

// puller drains each remote member on its own hc connection: an outbox wait holds a connection for up to
// crew.RemoteWait, which would stall every delivery on the shared one.
func (r *runner) puller(remote string, logf func(string, ...any)) crew.Puller {
	return func(ctx context.Context, c *crew.Crew, machine, member string) {
		core, closeCore, err := r.Dial(ctx, r.Getenv("MAESTRO_HUB"))
		if err != nil {
			logf("%s: cannot reach the core to collect its outbox: %v", member, err)
			return
		}
		defer closeCore()
		st := &crew.Store{Core: core, Now: r.Now, Poll: r.st.Poll, RemoteBaton: crew.BatonOn(ctx, core, machine, remote)}
		logf("collecting %s's outbox on %s with %s", member, machine, st.RemoteBaton)
		st.PullLoop(ctx, c, machine, member)
		if r.ctx.Err() == nil {
			logf("stopped collecting %s's outbox on %s", member, machine)
		}
	}
}

func orName(member string) string {
	if member == "" {
		return "courier"
	}
	return member
}

// startCourier runs `baton courier` for a crew in its own herdr terminal, which outlives the one that started it.
func (r *runner) startCourier(id string) (hc.Terminal, error) {
	spec := hc.RunSpec{
		Argv:          []string{r.Executable, "courier", "--crew", id},
		Labels:        map[string]string{crew.LabelCrew: id, crew.LabelKind: "courier"},
		Name:          crew.CourierName(id),
		OutliveParent: true,
	}
	for _, k := range []string{"BATON_HC", "MAESTRO_REMOTE_BATON"} {
		if v := r.Getenv(k); v != "" {
			if spec.Env == nil {
				spec.Env = map[string]string{}
			}
			spec.Env[k] = v
		}
	}
	return r.core.Run(r.ctx, spec)
}

// courierCommand is how a person starts a crew's courier by hand.
func (r *runner) courierCommand(id string) string {
	return strings.Join([]string{"hc run --bg --outlive-parent --name", crew.CourierName(id),
		"--label", crew.LabelCrew + "=" + id, "--label", crew.LabelKind + "=courier",
		shellQuote(r.Executable), "courier --crew", id}, " ")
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
	return "Courier: not running; posts reach members only when sent. Start one with:\n  " + r.courierCommand(id)
}
