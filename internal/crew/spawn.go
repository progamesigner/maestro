package crew

import (
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/progamesigner/maestro/internal/hc"
)

// LabelRole carries a spawned member's role.
const LabelRole = "maestro.role"

// modelFlags maps each agent baton can start to the flag that picks its model.
var modelFlags = map[string]string{"claude": "--model", "codex": "--model", "agy": "--model", "pi": "--model"}

// Agents lists the agents baton can start.
func Agents() []string {
	out := make([]string, 0, len(modelFlags))
	for a := range modelFlags {
		out = append(out, a)
	}
	slices.Sort(out)
	return out
}

// AgentArgv is the command line that starts an agent with its first message.
func AgentArgv(agent, model, brief string) ([]string, error) {
	flag, ok := modelFlags[agent]
	if !ok {
		return nil, fmt.Errorf("baton cannot start agent %q; known agents: %s", agent, strings.Join(Agents(), ", "))
	}
	argv := []string{agent}
	if model != "" {
		argv = append(argv, flag, model)
	}
	return append(argv, brief), nil
}

// Branch is the branch of a worktree member.
func Branch(crewID, member string) string { return "maestro/" + crewID + "/" + member }

// git runs git in dir on the member's machine. It returns stdout and the exit code; err means git did not run.
func git(ctx context.Context, t hc.Terminals, on, dir string, args ...string) (string, int, error) {
	res, err := t.Exec(ctx, hc.ExecSpec{Argv: append([]string{"git", "-C", dir}, args...), On: on, Timeout: 60})
	if err != nil {
		return "", 0, fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
	}
	if res.TimedOut {
		return "", 0, fmt.Errorf("git %s timed out", strings.Join(args, " "))
	}
	return string(res.Stdout), res.Code, nil
}

// gitOK is git that fails unless git exits 0.
func gitOK(ctx context.Context, t hc.Terminals, on, dir string, args ...string) (string, error) {
	out, code, err := git(ctx, t, on, dir, args...)
	if err == nil && code != 0 {
		err = fmt.Errorf("git %s in %s failed (exit %d)", strings.Join(args, " "), dir, code)
	}
	return strings.TrimSpace(out), err
}

// Prepare sets m.Cwd from cwd and the member's mode. A worktree member gets a new git worktree on its own
// branch, from the current HEAD of cwd's repository, under the main checkout's .worktrees folder.
func Prepare(ctx context.Context, t hc.Terminals, crewID string, m *Member, cwd string) error {
	if m.Mode != Worktree {
		m.Cwd = cwd
		return nil
	}
	if cwd == "" {
		return errors.New("worktree mode needs --cwd inside a git repository")
	}
	common, err := gitOK(ctx, t, m.On, cwd, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return fmt.Errorf("%s is not in a git repository: %w", cwd, err)
	}
	if path.Base(common) != ".git" {
		return fmt.Errorf("%s has no main checkout (git dir %s)", cwd, common)
	}
	root := path.Dir(common)
	head, err := gitOK(ctx, t, m.On, cwd, "rev-parse", "HEAD")
	if err != nil {
		return fmt.Errorf("%s has no commit to branch from: %w", cwd, err)
	}
	rel := ".worktrees/maestro-" + crewID + "-" + m.Name
	switch _, code, err := git(ctx, t, m.On, root, "check-ignore", "-q", rel); {
	case err != nil:
		return err
	case code == 1:
		return fmt.Errorf("git does not ignore .worktrees/ in %s; add .worktrees/ to its .gitignore first", root)
	case code != 0:
		return fmt.Errorf("git check-ignore in %s failed (exit %d)", root, code)
	}
	dir := root + "/" + rel
	if _, err := gitOK(ctx, t, m.On, root, "worktree", "add", "-b", Branch(crewID, m.Name), dir, head); err != nil {
		return err
	}
	m.Cwd, m.Base = dir, head
	return nil
}

func machineOf(address string) string {
	if i := strings.LastIndex(address, "/"); i >= 0 {
		return address[:i]
	}
	return ""
}

// terminalName is the member's name if no live terminal on its machine has it, else name-crewID, then name-crewID-2…
func terminalName(ctx context.Context, t hc.Terminals, crewID string, m *Member) (string, error) {
	live, err := t.List(ctx, nil)
	if err != nil {
		return "", err
	}
	taken := map[string]bool{}
	for _, l := range live {
		if machineOf(l.Address) == m.On && l.Name != "" {
			taken[l.Name] = true
		}
	}
	name := m.Name
	for n := 1; taken[name]; n++ {
		name = m.Name + "-" + crewID
		if n > 1 {
			name += fmt.Sprintf("-%d", n)
		}
	}
	return name, nil
}

// Start runs a member's agent in a new terminal with brief as its first message, and sets m.Terminal.
// A non-empty hub is passed on as MAESTRO_HUB.
func Start(ctx context.Context, t hc.Terminals, crewID string, m *Member, hub, brief string) error {
	argv, err := AgentArgv(m.Agent, m.Model, brief)
	if err != nil {
		return err
	}
	name, err := terminalName(ctx, t, crewID, m)
	if err != nil {
		return err
	}
	env := map[string]string{"MAESTRO_CREW": crewID, "MAESTRO_MEMBER": m.Name}
	if hub != "" {
		env["MAESTRO_HUB"] = hub
	}
	labels := map[string]string{LabelCrew: crewID, LabelMember: m.Name}
	if m.Role != "" {
		labels[LabelRole] = m.Role
	}
	term, err := t.Run(ctx, hc.RunSpec{Argv: argv, Cwd: m.Cwd, Env: env, Labels: labels, Name: name, On: m.On, OutliveParent: true})
	if err != nil {
		return fmt.Errorf("start %s: %w", m.Agent, err)
	}
	m.Terminal = term.Address
	return nil
}

// Running reports whether a member's terminal is still live.
func Running(ctx context.Context, t hc.Terminals, m *Member) bool {
	if m.Terminal == "" {
		return false
	}
	term, err := t.Get(ctx, m.Terminal)
	return err == nil && term.State == "live"
}

// Diff is git diff in a member's folder: against its branch point for a worktree member, else against HEAD.
func Diff(ctx context.Context, t hc.Terminals, m *Member, stat bool) (string, error) {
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
	out, code, err := git(ctx, t, m.On, m.Cwd, append(args, base)...)
	if err == nil && code != 0 {
		err = fmt.Errorf("git diff in %s failed (exit %d)", m.Cwd, code)
	}
	return out, err
}

// SetTerminal records the terminal a member now runs in.
func (s *Store) SetTerminal(ctx context.Context, id, name, terminal string) (*Crew, error) {
	c, err := update(ctx, s.Core, crewDoc(id), func(c *Crew, exists bool) error {
		if !exists {
			return fmt.Errorf("no crew %s on this core", id)
		}
		m := c.Members[name]
		if m == nil {
			return fmt.Errorf("%s is not in the crew", name)
		}
		if other := c.MemberAt(terminal); other != nil && other != m {
			return fmt.Errorf("terminal %s already belongs to %s", terminal, other.Name)
		}
		m.Terminal = terminal
		return nil
	})
	return &c, err
}

// Remove drops a member from the crew together with its leases, and returns it. The lead cannot be removed.
func (s *Store) Remove(ctx context.Context, id, name string) (*Member, error) {
	var gone *Member
	_, err := update(ctx, s.Core, crewDoc(id), func(c *Crew, exists bool) error {
		if !exists {
			return fmt.Errorf("no crew %s on this core", id)
		}
		gone = c.Members[name]
		if gone == nil {
			return fmt.Errorf("%s is not in the crew", name)
		}
		if c.Lead == name {
			return fmt.Errorf("%s leads the crew; pass the baton to someone else first", name)
		}
		delete(c.Members, name)
		var keep []Lease
		for _, l := range c.Leases {
			if l.Member != name {
				keep = append(keep, l)
			}
		}
		c.Leases = keep
		return nil
	})
	return gone, err
}

// Check validates a member's name and mode, defaulting the mode to shared.
func (m *Member) Check() error { return checkMember(m) }
