package cli

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/progamesigner/maestro/internal/crew"
)

func init() {
	commands["kill"] = (*runner).kill
	commands["revive"] = (*runner).revive
	commands["remove"] = (*runner).remove
	commands["diff"] = (*runner).diff
}

// spawn prepares the member's folder, starts its agent with the brief, and adds it to the crew.
func (r *runner) spawn(c *crew.Crew, m crew.Member, cwd string) error {
	if _, err := crew.AgentArgv(m.Agent, m.Model, ""); err != nil {
		return err
	}
	if err := m.Check(); err != nil {
		return err
	}
	if c.Members[m.Name] != nil {
		return fmt.Errorf("%s is already in the crew", m.Name)
	}
	if m.On != "" {
		if m.Mode == crew.Shared {
			return errors.New("a member on another machine cannot share this checkout; use --mode worktree or readonly")
		}
		if cwd == "" {
			return errors.New("--on needs --cwd, a folder on that machine")
		}
	} else {
		abs, err := r.abs(cwd)
		if err != nil {
			return err
		}
		cwd = abs
	}
	if err := crew.Prepare(r.ctx, r.core, c.ID, &m, cwd); err != nil {
		return err
	}
	if err := crew.Start(r.ctx, r.core, c.ID, &m, r.Getenv("MAESTRO_HUB"), crew.Brief(c, &m)); err != nil {
		if m.Mode == crew.Worktree {
			return fmt.Errorf("%w (its worktree stays at %s)", err, m.Cwd)
		}
		return err
	}
	if _, err := r.st.Add(r.ctx, c.ID, m); err != nil {
		if kerr := r.core.Kill(r.ctx, m.Terminal); kerr != nil {
			return fmt.Errorf("%w; also could not end %s: %v", err, m.Terminal, kerr)
		}
		return err
	}
	fmt.Fprintf(r.Stdout, "%s joined crew %s: %s runs in %s, %s mode in %s.\n", m.Name, c.ID, m.Agent, m.Terminal, m.Mode, m.Cwd)
	return nil
}

// abs resolves dir against the current folder; an empty dir is the current folder.
func (r *runner) abs(dir string) (string, error) {
	if filepath.IsAbs(dir) {
		return filepath.Clean(dir), nil
	}
	getwd := r.Getwd
	if getwd == nil {
		getwd = os.Getwd
	}
	wd, err := getwd()
	if err != nil {
		return "", err
	}
	return filepath.Join(wd, dir), nil
}

// member parses `baton CMD NAME` and returns the crew and that member.
func (r *runner) member(fs *flag.FlagSet, id *string, args []string) (*crew.Crew, *crew.Member, error) {
	pos, err := parse(fs, args)
	if err != nil {
		return nil, nil, err
	}
	if len(pos) != 1 {
		return nil, nil, fmt.Errorf("usage: %s NAME", fs.Name())
	}
	c, err := r.crew(*id)
	if err != nil {
		return nil, nil, err
	}
	m := c.Members[pos[0]]
	if m == nil {
		return nil, nil, fmt.Errorf("%s is not in the crew", pos[0])
	}
	return c, m, nil
}

func (r *runner) kill(args []string) error {
	fs, id := r.flags("kill")
	_, m, err := r.member(fs, id, args)
	if err != nil {
		return err
	}
	if !crew.Running(r.ctx, r.core, m) {
		return fmt.Errorf("%s is not running", m.Name)
	}
	if err := r.core.Kill(r.ctx, m.Terminal); err != nil {
		return err
	}
	fmt.Fprintf(r.Stdout, "Ended %s (%s). It stays in the crew; start it again with baton revive %s.\n", m.Name, m.Terminal, m.Name)
	return nil
}

func (r *runner) revive(args []string) error {
	fs, id := r.flags("revive")
	c, m, err := r.member(fs, id, args)
	if err != nil {
		return err
	}
	if crew.Running(r.ctx, r.core, m) {
		return fmt.Errorf("%s is still running in %s", m.Name, m.Terminal)
	}
	if m.Cwd == "" {
		return fmt.Errorf("%s was not started by baton; start its agent yourself, then baton remove and baton add --terminal", m.Name)
	}
	if err := crew.Start(r.ctx, r.core, c.ID, m, r.Getenv("MAESTRO_HUB"), crew.RestartBrief(c, m)); err != nil {
		return err
	}
	if _, err := r.st.SetTerminal(r.ctx, c.ID, m.Name, m.Terminal); err != nil {
		return err
	}
	fmt.Fprintf(r.Stdout, "%s runs again in %s.\n", m.Name, m.Terminal)
	return nil
}

func (r *runner) remove(args []string) error {
	fs, id := r.flags("remove")
	c, m, err := r.member(fs, id, args)
	if err != nil {
		return err
	}
	if c.Lead == m.Name {
		return fmt.Errorf("%s leads the crew; pass the baton to someone else first", m.Name)
	}
	if crew.Running(r.ctx, r.core, m) {
		if err := r.core.Kill(r.ctx, m.Terminal); err != nil {
			return err
		}
	}
	if _, err := r.st.Remove(r.ctx, c.ID, m.Name); err != nil {
		return err
	}
	fmt.Fprintf(r.Stdout, "Removed %s from crew %s and released its leases.\n", m.Name, c.ID)
	if m.Mode == crew.Worktree && m.Cwd != "" {
		fmt.Fprintf(r.Stdout, "Its worktree stays at %s on branch %s.\n", m.Cwd, crew.Branch(c.ID, m.Name))
	}
	return nil
}

func (r *runner) diff(args []string) error {
	fs, id := r.flags("diff")
	stat := fs.Bool("stat", false, "only a summary per file")
	_, m, err := r.member(fs, id, args)
	if err != nil {
		return err
	}
	out, err := crew.Diff(r.ctx, r.core, m, *stat)
	if err != nil {
		return err
	}
	fmt.Fprint(r.Stdout, out)
	return nil
}
