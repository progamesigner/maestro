package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"strings"
	"time"

	"github.com/progamesigner/maestro/internal/ensemble"
	"github.com/progamesigner/maestro/internal/hc"
)

// exitError ends baton with a specific exit code.
type exitError struct {
	code int
	err  error
}

func (e exitError) Error() string { return e.err.Error() }
func (e exitError) Unwrap() error { return e.err }

// errTimeout is how a wait that ran out of time ends: exit 3, so scripts can tell it from a failure.
var errTimeout = exitError{3, errors.New("timed out")}

// courierSweep is how often a courier re-checks every player in case an event was lost.
var courierSweep = 30 * time.Second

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
	c, err := r.ensemble(*id)
	if err != nil {
		return err
	}
	me := r.me(c)
	posts, err := r.st.WaitPosts(ctx, r.core, c, *since, func(p ensemble.Post) bool { return !*mine || p.Addressed(me) })
	if err != nil {
		return timedOut(err)
	}
	for _, p := range posts {
		fmt.Fprintf(r.Stdout, "%s  %s\n", clock(p.At, r.now()), p.Listing())
	}
	return nil
}

// panelToken picks the ensemble the way baton snapshot does: the given one, else this terminal's, else the newest
// open ensemble. With no ensemble open the panel's token is the index token.
func (r *runner) panelToken(id string) (hc.Watch, func(context.Context) (string, error), error) {
	c, err := r.st.PanelEnsemble(r.ctx, id, r.terminalID())
	if err != nil {
		return hc.Watch{}, nil, err
	}
	if c == nil {
		return ensemble.IndexWatch(), r.st.IndexToken, nil
	}
	return ensemble.EnsembleWatch(c.ID), r.st.EnsembleToken(c.ID), nil
}

func timedOut(err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return errTimeout
	}
	return err
}

func (r *runner) courier(args []string) error {
	fs, id := r.flags("courier")
	c, _, err := r.target(fs, id, args, "")
	if err != nil {
		return err
	}
	logf := func(format string, a ...any) {
		fmt.Fprintf(r.Stdout, r.now().Local().Format("15:04:05")+"  "+format+"\n", a...)
	}
	fmt.Fprintf(r.Stdout, "Courier for ensemble %s (%s). It delivers posts when players are idle or done; Ctrl-C stops it.\n", c.ID, ensemble.Flat(c.Title))
	failed := map[string]string{} // the last error logged for each player, so a gone terminal is not logged every sweep
	err = r.st.Courier(r.ctx, r.core, c.ID, r.terminalID(), courierSweep, func(d ensemble.Delivery) {
		switch {
		case d.Err != nil:
			if msg := d.Err.Error(); failed[d.Player] != msg {
				failed[d.Player] = msg
				logf("%s: %s", ensemble.Flat(orName(d.Player)), ensemble.Flat(msg))
			}
		case d.Posts > 0:
			delete(failed, d.Player)
			logf("delivered %d post(s) to %s", d.Posts, ensemble.Flat(d.Player))
		default:
			delete(failed, d.Player)
		}
	})
	if err != nil {
		return err
	}
	if r.ctx.Err() == nil {
		fmt.Fprintf(r.Stdout, "Ensemble %s is closed; the courier is done.\n", c.ID)
	}
	return nil
}

func orName(player string) string {
	if player == "" {
		return "courier"
	}
	return player
}

// startCourier runs `baton courier` for an ensemble in its own herdr terminal, which outlives the one that started it.
func (r *runner) startCourier(id, baton string) (hc.Terminal, error) {
	spec := hc.RunSpec{
		Argv:          []string{baton, "courier", "--ensemble", id},
		Labels:        map[string]string{ensemble.LabelEnsemble: id, ensemble.LabelKind: "courier"},
		Name:          ensemble.CourierName(id),
		OutliveParent: true,
	}
	if v := r.Getenv("BATON_HC"); v != "" {
		spec.Env = map[string]string{"BATON_HC": v}
	}
	return r.core.Run(r.ctx, spec)
}

// launchCourier starts an ensemble's courier and says where it runs, or how to start it by hand.
// It returns the courier's terminal, or "" when none started.
func (r *runner) launchCourier(id string) string {
	t, err := r.startCourier(id, r.Executable)
	if err != nil {
		fmt.Fprintf(r.Stderr, "baton: could not start the courier: %v\nStart it with: %s\n", err, r.courierCommand(id, r.Executable))
		return ""
	}
	fmt.Fprintf(r.Stdout, "Its courier runs in %s.\n", t.Address)
	return t.Address
}

func (r *runner) hcCommand() string {
	if bin := r.Getenv("BATON_HC"); bin != "" {
		return shellQuote(bin)
	}
	return "hc"
}

// courierCommand is how a person starts an ensemble's courier by hand.
func (r *runner) courierCommand(id, baton string) string {
	program := shellQuote(baton)
	if bin := r.Getenv("BATON_HC"); bin != "" {
		// The core launches the program with its own environment.
		program = "-- env BATON_HC=" + shellQuote(bin) + " " + program
	}
	return strings.Join([]string{r.hcCommand(), "run --bg --outlive-parent --name", ensemble.CourierName(id),
		"--label", ensemble.LabelEnsemble + "=" + id, "--label", ensemble.LabelKind + "=courier",
		program, "courier --ensemble", id}, " ")
}

func (r *runner) restartCourier(id string, live []hc.Terminal) string {
	var commands []string
	for _, t := range live {
		commands = append(commands, r.hcCommand()+" kill "+t.Address)
	}
	return strings.Join(append(commands, r.courierCommand(id, r.Executable)), " && ")
}

// courierStatus says whether an ensemble's courier is live and, if not, how to start one.
func (r *runner) courierStatus(id string) string {
	live, err := ensemble.Couriers(r.ctx, r.core, id)
	switch {
	case err != nil:
		return fmt.Sprintf("Courier: unknown (%v)", err)
	case len(live) > 0:
		status := fmt.Sprintf("Courier: live in %s", live[0].Address)
		tracking, err := r.st.ActivityTracking(r.ctx, id, live)
		if err != nil {
			return status + " (activity tracking unknown)"
		}
		if !tracking {
			return status + ". To enable stall detection, run:\n  " + r.restartCourier(id, live)
		}
		return status
	}
	return "Courier: not running. Stall detection and queued delivery need a courier. Start one with:\n  " + r.courierCommand(id, r.Executable)
}
