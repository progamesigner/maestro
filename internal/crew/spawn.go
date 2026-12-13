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

// agentFlags maps each agent baton can start to the flag that picks its model and the flag, if any,
// that must precede an initial prompt for the session to stay interactive (agy takes no positional prompt).
var agentFlags = map[string]struct{ model, prompt string }{
	"claude": {"--model", ""},
	"codex":  {"--model", ""},
	"agy":    {"--model", "-i"},
	"pi":     {"--model", ""},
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
	argv := []string{agent}
	if model != "" {
		argv = append(argv, flags.model, model)
	}
	if flags.prompt != "" {
		argv = append(argv, flags.prompt)
	}
	return append(argv, brief), nil
}

// Branch is the branch of a worktree member.
func Branch(crewID, member string) string { return "maestro/" + crewID + "/" + member }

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

// git runs git in dir on the member's machine. err means git did not run or did not finish.
func git(ctx context.Context, t hc.Terminals, on, dir string, timeout float64, args ...string) (gitRun, error) {
	res, err := t.Exec(ctx, hc.ExecSpec{Argv: append([]string{"git", "-C", dir}, args...), On: on, Timeout: timeout})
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
func gitOK(ctx context.Context, t hc.Terminals, on, dir string, timeout float64, args ...string) (string, error) {
	r, err := git(ctx, t, on, dir, timeout, args...)
	if err == nil && r.code != 0 {
		err = gitFailed(dir, r, args)
	}
	return strings.TrimSpace(r.out), err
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
	common, err := gitOK(ctx, t, m.On, cwd, gitTimeout, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return fmt.Errorf("%s is not in a git repository: %w", cwd, err)
	}
	if path.Base(common) != ".git" {
		return fmt.Errorf("%s has no main checkout (git dir %s)", cwd, common)
	}
	root := path.Dir(common)
	head, err := gitOK(ctx, t, m.On, cwd, gitTimeout, "rev-parse", "HEAD")
	if err != nil {
		return fmt.Errorf("%s has no commit to branch from: %w", cwd, err)
	}
	rel := ".worktrees/maestro-" + crewID + "-" + m.Name
	switch r, err := git(ctx, t, m.On, root, gitTimeout, "check-ignore", "-q", rel); {
	case err != nil:
		return err
	case r.code == 1:
		return fmt.Errorf("git does not ignore .worktrees/ in %s; add .worktrees/ to its .gitignore first", root)
	case r.code != 0:
		return gitFailed(root, r, []string{"check-ignore", "-q", rel})
	}
	dir := root + "/" + rel
	if _, err := gitOK(ctx, t, m.On, root, worktreeAddTimeout, "worktree", "add", "-b", Branch(crewID, m.Name), dir, head); err != nil {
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
// The agent runs on the hub or, with m.On, on a machine the hub added, so it gets no MAESTRO_HUB; a member on
// another machine gets MAESTRO_OUTBOX=1.
func Start(ctx context.Context, t hc.Terminals, crewID string, m *Member, brief string) error {
	argv, err := AgentArgv(m.Agent, m.Model, brief)
	if err != nil {
		return err
	}
	name, err := terminalName(ctx, t, crewID, m)
	if err != nil {
		return err
	}
	env := map[string]string{"MAESTRO_CREW": crewID, "MAESTRO_MEMBER": m.Name}
	if m.On != "" {
		env["MAESTRO_OUTBOX"] = "1" // a remote member's writes go to an outbox that the hub drains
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

// Running reports whether a member's terminal is still live. It fails when this connection cannot reach the
// terminal, which says nothing about whether the agent there still runs.
func Running(ctx context.Context, t hc.Terminals, m *Member) (bool, error) {
	if m.Terminal == "" {
		return false, nil
	}
	term, err := t.Get(ctx, m.Terminal)
	if errors.Is(err, hc.ErrUnreachable) {
		return false, fmt.Errorf("%s runs on %s, which this machine reaches only through the hub (%w); run this on the hub",
			m.Name, MachineOf(m.Terminal), hc.ErrUnreachable)
	}
	return err == nil && term.State == "live", nil
}

// Ours reports whether m's terminal is live and still the one baton started for m in crew id: m has a folder on
// record and the terminal's labels name this crew and member. Owner is the other crew a live terminal's labels
// name now, whether or not baton started it, so nothing here touches that crew's terminal.
func Ours(ctx context.Context, t hc.Terminals, id string, m *Member) (ours bool, owner string) {
	if m.Terminal == "" {
		return false, ""
	}
	term, err := t.Get(ctx, m.Terminal)
	if err != nil || term.State != "live" {
		return false, ""
	}
	if c := term.Labels[LabelCrew]; c != "" && c != id {
		return false, c
	}
	return m.Cwd != "" && term.Labels[LabelCrew] == id && term.Labels[LabelMember] == m.Name, ""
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
	if !isCommitID(base) && base != "HEAD" {
		return "", fmt.Errorf("%s's base %q is not a commit id", m.Name, clip(base, 40))
	}
	args = append(args, base)
	r, err := git(ctx, t, m.On, m.Cwd, gitTimeout, args...)
	if err != nil {
		return "", err
	}
	if r.code != 0 {
		return "", gitFailed(m.Cwd, r, args)
	}
	// git diff leaves out files nobody added yet; ls-files lists them without touching a shared index.
	others, err := gitOK(ctx, t, m.On, m.Cwd, gitTimeout, "ls-files", "--others", "--exclude-standard")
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

// SetTerminal moves a member from the terminal old to a new one, and records baton's path there unless it is
// empty. It fails if the member's terminal is no longer old, so of two racing revives only one is recorded.
func (s *Store) SetTerminal(ctx context.Context, id, name, old, terminal, baton string) (*Crew, error) {
	c, err := update(ctx, s.Core, crewDoc(id), func(c *Crew, exists bool) error {
		if !exists {
			return fmt.Errorf("no crew %s on this core", id)
		}
		m := c.Members[name]
		if m == nil {
			return fmt.Errorf("%s is not in the crew", name)
		}
		if m.Terminal != old {
			return fmt.Errorf("%s moved to %s meanwhile", name, m.Terminal)
		}
		if other := c.MemberAt(terminal); other != nil && other != m {
			return fmt.Errorf("terminal %s already belongs to %s", terminal, other.Name)
		}
		m.Terminal = terminal
		if baton != "" {
			m.Baton = baton
		}
		return nil
	})
	return &c, err
}

// Remove drops a member from the crew together with its leases, puts its claimed tasks back on the open list,
// and returns it. The lead cannot be removed.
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
		for i := range c.Tasks {
			if t := &c.Tasks[i]; t.State == Claimed && t.Owner == name {
				t.State, t.Owner = Open, ""
			}
		}
		return nil
	})
	return gone, err
}

// Check validates a member's name and mode, defaulting the mode to shared.
func (m *Member) Check() error { return checkMember(m) }
