package ensemble

import (
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/progamesigner/maestro/internal/hc"
)

// LabelRole carries a spawned player's role.
const LabelRole = "maestro.role"

// agentFlags maps each agent baton can start to the flag that picks its model and the flag, if any,
// that must precede an initial prompt for the session to stay interactive (agy takes no positional prompt).
// sandbox opens the agent's command sandbox just enough for baton to reach herdr-core.
var agentFlags = map[string]struct {
	model, prompt string
	sandbox       []string
}{
	// Claude Code runs baton outside its sandbox; the sandbox cannot write where hc connects.
	"claude": {model: "--model", sandbox: []string{"--settings", `{"sandbox":{"excludedCommands":["baton *"]}}`}},
	// Codex's default sandbox blocks the socket to the core; --no-daemon keeps its commands under hc.
	"codex": {model: "--model", sandbox: []string{"--no-daemon", "-s", "workspace-write", "-c", "sandbox_workspace_write.network_access=true"}},
	"agy":   {model: "--model", prompt: "-i"},
	"pi":    {model: "--model"},
}

// Agents lists the agents baton can start.
func Agents() []string {
	out := make([]string, 0, len(agentFlags))
	for a := range agentFlags {
		out = append(out, a)
	}
	slices.Sort(out)
	return out
}

// AgentArgv is the command line that starts an agent with its first message.
func AgentArgv(agent, model, brief string) ([]string, error) {
	flags, ok := agentFlags[agent]
	if !ok {
		return nil, fmt.Errorf("baton cannot start agent %q; known agents: %s", agent, strings.Join(Agents(), ", "))
	}
	argv := append([]string{agent}, flags.sandbox...)
	if model != "" {
		argv = append(argv, flags.model, model)
	}
	if flags.prompt != "" {
		argv = append(argv, flags.prompt)
	}
	return append(argv, brief), nil
}

// Branch is the branch of a worktree player.
func Branch(ensembleID, player string) string { return "maestro/" + ensembleID + "/" + player }

// Seconds a git command may run; worktree add checks out a whole tree, so it gets the most exec allows.
const (
	gitTimeout         = 60
	worktreeAddTimeout = 600
)

// gitRun is how one git command ended.
type gitRun struct {
	out, stderr string
	code        int
}

// git runs git in dir on the player's machine. err means git did not run or did not finish.
func git(ctx context.Context, t hc.Terminals, dir string, timeout float64, args ...string) (gitRun, error) {
	res, err := t.Exec(ctx, hc.ExecSpec{Argv: append([]string{"git", "-C", dir}, args...), Timeout: timeout})
	if err != nil {
		return gitRun{}, fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
	}
	if res.TimedOut {
		return gitRun{}, fmt.Errorf("git %s in %s timed out after %gs", strings.Join(args, " "), dir, timeout)
	}
	return gitRun{out: string(res.Stdout), stderr: strings.TrimSpace(string(res.Stderr)), code: res.Code}, nil
}

func gitFailed(dir string, r gitRun, args []string) error {
	err := fmt.Errorf("git %s in %s failed (exit %d)", strings.Join(args, " "), dir, r.code)
	if r.stderr != "" {
		err = fmt.Errorf("%w: %s", err, r.stderr)
	}
	return err
}

// gitOK is git that also fails unless git exits 0, and returns trimmed stdout.
func gitOK(ctx context.Context, t hc.Terminals, dir string, timeout float64, args ...string) (string, error) {
	r, err := git(ctx, t, dir, timeout, args...)
	if err == nil && r.code != 0 {
		err = gitFailed(dir, r, args)
	}
	return strings.TrimSpace(r.out), err
}

// Prepare sets m.Cwd from cwd and the player's mode. A worktree player gets a new git worktree on its own
// branch, from the current HEAD of cwd's repository, under the main checkout's .worktrees folder.
func Prepare(ctx context.Context, t hc.Terminals, ensembleID string, m *Player, cwd string) error {
	if m.Mode != Worktree {
		m.Cwd = cwd
		return nil
	}
	if cwd == "" {
		return errors.New("worktree mode needs --cwd inside a git repository")
	}
	common, err := gitOK(ctx, t, cwd, gitTimeout, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return fmt.Errorf("%s is not in a git repository: %w", cwd, err)
	}
	if path.Base(common) != ".git" {
		return fmt.Errorf("%s has no main checkout (git dir %s)", cwd, common)
	}
	root := path.Dir(common)
	head, err := gitOK(ctx, t, cwd, gitTimeout, "rev-parse", "HEAD")
	if err != nil {
		return fmt.Errorf("%s has no commit to branch from: %w", cwd, err)
	}
	rel := ".worktrees/maestro-" + ensembleID + "-" + m.Name
	switch r, err := git(ctx, t, root, gitTimeout, "check-ignore", "-q", rel); {
	case err != nil:
		return err
	case r.code == 1:
		return fmt.Errorf("git does not ignore .worktrees/ in %s; add .worktrees/ to its .gitignore first", root)
	case r.code != 0:
		return gitFailed(root, r, []string{"check-ignore", "-q", rel})
	}
	dir := root + "/" + rel
	if _, err := gitOK(ctx, t, root, worktreeAddTimeout, "worktree", "add", "-b", Branch(ensembleID, m.Name), dir, head); err != nil {
		return err
	}
	m.Cwd, m.Base = dir, head
	return nil
}

// terminalName is the player's name if no live terminal on this machine has it, else name-ensembleID, then name-ensembleID-2…
func terminalName(ctx context.Context, t hc.Terminals, ensembleID string, m *Player) (string, error) {
	live, err := t.List(ctx, nil)
	if err != nil {
		return "", err
	}
	taken := map[string]bool{}
	for _, l := range live {
		if !strings.Contains(l.Address, "/") && l.Name != "" {
			taken[l.Name] = true
		}
	}
	name := m.Name
	for n := 1; taken[name]; n++ {
		name = m.Name + "-" + ensembleID
		if n > 1 {
			name += fmt.Sprintf("-%d", n)
		}
	}
	return name, nil
}

// Start runs a player's agent in a new terminal with brief as its first message, and sets m.Terminal.
func Start(ctx context.Context, t hc.Terminals, ensembleID string, m *Player, space, brief string) error {
	argv, err := AgentArgv(m.Agent, m.Model, brief)
	if err != nil {
		return err
	}
	name, err := terminalName(ctx, t, ensembleID, m)
	if err != nil {
		return err
	}
	env := map[string]string{"MAESTRO_ENSEMBLE": ensembleID, "MAESTRO_PLAYER": m.Name}
	labels := map[string]string{LabelEnsemble: ensembleID, LabelPlayer: m.Name}
	// With a space alone Herdr gives the terminal a new, unselected tab.
	if space != "" {
		labels["herdr.space"] = space
	}
	if m.Role != "" {
		labels[LabelRole] = m.Role
	}
	term, err := t.Run(ctx, hc.RunSpec{Argv: argv, Cwd: m.Cwd, Env: env, Labels: labels, Name: name, OutliveParent: true})
	if err != nil {
		return fmt.Errorf("start %s: %w", m.Agent, err)
	}
	m.Terminal = term.Address
	return nil
}

// Running reports whether a player's terminal is still live.
func Running(ctx context.Context, t hc.Terminals, m *Player) bool {
	if m.Terminal == "" {
		return false
	}
	term, err := t.Get(ctx, m.Terminal)
	return err == nil && term.State == "live"
}

// Ours reports whether m's terminal is live and still the one baton started for m in ensemble id: m has a folder on
// record and the terminal's labels name this ensemble and player. Owner is the other ensemble a live terminal's labels
// name now, whether or not baton started it, so nothing here touches that ensemble's terminal.
func Ours(ctx context.Context, t hc.Terminals, id string, m *Player) (ours bool, owner string) {
	if m.Terminal == "" {
		return false, ""
	}
	term, err := t.Get(ctx, m.Terminal)
	if err != nil || term.State != "live" {
		return false, ""
	}
	if c := term.Labels[LabelEnsemble]; c != "" && c != id {
		return false, c
	}
	return m.Cwd != "" && term.Labels[LabelEnsemble] == id && term.Labels[LabelPlayer] == m.Name, ""
}

// Diff is git diff in a player's folder: against its branch point for a worktree player, else against HEAD.
func Diff(ctx context.Context, t hc.Terminals, m *Player, stat bool) (string, error) {
	if m.Cwd == "" {
		return "", fmt.Errorf("%s has no folder on record; it was not started by baton", m.Name)
	}
	args := []string{"diff"}
	if stat {
		args = append(args, "--stat")
	}
	base := "HEAD"
	if m.Mode == Worktree && m.Base != "" {
		base = m.Base
	}
	if !isCommitID(base) && base != "HEAD" {
		return "", fmt.Errorf("%s's base %q is not a commit id", m.Name, clip(base, 40))
	}
	args = append(args, base)
	r, err := git(ctx, t, m.Cwd, gitTimeout, args...)
	if err != nil {
		return "", err
	}
	if r.code != 0 {
		return "", gitFailed(m.Cwd, r, args)
	}
	// git diff leaves out files nobody added yet; ls-files lists them without touching a shared index.
	others, err := gitOK(ctx, t, m.Cwd, gitTimeout, "ls-files", "--others", "--exclude-standard")
	if err != nil || others == "" {
		return r.out, err
	}
	var b strings.Builder
	b.WriteString(r.out)
	if r.out != "" {
		b.WriteString("\n")
	}
	b.WriteString("Untracked, not in the diff:\n")
	for _, f := range strings.Split(others, "\n") {
		b.WriteString("  " + f + "\n")
	}
	return b.String(), nil
}

// SetTerminal moves a player from the terminal old to a new one. It fails if the player's terminal is no longer old, so of two racing revives only one is recorded.
func (s *Store) SetTerminal(ctx context.Context, id, name, old, terminal string) (*Ensemble, error) {
	c, err := s.change(ctx, id, func(c *Ensemble) error {
		m := c.Players[name]
		if m == nil {
			return fmt.Errorf("%s is not in the ensemble", name)
		}
		if m.Terminal != old {
			return fmt.Errorf("%s moved to %s meanwhile", name, m.Terminal)
		}
		if other := c.PlayerAt(terminal); other != nil && other != m {
			return fmt.Errorf("terminal %s already belongs to %s", terminal, other.Name)
		}
		if old != terminal {
			for i := range c.Tasks {
				if t := &c.Tasks[i]; c.Dispatches[t.ID].Name == name {
					c.clearRoute(t)
				}
			}
		}
		m.Terminal = terminal
		return nil
	})
	return &c, err
}

// Remove drops a player from the ensemble together with its leases, puts its claimed tasks back on the open list,
// and returns it. The conductor cannot be removed.
func (s *Store) Remove(ctx context.Context, id, name string) (*Player, error) {
	var gone *Player
	_, err := s.change(ctx, id, func(c *Ensemble) error {
		gone = c.Players[name]
		if gone == nil {
			return fmt.Errorf("%s is not in the ensemble", name)
		}
		if c.Conductor == name {
			return fmt.Errorf("%s conducts the ensemble; pass the baton to someone else first", name)
		}
		if gone.Starting != nil && !gone.Interrupted(s.now()) {
			return fmt.Errorf("%s is still starting; remove it once its start ends", name)
		}
		if err := c.removeReviewPlayer(name); err != nil {
			return err
		}
		delete(c.Players, name)
		var keep []Lease
		for _, l := range c.Leases {
			if l.Player != name {
				keep = append(keep, l)
			}
		}
		c.Leases = keep
		for i := range c.Tasks {
			t := &c.Tasks[i]
			if t.AutoTo == name || t.State == Claimed && t.Owner == name {
				c.clearRoute(t)
			}
			if t.State == Claimed && t.Owner == name {
				t.State, t.Owner = Open, ""
			}
		}
		return nil
	})
	if err != nil {
		return gone, err
	}
	_, err = update(ctx, s.Core, activityDoc(id), func(cur *activityState, _ bool) error {
		if _, ok := cur.Activity[name]; !ok {
			return errStop
		}
		delete(cur.Activity, name)
		return nil
	})
	if err != nil && !errors.Is(err, errStop) && s.Warn != nil {
		s.Warn(fmt.Errorf("removed %s but could not clear activity: %w", name, err))
	}
	return gone, nil
}

// Check validates a player's name and mode, defaulting the mode to shared.
func (m *Player) Check() error { return checkPlayer(m) }
