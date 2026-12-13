// Package cli implements the baton command line.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/progamesigner/maestro/internal/crew"
	"github.com/progamesigner/maestro/internal/hc"
)

// Env is everything baton takes from the outside world, so tests can replace it.
type Env struct {
	Getenv     func(string) string
	Stdout     io.Writer
	Stderr     io.Writer
	Dial       func(ctx context.Context, on string) (hc.Full, func(), error)
	Git        func(ctx context.Context, args ...string) (string, error)
	Getwd      func() (string, error)
	Executable string
	Now        func() time.Time
}

// System returns the Env of a real run.
func System(getenv func(string) string, stdout, stderr io.Writer, executable string) Env {
	return Env{
		Getenv: getenv, Stdout: stdout, Stderr: stderr, Executable: executable, Now: time.Now, Getwd: os.Getwd,
		Dial: func(ctx context.Context, on string) (hc.Full, func(), error) {
			bin := getenv("BATON_HC")
			c, err := hc.Dial(ctx, bin, on)
			if err != nil {
				return nil, nil, err
			}
			return hc.Conn{Client: c, Subscriber: hc.Subscriber{Bin: bin}}, func() { c.Close() }, nil
		},
		Git: func(ctx context.Context, args ...string) (string, error) {
			out, err := exec.CommandContext(ctx, "git", args...).Output()
			var ee *exec.ExitError
			if errors.As(err, &ee) {
				return "", fmt.Errorf("git %s: %s", strings.Join(args, " "), strings.TrimSpace(string(ee.Stderr)))
			}
			return string(out), err
		},
	}
}

const usage = `baton leads a Maestro crew of coding agents in herdr.

  baton init --title T [--goal G] [--lead-self --name N --agent A]
  baton init --shape pair|trio --title T --goal G [--agent-lead A] [--agent-impl A] [--agent-review A] [--cwd DIR]
  baton add NAME --agent A [--role R] [--mode shared|worktree|readonly] [--terminal T]
  baton add NAME --agent A --spawn [--cwd DIR] [--on MACHINE] [--model M]   start a new agent
  baton kill NAME [--force]    end a member's terminal; it stays in the crew
  baton revive NAME            start a killed member again
  baton remove NAME            drop a member; end its terminal if baton started it
  baton diff NAME [--stat]     what a member changed in its folder
  baton cue "@name text"       post to members; @all or @you work too
  baton tutti "text"           post to everyone
  baton read [N] [--me] [--since N] [--json]
  baton status                 members, their status, the lead and leases
  baton pass NAME              hand the lead to NAME (or you)
  baton lease GLOB [--ttl 1h]  reserve paths in a shared checkout
  baton unlease [GLOB]         drop one lease, or all of yours
  baton lease check --staged|--push|--tool   used by the git and Claude Code hooks
  baton hook install|uninstall [--claude]   git hooks, or with --claude the Claude Code hook
  baton task add "title" [--to NAME] | claim N | done N [--note T] | drop N | list [--json]
  baton snapshot [--json] [--posts 100]   what the panel shows
  baton close [--cleanup]      close the crew; --cleanup stops its courier
  baton wait [--since N] [--me] [--timeout 10m]   block until new posts arrive; exit 3 on timeout
  baton wait --changed TOKEN [--timeout 25s]      block until the snapshot token moves
  baton courier                delivers posts as members become idle; baton init starts one
  baton outbox wait --crew ID --member NAME --after N [--timeout 25s]   the hub collects a remote outbox
  baton mod install [--dir D] [--link] [--from MOD]  install the herdr-app mod
  baton mod uninstall [--dir D]
  baton install-remote MACHINE [--from MOD]  copy baton to MACHINE's ~/.local/bin
  baton version

Every command takes --crew ID; otherwise MAESTRO_CREW, then the crew this terminal belongs to,
then the only open crew. MAESTRO_HUB sends everything to the core on that machine.
MAESTRO_OUTBOX=1 queues writes in this member's outbox for the hub to collect.
`

type runner struct {
	Env
	ctx  context.Context
	core hc.Full
	st   *crew.Store
}

// commands maps each command that needs a core to its implementation. Files add theirs in init.
var commands = map[string]func(r *runner, args []string) error{
	"init":    (*runner).init,
	"add":     (*runner).add,
	"cue":     func(r *runner, a []string) error { return r.cue(a, "") },
	"tutti":   func(r *runner, a []string) error { return r.cue(a, "@all ") },
	"read":    (*runner).read,
	"status":  (*runner).status,
	"pass":    (*runner).pass,
	"lease":   (*runner).lease,
	"unlease": (*runner).unlease,
}

// offline maps each command that runs without a core. Files add theirs in init.
var offline = map[string]func(r *runner, args []string) error{}

// Run executes one baton command and returns its exit code.
func Run(ctx context.Context, e Env, args []string) int {
	r := &runner{Env: e, ctx: ctx}
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprint(e.Stdout, usage)
		return 0
	}
	cmd, rest := args[0], args[1:]
	if cmd == "hook" {
		return r.report(r.hook(rest))
	}
	if cmd == "lease" && len(rest) > 0 && rest[0] == "check" {
		return r.leaseCheck(rest[1:])
	}
	if run, ok := offline[cmd]; ok {
		return r.report(run(r, rest))
	}
	run, ok := commands[cmd]
	if q, write := queued[cmd]; write && e.Getenv("MAESTRO_OUTBOX") == "1" {
		run, ok = q, true
	}
	if !ok {
		fmt.Fprintf(e.Stderr, "baton: unknown command %q\n\n%s", cmd, usage)
		return 2
	}
	core, closeCore, err := e.Dial(ctx, e.Getenv("MAESTRO_HUB"))
	if err != nil {
		return r.report(err)
	}
	defer closeCore()
	r.core = core
	r.st = &crew.Store{Core: core, Now: e.Now}
	return r.report(run(r, rest))
}

func (r *runner) report(err error) int {
	if err == nil {
		return 0
	}
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	fmt.Fprintln(r.Stderr, "baton:", crew.Flat(err.Error())) // errors can quote stored fields
	if ee, ok := errors.AsType[exitError](err); ok {
		return ee.code
	}
	return 1
}

// parse lets flags and positional arguments interleave, so `baton lease 'src/**' --ttl 2h` works.
func parse(fs *flag.FlagSet, args []string) ([]string, error) {
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		args = fs.Args()
		if len(args) == 0 {
			return pos, nil
		}
		pos = append(pos, args[0])
		args = args[1:]
	}
}

func (r *runner) flags(name string) (*flag.FlagSet, *string) {
	fs := flag.NewFlagSet("baton "+name, flag.ContinueOnError)
	fs.SetOutput(r.Stderr)
	id := fs.String("crew", r.Getenv("MAESTRO_CREW"), "crew id")
	return fs, id
}

func (r *runner) crew(id string) (*crew.Crew, error) {
	return r.st.Resolve(r.ctx, id, r.Getenv("HC_TERMINAL_ID"))
}

// me is the member running baton: MAESTRO_MEMBER, else the member at this terminal, else you.
func (r *runner) me(c *crew.Crew) string {
	if m := r.Getenv("MAESTRO_MEMBER"); m != "" {
		return m
	}
	if m := c.MemberAt(r.Getenv("HC_TERMINAL_ID")); m != nil {
		return m.Name
	}
	return crew.You
}

// admin refuses a crew change that only the lead or the person may make, such as adding or ending members.
func (r *runner) admin(c *crew.Crew, what string) error {
	me, err := r.sender(c)
	if err != nil {
		return err
	}
	if me != c.Lead && me != crew.You {
		return fmt.Errorf("only the lead (%s) or you can %s", c.Lead, what)
	}
	return nil
}

// sender is who a write acts as. Senders are self-declared and cannot be proven, so it refuses the two
// cheap forgeries: a MAESTRO_MEMBER that this terminal's member contradicts, and you from an agent's terminal.
func (r *runner) sender(c *crew.Crew) (string, error) {
	term := r.Getenv("HC_TERMINAL_ID")
	if name := r.Getenv("MAESTRO_MEMBER"); name != "" {
		if m := c.MemberAt(term); m != nil && m.Name != name {
			return "", fmt.Errorf("MAESTRO_MEMBER says %s, but this terminal (%s) is %s's", name, term, m.Name)
		}
	}
	me := r.me(c)
	if me == crew.You && term != "" {
		if t, err := r.core.Get(r.ctx, term); err == nil && t.Labels[crew.LabelMember] != "" {
			return "", fmt.Errorf("this terminal (%s) is member %s's; only the person can act as you", term, t.Labels[crew.LabelMember])
		}
	}
	return me, nil
}

func (r *runner) init(args []string) error {
	fs := flag.NewFlagSet("baton init", flag.ContinueOnError)
	fs.SetOutput(r.Stderr)
	title := fs.String("title", "", "what the crew is for")
	goal := fs.String("goal", "", "the outcome that ends the crew")
	self := fs.Bool("lead-self", false, "join as the lead, at this terminal")
	name := fs.String("name", "lead", "your member name with --lead-self")
	agent := fs.String("agent", "", "your agent with --lead-self (claude, codex, agy, pi…)")
	role := fs.String("role", "lead", "your role with --lead-self")
	noCourier := fs.Bool("no-courier", false, "do not start a courier terminal")
	sh := shapeFlags(fs)
	if _, err := parse(fs, args); err != nil {
		return err
	}
	if *sh.name != "" {
		if *self {
			return errors.New("use either --shape or --lead-self")
		}
		var selfOnly []string
		fs.Visit(func(f *flag.Flag) {
			if f.Name == "agent" || f.Name == "name" || f.Name == "role" {
				selfOnly = append(selfOnly, "--"+f.Name)
			}
		})
		if len(selfOnly) > 0 {
			return fmt.Errorf("%s go with --lead-self; with --shape use --agent-lead, --agent-impl and --agent-review", strings.Join(selfOnly, ", "))
		}
		return r.initShape(*title, *goal, sh, *noCourier)
	}
	if sh.given() {
		return errors.New("--agent-lead, --agent-impl, --agent-review and --cwd need --shape")
	}
	lead := crew.You
	var first *crew.Member
	if *self {
		t := r.Getenv("HC_TERMINAL_ID")
		if t == "" {
			return errors.New("--lead-self needs a herdr terminal (HC_TERMINAL_ID is not set)")
		}
		first = &crew.Member{Name: *name, Agent: *agent, Role: *role, Terminal: t}
		lead = *name
	}
	c, err := r.st.Init(r.ctx, *title, *goal, lead, first)
	if err != nil {
		return err
	}
	if first != nil {
		if err := crew.Bind(r.ctx, r.core, c.ID, c.Members[first.Name]); err != nil {
			fmt.Fprintln(r.Stderr, "baton: could not label your terminal:", err)
		}
	}
	fmt.Fprintf(r.Stdout, "Crew %s (%s) started; %s leads it.\n", c.ID, crew.Flat(c.Title), crew.Flat(c.Lead))
	if !*noCourier {
		r.launchCourier(c.ID)
	}
	fmt.Fprintf(r.Stdout, "Add members with: baton add NAME --agent claude --terminal t7\n")
	return nil
}

func (r *runner) add(args []string) error {
	fs, id := r.flags("add")
	agent := fs.String("agent", "", "claude, codex, agy, pi…")
	role := fs.String("role", "", "what this member does")
	mode := fs.String("mode", crew.Shared, "shared, worktree or readonly")
	terminal := fs.String("terminal", "", "the herdr terminal the member runs in (t7 or machine/t7)")
	spawn := fs.Bool("spawn", false, "start the agent in a new terminal")
	cwd := fs.String("cwd", "", "with --spawn: the folder to work in (default: this one)")
	on := fs.String("on", "", "with --spawn: the machine to run on")
	model := fs.String("model", "", "with --spawn: the agent's model")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return errors.New("usage: baton add NAME --agent A [--role R] [--mode M] [--terminal T | --spawn [--cwd DIR] [--on MACHINE] [--model M]]")
	}
	c, err := r.crew(*id)
	if err != nil {
		return err
	}
	if err := r.admin(c, "add members"); err != nil {
		return err
	}
	if *spawn {
		if *terminal != "" {
			return errors.New("use either --terminal or --spawn")
		}
		_, err := r.spawn(c, crew.Member{Name: pos[0], Agent: *agent, Role: *role, Mode: *mode, On: *on, Model: *model}, *cwd)
		return err
	}
	if *cwd != "" || *on != "" || *model != "" {
		return errors.New("--cwd, --on and --model need --spawn")
	}
	if *terminal != "" {
		// Binding a terminal routes posts into it and lets kill end it, so never take one that is not free.
		if t, err := r.core.Get(r.ctx, *terminal); err == nil {
			if other := t.Labels[crew.LabelCrew]; other != "" && other != c.ID {
				return fmt.Errorf("terminal %s belongs to crew %s", *terminal, other)
			}
			if kind := t.Labels[crew.LabelKind]; kind != "" {
				return fmt.Errorf("terminal %s runs a Maestro %s, not an agent", *terminal, kind)
			}
		}
	}
	c, err = r.st.Add(r.ctx, c.ID, crew.Member{Name: pos[0], Agent: *agent, Role: *role, Mode: *mode, Terminal: *terminal})
	if err != nil {
		return err
	}
	if err := crew.Bind(r.ctx, r.core, c.ID, c.Members[pos[0]]); err != nil {
		fmt.Fprintf(r.Stderr, "baton: could not label %s: %v\n", *terminal, err)
	}
	fmt.Fprintf(r.Stdout, "%s joined crew %s.\n", pos[0], c.ID)
	return nil
}

func (r *runner) cue(args []string, prefix string) error {
	fs, id := r.flags("cue")
	if err := fs.Parse(args); err != nil {
		return err
	}
	text := prefix + strings.Join(fs.Args(), " ")
	c, err := r.crew(*id)
	if err != nil {
		return err
	}
	me, err := r.sender(c)
	if err != nil {
		return err
	}
	p, err := r.st.PostVia(r.ctx, c, me, r.Getenv("HC_TERMINAL_ID"), text)
	if err != nil {
		return err
	}
	var sent, queued []string
	for _, d := range r.st.Notify(r.ctx, c, p) {
		switch {
		case d.Posts > 0:
			sent = append(sent, d.Member)
		case d.Err != nil:
			queued = append(queued, fmt.Sprintf("%s (%v)", d.Member, d.Err))
		default:
			queued = append(queued, fmt.Sprintf("%s (%s)", d.Member, orNone(d.Status)))
		}
	}
	fmt.Fprintf(r.Stdout, "Posted #%d.", p.Seq)
	if len(sent) > 0 {
		fmt.Fprintf(r.Stdout, " Delivered to %s.", strings.Join(sent, ", "))
	}
	if len(queued) > 0 {
		fmt.Fprintf(r.Stdout, " Waiting: %s.", strings.Join(queued, ", "))
	}
	fmt.Fprintln(r.Stdout)
	return nil
}

func orNone(s string) string {
	if s == "" {
		return "no terminal or status"
	}
	return s
}

func (r *runner) read(args []string) error {
	fs, id := r.flags("read")
	mine := fs.Bool("me", false, "only posts addressed to me")
	since := fs.Int("since", 0, "only posts after this number")
	asJSON := fs.Bool("json", false, "print JSON")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	c, err := r.crew(*id)
	if err != nil {
		return err
	}
	if len(pos) == 1 {
		seq, err := strconv.Atoi(strings.TrimPrefix(pos[0], "#"))
		if err != nil {
			return fmt.Errorf("%q is not a post number", pos[0])
		}
		p, full, err := r.st.Read(r.ctx, c, seq)
		if err != nil {
			return err
		}
		if *asJSON {
			p.Text, p.Att = full, ""
			return json.NewEncoder(r.Stdout).Encode(p)
		}
		from := crew.Flat(p.From)
		if p.Via != "" {
			from += " via " + crew.Flat(p.Via)
		}
		// Every body line is prefixed, so none passes for a post of its own.
		body := crew.Continuation + strings.ReplaceAll(crew.Clean(full), "\n", "\n"+crew.Continuation)
		fmt.Fprintf(r.Stdout, "#%d from %s to %s, %s\n\n%s\n", p.Seq, from, crew.Flat(strings.Join(p.To, ", ")), p.At.Local().Format("15:04"), body)
		return nil
	}
	posts, err := r.st.Posts(r.ctx, c, *since)
	if err != nil {
		return err
	}
	me := r.me(c)
	var out []crew.Post
	for _, p := range posts {
		if !*mine || p.Addressed(me) || p.From == me {
			out = append(out, p)
		}
	}
	if *asJSON {
		if out == nil {
			out = []crew.Post{}
		}
		return json.NewEncoder(r.Stdout).Encode(out)
	}
	for _, p := range out {
		fmt.Fprintf(r.Stdout, "%s  %s\n", p.At.Local().Format("15:04"), p.Listing())
	}
	return nil
}

func (r *runner) status(args []string) error {
	fs, id := r.flags("status")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	c, err := r.crew(*id)
	if err != nil {
		return err
	}
	fmt.Fprintf(r.Stdout, "%s (crew %s), led by %s\n", crew.Flat(c.Title), crew.Flat(c.ID), crew.Flat(c.Lead))
	if c.Goal != "" {
		fmt.Fprintf(r.Stdout, "Goal: %s\n", crew.Flat(c.Goal))
	}
	tw := tabwriter.NewWriter(r.Stdout, 0, 0, 2, ' ', 0)
	for _, n := range c.MemberNames() {
		m := c.Members[n]
		st := "-"
		if m.Terminal != "" {
			if s, err := r.core.Status(r.ctx, m.Terminal); err != nil {
				st = "gone"
			} else {
				st = orDash(s)
			}
		}
		fmt.Fprintf(tw, "  %s\t%s\t%s\t%s\t%s\t%s\n", crew.Flat(n), orDash(m.Agent), orDash(m.Role), crew.Flat(m.Mode), orDash(m.Terminal), orDash(st))
	}
	tw.Flush()
	if live := c.Live(r.now()); len(live) > 0 {
		fmt.Fprintln(r.Stdout, "Leases:")
		for _, l := range live {
			fmt.Fprintf(tw, "  %s\t%s\tuntil %s\n", crew.Flat(l.Glob), crew.Flat(l.Member), l.Expires.Local().Format("15:04"))
		}
		tw.Flush()
	}
	fmt.Fprintln(r.Stdout, r.courierStatus(c.ID))
	return nil
}

// orDash flattens a stored field for a table cell, or gives "-" for an empty one.
func orDash(s string) string {
	if s = crew.Flat(s); s == "" {
		return "-"
	}
	return s
}

func (r *runner) now() time.Time {
	if r.Now != nil {
		return r.Now().UTC()
	}
	return time.Now().UTC()
}

func (r *runner) pass(args []string) error {
	fs, id := r.flags("pass")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return errors.New("usage: baton pass NAME")
	}
	c, err := r.crew(*id)
	if err != nil {
		return err
	}
	me, err := r.sender(c)
	if err != nil {
		return err
	}
	c, err = r.st.Pass(r.ctx, c.ID, me, pos[0])
	if err != nil {
		return err
	}
	fmt.Fprintf(r.Stdout, "%s now leads crew %s.\n", crew.Flat(c.Lead), c.ID)
	if c.Lead != crew.You {
		p, err := r.st.PostVia(r.ctx, c, me, r.Getenv("HC_TERMINAL_ID"), "@"+c.Lead+" You lead this crew now. Run baton status and baton read to catch up.")
		if err == nil {
			r.st.Notify(r.ctx, c, p)
		}
	}
	return nil
}

func (r *runner) lease(args []string) error {
	fs, id := r.flags("lease")
	ttl := fs.Duration("ttl", time.Hour, "how long to hold it")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return errors.New("usage: baton lease GLOB [--ttl 1h]")
	}
	c, err := r.crew(*id)
	if err != nil {
		return err
	}
	me, err := r.sender(c)
	if err != nil {
		return err
	}
	l, err := r.st.Lease(r.ctx, c.ID, me, pos[0], *ttl)
	if err != nil {
		return err
	}
	fmt.Fprintf(r.Stdout, "%s holds %s until %s.\n", crew.Flat(l.Member), crew.Flat(l.Glob), l.Expires.Local().Format("15:04"))
	return nil
}

func (r *runner) unlease(args []string) error {
	fs, id := r.flags("unlease")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) > 1 {
		return errors.New("usage: baton unlease [GLOB]")
	}
	c, err := r.crew(*id)
	if err != nil {
		return err
	}
	glob := ""
	if len(pos) == 1 {
		glob = pos[0]
	}
	me, err := r.sender(c)
	if err != nil {
		return err
	}
	n, err := r.st.Unlease(r.ctx, c.ID, me, glob)
	if err != nil {
		return err
	}
	fmt.Fprintf(r.Stdout, "Dropped %d lease(s).\n", n)
	return nil
}
