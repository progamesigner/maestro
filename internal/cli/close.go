package cli

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/progamesigner/maestro/internal/ensemble"
	"github.com/progamesigner/maestro/internal/hc"
)

func (r *runner) close(args []string) error {
	fs, id := r.flags("close")
	cleanup := fs.Bool("cleanup", false, "also stop the ensemble's courier and list worktrees to remove")
	stop := fs.Bool("stop", false, "also end every player terminal baton started, and the courier; asks first")
	yes := fs.Bool("yes", false, "with --stop: do not ask")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 0 {
		return errors.New("usage: baton close [--ensemble ID] [--cleanup] [--stop [--yes]]")
	}
	if *yes && !*stop {
		return errors.New("--yes goes with --stop")
	}
	c, err := r.ensemble(*id)
	if errors.Is(err, ensemble.ErrNoEnsemble) && *id == "" && (*cleanup || *stop) {
		// Cleaning up after a plain close: the ensemble is closed already, so take the last one closed here.
		var here bool
		c, here, err = r.st.LastClosed(r.ctx, r.terminalID())
		if err == nil && !here && *stop {
			// --stop ends agents, so it does not act on a guess; --cleanup alone only stops couriers.
			return fmt.Errorf("no ensemble is open, and none closed here; the last ensemble closed on this core is %s (%s); add --ensemble %[1]s", c.ID, c.Title)
		}
	}
	if err != nil {
		return err
	}
	me, err := r.sender(c)
	if err != nil {
		return err
	}
	if me != c.Conductor && me != ensemble.You {
		return fmt.Errorf("only the conductor (%s) or you can close the ensemble", ensemble.Flat(c.Conductor))
	}

	players := map[string]bool{}
	var started, others []*ensemble.Player // running terminals baton started for this ensemble, and those it did not
	var moved []string                     // terminals now in another ensemble: never stopped, never offered to kill
	for _, n := range c.PlayerNames() {
		m := c.Players[n]
		if m.Terminal == "" {
			continue
		}
		players[m.Terminal] = true
		if !ensemble.Running(r.ctx, r.core, m) {
			continue
		}
		ours, owner := ensemble.Ours(r.ctx, r.core, c.ID, m)
		switch {
		case owner != "":
			moved = append(moved, ensemble.Flat(fmt.Sprintf("%s (%s, now in ensemble %s)", m.Name, m.Terminal, owner)))
		case *stop && ours:
			started = append(started, m)
		default:
			others = append(others, m)
		}
	}
	// This terminal goes last, so a conductor closing from its own terminal still prints what it did.
	here := r.terminalID()
	slices.SortStableFunc(started, func(a, b *ensemble.Player) int { return cmpBool(a.Terminal == here, b.Terminal == here) })
	if len(started) > 0 && !*yes {
		question := fmt.Sprintf("Stop %s in ensemble %s (%s)? Their folders and uncommitted work stay.", listPlayers(started), c.ID, ensemble.Flat(c.Title))
		ok, err := false, errNoPrompt
		if me == ensemble.You {
			ok, err = r.confirm(question) // players are agents: a prompt could hang one, so they must say --yes
		}
		if err != nil {
			return fmt.Errorf("--stop ends %s; nobody can answer a prompt here, so run it again with --yes", listPlayers(started))
		}
		if !ok {
			return errors.New("nothing was stopped or closed")
		}
	}

	var couriers []hc.Terminal
	if *cleanup || *stop {
		// Listed before the close: a courier that reads the close ends itself and would no longer be live.
		if couriers, err = ensemble.Couriers(r.ctx, r.core, c.ID); err != nil {
			return fmt.Errorf("list couriers: %w", err)
		}
	}
	wasClosed := c.Closed
	if c, err = r.st.Close(r.ctx, c.ID, me); err != nil {
		return err
	}
	for _, m := range c.Players {
		if m.Cwd != "" || m.Terminal == "" {
			continue
		}
		t, err := r.core.Get(r.ctx, m.Terminal)
		if err != nil || t.State != "live" || t.Labels[ensemble.LabelEnsemble] != c.ID || t.Labels[ensemble.LabelPlayer] != m.Name {
			continue
		}
		if err := r.core.Label(r.ctx, m.Terminal, map[string]string{ensemble.LabelEnsemble: "", ensemble.LabelPlayer: ""}); err != nil {
			fmt.Fprintf(r.Stderr, "baton: could not release %s: %v\n", ensemble.Flat(m.Terminal), err)
		}
	}
	if wasClosed {
		fmt.Fprintf(r.Stdout, "Ensemble %s (%s) was already closed.\n", c.ID, ensemble.Flat(c.Title))
	} else {
		fmt.Fprintf(r.Stdout, "Ensemble %s (%s) is closed.\n", c.ID, ensemble.Flat(c.Title))
	}
	if *cleanup || *stop {
		var worktrees []string
		if *cleanup {
			worktrees = r.worktreeRemovals(c) // before --stop ends the terminals that say where they ran
		}
		for _, t := range couriers {
			if players[t.Address] {
				continue // never kill a player's agent, whatever its labels say
			}
			if err := r.core.Kill(r.ctx, t.Address); err != nil && !r.finished(t.Address) {
				fmt.Fprintf(r.Stderr, "baton: could not stop courier %s: %v\n", t.Address, err)
				continue
			}
			fmt.Fprintf(r.Stdout, "Stopped courier %s.\n", t.Address)
		}
		if len(worktrees) > 0 {
			fmt.Fprintln(r.Stdout, "Worktrees players used; remove each once its work is merged or saved:")
			for _, cmd := range worktrees {
				fmt.Fprintln(r.Stdout, "  "+ensemble.Flat(cmd))
			}
		}
	}
	if len(moved) > 0 {
		fmt.Fprintf(r.Stdout, "Left running, because they are in another ensemble now: %s.\n", strings.Join(moved, ", "))
	}
	if len(others) > 0 {
		what, who := "Left running", "them"
		if *stop {
			what, who = "Left running, because baton did not start them", "them yourself"
		}
		var kills []string
		for _, m := range others {
			kills = append(kills, r.hcCommand()+" kill "+m.Terminal)
		}
		fmt.Fprintf(r.Stdout, "%s: %s. Stop %s once their work is saved: %s\n", what, listPlayers(others), who, strings.Join(kills, "; "))
	}
	for _, m := range started {
		if m.Terminal == here {
			fmt.Fprintf(r.Stdout, "Stopping %s, this terminal, last.\n", listPlayers([]*ensemble.Player{m}))
		}
		if err := r.core.Kill(r.ctx, m.Terminal); err != nil {
			fmt.Fprintf(r.Stderr, "baton: could not stop %s: %s\n", listPlayers([]*ensemble.Player{m}), ensemble.Flat(err.Error()))
			continue
		}
		fmt.Fprintf(r.Stdout, "Stopped %s.\n", listPlayers([]*ensemble.Player{m}))
	}
	return nil
}

func (r *runner) confirm(question string) (bool, error) {
	if r.Confirm == nil {
		return false, errNoPrompt
	}
	return r.Confirm(question)
}

func listPlayers(ms []*ensemble.Player) string {
	var out []string
	for _, m := range ms {
		out = append(out, fmt.Sprintf("%s (%s)", m.Name, m.Terminal))
	}
	return ensemble.Flat(strings.Join(out, ", "))
}

func cmpBool(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return 1
	}
	return -1
}

// worktreeRemovals returns a `git worktree remove` command for each linked worktree a worktree-mode player
// runs in: the folder baton recorded when it started the player, else its terminal's.
func (r *runner) worktreeRemovals(c *ensemble.Ensemble) []string {
	var out []string
	seen := map[string]bool{}
	for _, n := range c.PlayerNames() {
		m := c.Players[n]
		if m.Mode != ensemble.Worktree || (m.Terminal == "" && m.Cwd == "") {
			continue // a shared checkout may be a worktree too, but it is not the player's to remove
		}
		cwd := m.Cwd
		if cwd == "" {
			t, err := r.core.Get(r.ctx, m.Terminal)
			if err != nil || t.Cwd == "" {
				why := "its terminal does not say where it ran"
				if err != nil {
					why = fmt.Sprintf("terminal %s is gone", m.Terminal)
				}
				fmt.Fprintf(r.Stdout, "Could not find the worktree of %s (%s); check it by hand.\n", ensemble.Flat(n), ensemble.Flat(why))
				continue
			}
			cwd = t.Cwd
		}
		if cmd, ok := r.linkedWorktree(cwd); ok && !seen[cmd] {
			seen[cmd] = true
			out = append(out, cmd)
		}
	}
	return out
}

// linkedWorktree returns the command that removes the linked worktree at cwd. It reports false for a main
// checkout, and for a folder git does not know.
func (r *runner) linkedWorktree(cwd string) (string, bool) {
	got, err := r.Git(r.ctx, "-C", cwd, "rev-parse", "--path-format=absolute", "--show-toplevel", "--git-dir", "--git-common-dir")
	if err != nil {
		return "", false
	}
	f := strings.Split(strings.TrimSpace(got), "\n")
	if len(f) != 3 || f[1] == f[2] {
		return "", false // the main checkout, which is not a worktree to remove
	}
	main := strings.TrimSuffix(f[2], "/.git")
	return fmt.Sprintf("git -C %s worktree remove %s", shellQuote(main), shellQuote(f[0])), true
}

// finished reports whether a terminal has ended, as a courier does on its own once it reads the close.
func (r *runner) finished(addr string) bool {
	t, err := r.core.Get(r.ctx, addr)
	return err == nil && t.State == "finished"
}
