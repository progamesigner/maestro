package cli

import (
	"cmp"
	"errors"
	"fmt"
	"strings"

	"github.com/progamesigner/maestro/internal/crew"
	"github.com/progamesigner/maestro/internal/hc"
)

func init() { commands["close"] = (*runner).close }

func (r *runner) close(args []string) error {
	fs, id := r.flags("close")
	cleanup := fs.Bool("cleanup", false, "also stop the crew's courier and list worktrees to remove")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 0 {
		return errors.New("usage: baton close [--crew ID] [--cleanup]")
	}
	c, err := r.crew(*id)
	if err != nil {
		return err
	}
	if c, err = r.st.Close(r.ctx, c.ID, r.me(c)); err != nil {
		return err
	}
	fmt.Fprintf(r.Stdout, "Crew %s (%s) is closed.\n", c.ID, c.Title)
	// The courier stops with the crew, so it may not copy the close out; do it here.
	copied := map[string]bool{}
	for _, m := range r.st.RemoteMembers(c) {
		if machine := crew.MachineOf(m.Terminal); !copied[machine] {
			copied[machine] = true
			if _, err := r.st.Mirror(r.ctx, c, machine); err != nil {
				fmt.Fprintf(r.Stderr, "baton: members on %s may still see the crew open: %v\n", machine, err)
			}
		}
	}

	members := map[string]bool{}
	var running []string
	for _, n := range c.MemberNames() {
		m := c.Members[n]
		if m.Terminal == "" {
			continue
		}
		members[m.Terminal] = true
		t, err := r.core.Get(r.ctx, m.Terminal)
		switch {
		case errors.Is(err, hc.ErrUnreachable):
			running = append(running, fmt.Sprintf("%s (on %s, status unknown)", n, crew.MachineOf(m.Terminal)))
		case err == nil && t.State != "finished":
			running = append(running, fmt.Sprintf("%s (%s)", n, m.Terminal))
		}
	}
	if *cleanup {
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
		if cmds := r.worktreeRemovals(c); len(cmds) > 0 {
			fmt.Fprintln(r.Stdout, "Worktrees members used; remove each once its work is merged or saved:")
			for _, cmd := range cmds {
				fmt.Fprintln(r.Stdout, "  "+cmd)
			}
		}
	}
	if len(running) > 0 {
		fmt.Fprintf(r.Stdout, "Left running: %s. Stop them yourself once their work is saved.\n", strings.Join(running, ", "))
	}
	return nil
}

// worktreeRemovals returns a `git worktree remove` command for each linked worktree a worktree-mode member
// runs in: the folder baton recorded when it started the member, else its terminal's. A worktree on another
// machine gets the command to run there.
func (r *runner) worktreeRemovals(c *crew.Crew) []string {
	var out []string
	seen := map[string]bool{}
	for _, n := range c.MemberNames() {
		m := c.Members[n]
		if m.Mode != crew.Worktree || (m.Terminal == "" && m.Cwd == "") {
			continue // a shared checkout may be a worktree too, but it is not the member's to remove
		}
		machine, cwd := cmp.Or(m.On, crew.MachineOf(m.Terminal)), m.Cwd
		if cwd == "" && machine != "" {
			fmt.Fprintf(r.Stdout, "Could not find the worktree of %s on %s; check it there by hand.\n", n, machine)
			continue
		}
		if cwd == "" {
			t, err := r.core.Get(r.ctx, m.Terminal)
			if err != nil || t.Cwd == "" {
				why := "its terminal does not say where it ran"
				if err != nil {
					why = fmt.Sprintf("terminal %s is gone", m.Terminal)
				}
				fmt.Fprintf(r.Stdout, "Could not find the worktree of %s (%s); check it by hand.\n", n, why)
				continue
			}
			cwd = t.Cwd
		}
		if machine == "" {
			machine = r.Getenv("MAESTRO_HUB") // its folder is on the hub, which this connection reaches
		}
		cmd, ok, err := r.linkedWorktree(machine, cwd)
		if err != nil && machine != "" {
			fmt.Fprintf(r.Stdout, "Could not ask %s about the worktree of %s at %s (%v); check it there by hand.\n", machine, n, cwd, err)
			continue
		}
		if machine != "" {
			cmd = "on " + machine + ": " + cmd
		}
		if ok && !seen[cmd] {
			seen[cmd] = true
			out = append(out, cmd)
		}
	}
	return out
}

// linkedWorktree returns the command that removes the linked worktree at cwd on machine ("" for this one).
// It reports false for a main checkout, and for a folder git does not know when err is nil.
func (r *runner) linkedWorktree(machine, cwd string) (string, bool, error) {
	args := []string{"-C", cwd, "rev-parse", "--path-format=absolute", "--show-toplevel", "--git-dir", "--git-common-dir"}
	var got string
	if machine == "" {
		var err error
		if got, err = r.Git(r.ctx, args...); err != nil {
			return "", false, nil
		}
	} else {
		res, err := r.core.Exec(r.ctx, hc.ExecSpec{Argv: append([]string{"git"}, args...), On: machine, Timeout: 30})
		if err != nil {
			return "", false, err
		}
		if res.Code != 0 {
			return "", false, nil
		}
		got = string(res.Stdout)
	}
	f := strings.Split(strings.TrimSpace(got), "\n")
	if len(f) != 3 || f[1] == f[2] {
		return "", false, nil // the main checkout, which is not a worktree to remove
	}
	main := strings.TrimSuffix(f[2], "/.git")
	return fmt.Sprintf("git -C %s worktree remove %s", shellQuote(main), shellQuote(f[0])), true, nil
}
