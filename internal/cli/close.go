package cli

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/progamesigner/maestro/internal/crew"
	"github.com/progamesigner/maestro/internal/hc"
)

func init() { commands["close"] = (*runner).close }

func (r *runner) close(args []string) error {
	fs, id := r.flags("close")
	cleanup := fs.Bool("cleanup", false, "also stop the crew's courier and list worktrees to remove")
	stop := fs.Bool("stop", false, "also end every member terminal baton started, and the courier; asks first")
	yes := fs.Bool("yes", false, "with --stop: do not ask")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 0 {
		return errors.New("usage: baton close [--crew ID] [--cleanup] [--stop [--yes]]")
	}
	if *yes && !*stop {
		return errors.New("--yes goes with --stop")
	}
	c, err := r.crew(*id)
	if errors.Is(err, crew.ErrNoCrew) && *id == "" && (*cleanup || *stop) {
		// Cleaning up after a plain close: the crew is closed already, so take the last one closed here.
		var here bool
		c, here, err = r.st.LastClosed(r.ctx, r.Getenv("HC_TERMINAL_ID"))
		if err == nil && !here && *stop {
			// --stop ends agents, so it does not act on a guess; --cleanup alone only stops couriers.
			return fmt.Errorf("no crew is open, and none closed here; the last crew closed on this core is %s (%s); add --crew %[1]s", c.ID, c.Title)
		}
	}
	if err != nil {
		return err
	}
	me := r.me(c)
	if me != c.Lead && me != crew.You {
		return fmt.Errorf("only the lead (%s) or you can close the crew", c.Lead)
	}

	members := map[string]bool{}
	var started, others []*crew.Member // running terminals baton started for this crew, and those it did not
	var moved []string                 // terminals now in another crew: never stopped, never offered to kill
	for _, n := range c.MemberNames() {
		m := c.Members[n]
		if m.Terminal == "" {
			continue
		}
		members[m.Terminal] = true
		if !crew.Running(r.ctx, r.core, m) {
			continue
		}
		ours, owner := crew.Ours(r.ctx, r.core, c.ID, m)
		switch {
		case owner != "":
			moved = append(moved, fmt.Sprintf("%s (%s, now in crew %s)", m.Name, m.Terminal, owner))
		case *stop && ours:
			started = append(started, m)
		default:
			others = append(others, m)
		}
	}
	// This terminal goes last, so a lead closing from its own terminal still prints what it did.
	here := r.Getenv("HC_TERMINAL_ID")
	slices.SortStableFunc(started, func(a, b *crew.Member) int { return cmpBool(a.Terminal == here, b.Terminal == here) })
	if len(started) > 0 && !*yes {
		question := fmt.Sprintf("Stop %s in crew %s (%s)? Their folders and uncommitted work stay.", listMembers(started), c.ID, c.Title)
		ok, err := false, errNoPrompt
		if me == crew.You {
			ok, err = r.confirm(question) // members are agents: a prompt could hang one, so they must say --yes
		}
		if err != nil {
			return fmt.Errorf("--stop ends %s; nobody can answer a prompt here, so run it again with --yes", listMembers(started))
		}
		if !ok {
			return errors.New("nothing was stopped or closed")
		}
	}

	wasClosed := c.Closed
	if c, err = r.st.Close(r.ctx, c.ID, me); err != nil {
		return err
	}
	if wasClosed {
		fmt.Fprintf(r.Stdout, "Crew %s (%s) was already closed.\n", c.ID, c.Title)
	} else {
		fmt.Fprintf(r.Stdout, "Crew %s (%s) is closed.\n", c.ID, c.Title)
	}
	if *cleanup || *stop {
		var worktrees []string
		if *cleanup {
			worktrees = r.worktreeRemovals(c) // before --stop ends the terminals that say where they ran
		}
		couriers, err := crew.Couriers(r.ctx, r.core, c.ID)
		if err != nil {
			return fmt.Errorf("list couriers: %w", err)
		}
		for _, t := range couriers {
			if members[t.Address] {
				continue // never kill a member's agent, whatever its labels say
			}
			if err := r.core.Kill(r.ctx, t.Address); err != nil {
				fmt.Fprintf(r.Stderr, "baton: could not stop courier %s: %v\n", t.Address, err)
				continue
			}
			fmt.Fprintf(r.Stdout, "Stopped courier %s.\n", t.Address)
		}
		if len(worktrees) > 0 {
			fmt.Fprintln(r.Stdout, "Worktrees members used; remove each once its work is merged or saved:")
			for _, cmd := range worktrees {
				fmt.Fprintln(r.Stdout, "  "+cmd)
			}
		}
	}
	if len(moved) > 0 {
		fmt.Fprintf(r.Stdout, "Left running, because they are in another crew now: %s.\n", strings.Join(moved, ", "))
	}
	if len(others) > 0 {
		what, who := "Left running", "them"
		if *stop {
			what, who = "Left running, because baton did not start them", "them yourself"
		}
		var kills []string
		for _, m := range others {
			kills = append(kills, "hc kill "+r.hcAddr(m.Terminal))
		}
		fmt.Fprintf(r.Stdout, "%s: %s. Stop %s once their work is saved: %s\n", what, listMembers(others), who, strings.Join(kills, "; "))
	}
	for _, m := range started {
		if m.Terminal == here {
			fmt.Fprintf(r.Stdout, "Stopping %s (%s), this terminal, last.\n", m.Name, m.Terminal)
		}
		if err := r.core.Kill(r.ctx, m.Terminal); err != nil {
			fmt.Fprintf(r.Stderr, "baton: could not stop %s (%s): %v\n", m.Name, m.Terminal, err)
			continue
		}
		fmt.Fprintf(r.Stdout, "Stopped %s (%s).\n", m.Name, m.Terminal)
	}
	return nil
}

func (r *runner) confirm(question string) (bool, error) {
	if r.Confirm == nil {
		return false, errNoPrompt
	}
	return r.Confirm(question)
}

func listMembers(ms []*crew.Member) string {
	var out []string
	for _, m := range ms {
		out = append(out, fmt.Sprintf("%s (%s)", m.Name, m.Terminal))
	}
	return strings.Join(out, ", ")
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

// worktreeRemovals returns a `git worktree remove` command for each linked worktree a worktree-mode member runs in.
func (r *runner) worktreeRemovals(c *crew.Crew) []string {
	var out []string
	seen := map[string]bool{}
	for _, n := range c.MemberNames() {
		m := c.Members[n]
		if m.Mode != crew.Worktree || m.Terminal == "" || strings.Contains(m.Terminal, "/") {
			continue // a shared checkout may be a worktree too, but it is not the member's to remove
		}
		t, err := r.core.Get(r.ctx, m.Terminal)
		if err != nil || t.Cwd == "" {
			why := "its terminal does not say where it ran"
			if err != nil {
				why = fmt.Sprintf("terminal %s is gone", m.Terminal)
			}
			fmt.Fprintf(r.Stdout, "Could not find the worktree of %s (%s); check it by hand.\n", n, why)
			continue
		}
		cmd, ok := r.linkedWorktree(t)
		if ok && !seen[cmd] {
			seen[cmd] = true
			out = append(out, cmd)
		}
	}
	return out
}

func (r *runner) linkedWorktree(t hc.Terminal) (string, bool) {
	got, err := r.Git(r.ctx, "-C", t.Cwd, "rev-parse", "--path-format=absolute", "--show-toplevel", "--git-dir", "--git-common-dir")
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
