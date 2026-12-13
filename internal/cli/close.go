package cli

import (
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
	me, err := r.sender(c)
	if err != nil {
		return err
	}
	if c, err = r.st.Close(r.ctx, c.ID, me); err != nil {
		return err
	}
	fmt.Fprintf(r.Stdout, "Crew %s (%s) is closed.\n", c.ID, crew.Flat(c.Title))

	members := map[string]bool{}
	var running []string
	for _, n := range c.MemberNames() {
		m := c.Members[n]
		if m.Terminal == "" {
			continue
		}
		members[m.Terminal] = true
		if t, err := r.core.Get(r.ctx, m.Terminal); err == nil && t.State != "finished" {
			running = append(running, crew.Flat(fmt.Sprintf("%s (%s)", n, m.Terminal)))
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
				fmt.Fprintln(r.Stdout, "  "+crew.Flat(cmd))
			}
		}
	}
	if len(running) > 0 {
		fmt.Fprintf(r.Stdout, "Left running: %s. Stop them yourself once their work is saved.\n", strings.Join(running, ", "))
	}
	return nil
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
			fmt.Fprintf(r.Stdout, "Could not find the worktree of %s (%s); check it by hand.\n", crew.Flat(n), crew.Flat(why))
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
