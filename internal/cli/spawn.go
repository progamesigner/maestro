package cli

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/progamesigner/maestro/internal/ensemble"
)

func (r *runner) spaceFlag(fs *flag.FlagSet) {
	fs.StringVar(&r.space, "space", "", "open the new agent in this local herdr space (default: the caller's space)")
}

func (r *runner) launchSpace() string {
	if r.space != "" {
		return r.space
	}
	// Background terminals may have no pane. Follow at most eight local terminals.
	id := r.terminalID()
	for depth := 0; depth < 8 && id != "" && !strings.Contains(id, "/"); depth++ {
		term, err := r.core.Get(r.ctx, id)
		if err != nil {
			break
		}
		if space := term.Labels["herdr.space"]; space != "" {
			return space
		}
		id = term.Parent
	}
	return ""
}

// spawn prepares the player's folder, starts its agent with the brief, and adds it to the ensemble. With hooks, a
// shared player also gets the lease hooks in its repository. It returns the player as added, with its terminal.
func (r *runner) spawn(c *ensemble.Ensemble, m ensemble.Player, cwd string, hooks bool) (ensemble.Player, error) {
	err := r.spawnPlayer(c, &m, cwd, hooks)
	return m, err
}

func (r *runner) spawnPlayer(c *ensemble.Ensemble, m *ensemble.Player, cwd string, hooks bool) error {
	if _, err := ensemble.AgentArgv(m.Agent, m.Model, ""); err != nil {
		return err
	}
	if err := m.Check(); err != nil {
		return err
	}
	if c.Players[m.Name] != nil {
		return fmt.Errorf("%s is already in the ensemble", m.Name)
	}
	abs, err := r.abs(cwd)
	if err != nil {
		return err
	}
	cwd = abs
	token, err := r.st.Reserve(r.ctx, c.ID, *m)
	if err != nil {
		return err // nothing started yet
	}
	seated := false
	defer func() {
		if !seated {
			r.st.Unreserve(context.WithoutCancel(r.ctx), c.ID, m.Name, token)
		}
	}()
	defer r.beat(c.ID, m.Name, token)()
	if err := ensemble.Prepare(r.ctx, r.core, c.ID, m, cwd); err != nil {
		return err
	}
	if hooks && m.Mode == ensemble.Shared {
		r.ensureHooks(m.Cwd, m.Agent == "claude", r.Stdout)
	}
	if err := ensemble.Start(r.ctx, r.core, c.ID, m, r.launchSpace(), ensemble.Brief(c, m)); err != nil {
		if m.Mode == ensemble.Worktree {
			return fmt.Errorf("%w (its worktree stays at %s)", err, m.Cwd)
		}
		return err
	}
	if _, err := r.st.Seat(r.ctx, c.ID, *m, token); err != nil {
		if kerr := r.core.Kill(r.ctx, m.Terminal); kerr != nil {
			err = fmt.Errorf("%w; also could not end %s: %v", err, m.Terminal, kerr)
		}
		if m.Mode == ensemble.Worktree {
			err = fmt.Errorf("%w (its worktree stays at %s)", err, m.Cwd)
		}
		return err
	}
	seated = true
	fmt.Fprintf(r.Stdout, "%s joined ensemble %s: %s runs in %s, %s mode in %s.\n", m.Name, c.ID, ensemble.Flat(m.Agent), m.Terminal, m.Mode, ensemble.Flat(m.Cwd))
	return nil
}

// beat keeps a starting seat's heartbeat until the returned stop is called.
func (r *runner) beat(id, name, token string) (stop func()) {
	done, ended := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(ended)
		tick := time.NewTicker(ensemble.BeatEvery)
		defer tick.Stop()
		for {
			select {
			case <-done:
				return
			case <-r.ctx.Done():
				return
			case <-tick.C:
				r.st.Beat(r.ctx, id, name, token)
			}
		}
	}()
	return func() { close(done); <-ended }
}

// abs resolves dir against the current folder, and ~ to the home folder; an empty dir is the current folder.
func (r *runner) abs(dir string) (string, error) {
	// The panel runs baton without a shell, so a ~ it passes arrives unexpanded.
	if home := r.Getenv("HOME"); home != "" && (dir == "~" || strings.HasPrefix(dir, "~/")) {
		dir = filepath.Join(home, dir[1:])
	}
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

// player parses `baton CMD NAME` and returns the ensemble and that player.
func (r *runner) player(fs *flag.FlagSet, id *string, args []string) (*ensemble.Ensemble, *ensemble.Player, error) {
	c, pos, err := r.target(fs, id, args, "NAME")
	if err != nil {
		return nil, nil, err
	}
	m := c.Players[pos[0]]
	if m == nil {
		return nil, nil, fmt.Errorf("%s is not in the ensemble; players: %s", pos[0], strings.Join(c.PlayerNames(), ", "))
	}
	return c, m, nil
}

func (r *runner) kill(args []string) error {
	fs, id := r.flags("kill")
	force := fs.Bool("force", false, "also end an agent that baton did not start; it cannot be revived")
	c, m, err := r.player(fs, id, args)
	if err != nil {
		return err
	}
	if err := r.admin(c, "end players"); err != nil {
		return err
	}
	if !ensemble.Running(r.ctx, r.core, m) {
		return fmt.Errorf("%s is not running", m.Name)
	}
	if m.Cwd == "" && !*force {
		return fmt.Errorf("baton did not start %s, so it cannot revive it; end it anyway with baton kill %s --force", m.Name, m.Name)
	}
	if err := r.core.Kill(r.ctx, m.Terminal); err != nil {
		return err
	}
	if m.Cwd == "" {
		fmt.Fprintf(r.Stdout, "Ended %s (%s). It stays in the ensemble; restart its agent yourself.\n", m.Name, ensemble.Flat(m.Terminal))
		return nil
	}
	fmt.Fprintf(r.Stdout, "Ended %s (%s). It stays in the ensemble; start it again with baton revive %s.\n", m.Name, ensemble.Flat(m.Terminal), m.Name)
	return nil
}

func (r *runner) revive(args []string) error {
	fs, id := r.flags("revive")
	r.spaceFlag(fs)
	c, m, err := r.player(fs, id, args)
	if err != nil {
		return err
	}
	if err := r.admin(c, "revive players"); err != nil {
		return err
	}
	if m.Starting != nil {
		return fmt.Errorf("%s is still starting; wait for its start to end, or remove it once it is interrupted", m.Name)
	}
	if ensemble.Running(r.ctx, r.core, m) {
		return fmt.Errorf("%s is still running in %s", m.Name, m.Terminal)
	}
	if m.Cwd == "" {
		return fmt.Errorf("%s was not started by baton; start its agent yourself, then baton remove and baton add --terminal", m.Name)
	}
	old := m.Terminal
	typed, err := r.st.LastTyped(r.ctx, c, m.Name, old)
	if err != nil {
		return err
	}
	if err := ensemble.Start(r.ctx, r.core, c.ID, m, r.launchSpace(), ensemble.RestartBrief(c, m, typed)); err != nil {
		return err
	}
	if _, err := r.st.SetTerminal(r.ctx, c.ID, m.Name, old, m.Terminal); err != nil {
		if kerr := r.core.Kill(r.ctx, m.Terminal); kerr != nil {
			return fmt.Errorf("%w; also could not end %s: %v", err, m.Terminal, kerr)
		}
		return err
	}
	fmt.Fprintf(r.Stdout, "%s runs again in %s.\n", ensemble.Flat(m.Name), ensemble.Flat(m.Terminal))
	return nil
}

func (r *runner) remove(args []string) error {
	fs, id := r.flags("remove")
	c, m, err := r.player(fs, id, args)
	if err != nil {
		return err
	}
	if err := r.admin(c, "remove players"); err != nil {
		return err
	}
	// Remove first, then act on the player as the write found it, so a concurrent pass or revive is seen.
	if m, err = r.st.Remove(r.ctx, c.ID, m.Name); err != nil {
		return err
	}
	fmt.Fprintf(r.Stdout, "Removed %s from ensemble %s and released its leases.\n", ensemble.Flat(m.Name), c.ID)
	// An agent baton did not start is the person's own: it is unbound and keeps running.
	running := ensemble.Running(r.ctx, r.core, m)
	ours, owner := ensemble.Ours(r.ctx, r.core, c.ID, m)
	if ours {
		if err := r.core.Kill(r.ctx, m.Terminal); err != nil {
			return fmt.Errorf("%s is out of the ensemble, but its terminal %s still runs: %w", m.Name, m.Terminal, err)
		}
	}
	if running && owner != "" {
		fmt.Fprintf(r.Stdout, "Its terminal %s keeps running: it is in ensemble %s now.\n", ensemble.Flat(m.Terminal), ensemble.Flat(owner))
	} else if running && !ours {
		if err := r.core.Label(r.ctx, m.Terminal, map[string]string{ensemble.LabelEnsemble: "", ensemble.LabelPlayer: "", ensemble.LabelRole: ""}); err != nil {
			fmt.Fprintf(r.Stderr, "baton: could not unlabel %s: %s\n", ensemble.Flat(m.Terminal), ensemble.Flat(err.Error()))
		}
		fmt.Fprintf(r.Stdout, "Its terminal %s keeps running: baton did not start it, so baton does not end it. End it yourself with %s kill %s.\n", ensemble.Flat(m.Terminal), r.hcCommand(), ensemble.Flat(m.Terminal))
	}
	if m.Mode == ensemble.Worktree && m.Cwd != "" {
		fmt.Fprintf(r.Stdout, "Its worktree stays at %s on branch %s.\n", ensemble.Flat(m.Cwd), ensemble.Branch(c.ID, m.Name))
	}
	return nil
}

func (r *runner) diff(args []string) error {
	fs, id := r.flags("diff")
	stat := fs.Bool("stat", false, "only a summary per file")
	_, m, err := r.player(fs, id, args)
	if err != nil {
		return err
	}
	out, err := ensemble.Diff(r.ctx, r.core, m, *stat)
	if err != nil {
		return err
	}
	if m.Mode != ensemble.Worktree {
		fmt.Fprintf(r.Stderr, "%s works in a %s checkout, so this is everyone's uncommitted change in %s, not only %[1]s's.\n", ensemble.Flat(m.Name), ensemble.Flat(m.Mode), ensemble.Flat(m.Cwd))
	}
	if out == "" {
		fmt.Fprintf(r.Stderr, "No uncommitted changes in %s.\n", ensemble.Flat(m.Cwd)) // stdout stays an empty diff
		return nil
	}
	fmt.Fprint(r.Stdout, out)
	return nil
}
