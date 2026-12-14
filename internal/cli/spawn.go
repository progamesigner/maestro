package cli

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/progamesigner/maestro/internal/crew"
)

func init() {
	commands["kill"] = (*runner).kill
	commands["revive"] = (*runner).revive
	commands["remove"] = (*runner).remove
	commands["diff"] = (*runner).diff
}

// spawn prepares the member's folder, starts its agent with the brief, and adds it to the crew. With hooks, a
// shared member also gets the lease hooks in its repository. It returns the member as added, with its terminal.
func (r *runner) spawn(c *crew.Crew, m crew.Member, cwd string, hooks bool) (crew.Member, error) {
	err := r.spawnMember(c, &m, cwd, hooks)
	return m, err
}

func (r *runner) spawnMember(c *crew.Crew, m *crew.Member, cwd string, hooks bool) error {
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
		if !path.IsAbs(cwd) {
			return errors.New("--on needs --cwd with an absolute folder on that machine")
		}
	} else if hub := r.Getenv("MAESTRO_HUB"); hub != "" {
		if !path.IsAbs(cwd) {
			return fmt.Errorf("under MAESTRO_HUB the agent runs on %s: give --cwd with an absolute folder on %s", hub, hub)
		}
	} else {
		abs, err := r.abs(cwd)
		if err != nil {
			return err
		}
		cwd = abs
	}
	if err := crew.Prepare(r.ctx, r.core, c.ID, m, cwd); err != nil {
		return err
	}
	if hooks && m.Mode == crew.Shared && m.On == "" {
		r.ensureHooks(m.Cwd, m.Agent == "claude", r.Stdout)
	}
	brief := crew.Brief(c, m)
	if m.On != "" {
		m.Baton = r.batonOn(m.On, r.st.RemoteBaton)
		brief += crew.BatonNote(m.Baton)
	}
	if err := crew.Start(r.ctx, r.core, c.ID, m, brief); err != nil {
		if m.Mode == crew.Worktree {
			return fmt.Errorf("%w (its worktree stays at %s)", err, m.Cwd)
		}
		return err
	}
	joined, err := r.st.Add(r.ctx, c.ID, *m)
	if err != nil {
		if kerr := r.core.Kill(r.ctx, m.Terminal); kerr != nil {
			err = fmt.Errorf("%w; also could not end %s: %v", err, m.Terminal, kerr)
		}
		if m.Mode == crew.Worktree {
			err = fmt.Errorf("%w (its worktree stays at %s)", err, m.Cwd)
		}
		return err
	}
	fmt.Fprintf(r.Stdout, "%s joined crew %s: %s runs in %s, %s mode in %s.\n", m.Name, c.ID, crew.Flat(m.Agent), m.Terminal, m.Mode, crew.Flat(m.Cwd))
	if m.On != "" {
		// Its first baton read uses its own core: copy the crew there now, not when the courier gets to it.
		// The courier may copy at the same time; Mirror's versioned writes keep the newer copy either way.
		if _, err := r.st.Mirror(r.ctx, joined, m.On); err != nil {
			fmt.Fprintf(r.Stderr, "baton: could not copy the crew to %s yet: %s; the courier retries\n", crew.Flat(m.On), crew.Flat(err.Error()))
		}
	}
	return nil
}

// batonOn is baton's path on machine to record on a member: want, else the copy installed there. It is
// empty for plain "baton" and when the machine does not answer, which leaves the courier to look again.
func (r *runner) batonOn(machine, want string) string {
	p, err := crew.BatonOn(r.ctx, r.core, machine, want)
	if err != nil {
		fmt.Fprintf(r.Stderr, "baton: %v; the agent there is told to run baton\n", err)
	}
	if p == "baton" {
		return ""
	}
	return p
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
		return nil, nil, fmt.Errorf("%s is not in the crew; members: %s", pos[0], strings.Join(c.MemberNames(), ", "))
	}
	return c, m, nil
}

func (r *runner) kill(args []string) error {
	fs, id := r.flags("kill")
	force := fs.Bool("force", false, "also end an agent that baton did not start; it cannot be revived")
	c, m, err := r.member(fs, id, args)
	if err != nil {
		return err
	}
	if err := r.admin(c, "end members"); err != nil {
		return err
	}
	if running, err := crew.Running(r.ctx, r.core, m); err != nil {
		return err
	} else if !running {
		return fmt.Errorf("%s is not running", m.Name)
	}
	if m.Cwd == "" && !*force {
		return fmt.Errorf("baton did not start %s, so it cannot revive it; end it anyway with baton kill %s --force", m.Name, m.Name)
	}
	if err := r.core.Kill(r.ctx, m.Terminal); err != nil {
		return err
	}
	if m.Cwd == "" {
		fmt.Fprintf(r.Stdout, "Ended %s (%s). It stays in the crew; restart its agent yourself.\n", m.Name, crew.Flat(m.Terminal))
		return nil
	}
	fmt.Fprintf(r.Stdout, "Ended %s (%s). It stays in the crew; start it again with baton revive %s.\n", m.Name, crew.Flat(m.Terminal), m.Name)
	return nil
}

// retypedPosts is how many of the posts typed last into a member's old terminal its revive brief repeats.
const retypedPosts = 5

func (r *runner) revive(args []string) error {
	fs, id := r.flags("revive")
	c, m, err := r.member(fs, id, args)
	if err != nil {
		return err
	}
	if err := r.admin(c, "revive members"); err != nil {
		return err
	}
	if running, err := crew.Running(r.ctx, r.core, m); err != nil {
		return err
	} else if running {
		return fmt.Errorf("%s is still running in %s", m.Name, m.Terminal)
	}
	if m.Cwd == "" {
		return fmt.Errorf("%s was not started by baton; start its agent yourself, then baton remove and baton add --terminal", m.Name)
	}
	old := m.Terminal
	typed, err := r.st.LastTyped(r.ctx, c, m.Name, retypedPosts)
	if err != nil {
		return err
	}
	brief := crew.RestartBrief(c, m, typed)
	if m.On != "" {
		m.Baton = r.batonOn(m.On, m.Baton)
		brief += crew.BatonNote(m.Baton)
	}
	if err := crew.Start(r.ctx, r.core, c.ID, m, brief); err != nil {
		return err
	}
	if _, err := r.st.SetTerminal(r.ctx, c.ID, m.Name, old, m.Terminal, m.Baton); err != nil {
		if kerr := r.core.Kill(r.ctx, m.Terminal); kerr != nil {
			return fmt.Errorf("%w; also could not end %s: %v", err, m.Terminal, kerr)
		}
		return err
	}
	fmt.Fprintf(r.Stdout, "%s runs again in %s.\n", crew.Flat(m.Name), crew.Flat(m.Terminal))
	return nil
}

func (r *runner) remove(args []string) error {
	fs, id := r.flags("remove")
	c, m, err := r.member(fs, id, args)
	if err != nil {
		return err
	}
	if err := r.admin(c, "remove members"); err != nil {
		return err
	}
	if _, err := crew.Running(r.ctx, r.core, m); err != nil {
		return err // removing it unseen would release its leases while its agent may still edit
	}
	// Remove first, then act on the member as the write found it, so a concurrent pass or revive is seen.
	if m, err = r.st.Remove(r.ctx, c.ID, m.Name); err != nil {
		return err
	}
	fmt.Fprintf(r.Stdout, "Removed %s from crew %s and released its leases.\n", crew.Flat(m.Name), c.ID)
	// An agent baton did not start is the person's own: it is unbound and keeps running.
	running, err := crew.Running(r.ctx, r.core, m)
	if err != nil {
		return fmt.Errorf("%s is out of the crew, but %w", m.Name, err)
	}
	ours, owner := crew.Ours(r.ctx, r.core, c.ID, m)
	if ours {
		if err := r.core.Kill(r.ctx, m.Terminal); err != nil {
			return fmt.Errorf("%s is out of the crew, but its terminal %s still runs: %w", m.Name, m.Terminal, err)
		}
	}
	if running && owner != "" {
		fmt.Fprintf(r.Stdout, "Its terminal %s keeps running: it is in crew %s now.\n", crew.Flat(m.Terminal), crew.Flat(owner))
	} else if running && !ours {
		if err := r.core.Label(r.ctx, m.Terminal, map[string]string{crew.LabelCrew: "", crew.LabelMember: "", crew.LabelRole: ""}); err != nil {
			fmt.Fprintf(r.Stderr, "baton: could not unlabel %s: %s\n", crew.Flat(m.Terminal), crew.Flat(err.Error()))
		}
		fmt.Fprintf(r.Stdout, "Its terminal %s keeps running: baton did not start it, so baton does not end it. End it yourself with hc kill %s.\n", crew.Flat(m.Terminal), crew.Flat(r.hcAddr(m.Terminal)))
	}
	if m.Mode == crew.Worktree && m.Cwd != "" {
		fmt.Fprintf(r.Stdout, "Its worktree stays at %s on branch %s.\n", crew.Flat(m.Cwd), crew.Branch(c.ID, m.Name))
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
	if m.Mode != crew.Worktree {
		fmt.Fprintf(r.Stderr, "%s works in a %s checkout, so this is everyone's uncommitted change in %s, not only %[1]s's.\n", crew.Flat(m.Name), crew.Flat(m.Mode), crew.Flat(m.Cwd))
	}
	if out == "" {
		fmt.Fprintf(r.Stderr, "No uncommitted changes in %s.\n", crew.Flat(m.Cwd)) // stdout stays an empty diff
		return nil
	}
	fmt.Fprint(r.Stdout, out)
	return nil
}
