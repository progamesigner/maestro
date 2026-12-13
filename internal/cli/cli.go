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

// hubConn is how a connection dialed with MAESTRO_HUB reaches the hub's terminals.
func hubConn(f hc.Full, on string) hc.Full {
	if on == "" {
		return f
	}
	return hc.OnHub(f, on)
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
			return hubConn(hc.Conn{Client: c, Subscriber: hc.Subscriber{Bin: bin}}, on), func() { c.Close() }, nil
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

  baton init --title T [--goal G] [--lead-self --name N --agent A] [--no-courier]
  baton add NAME --agent A [--role R] [--mode shared|worktree|readonly] [--terminal T]
  baton add NAME --agent A --spawn [--cwd DIR] [--on MACHINE [--remote-baton PATH]] [--model M]   start a new agent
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
  baton lease check --staged   used by the pre-commit hook
  baton hook install|uninstall
  baton task add "title" [--to NAME] | claim N | done N [--note T] | drop N | list [--json]
  baton snapshot [--json] [--posts 100]   what the panel shows
  baton close [--cleanup]      close the crew; --cleanup stops its courier
  baton wait [--since N] [--me] [--timeout 10m]   block until new posts arrive; exit 3 on timeout
  baton wait --changed TOKEN [--timeout 25s]      block until the snapshot token moves
  baton courier [--remote-baton PATH]   delivers posts as members become idle; baton init starts one
  baton outbox wait --crew ID --member NAME --after N [--timeout 25s]   the hub collects a remote outbox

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
	run, ok := commands[cmd]
	if ok && e.Getenv("MAESTRO_OUTBOX") == "1" {
		if q, write := queued[cmd]; write {
			run = q
		} else if !onCopy[cmd] {
			return r.report(fmt.Errorf("baton %s changes the crew, and this machine has only a copy of it; run it on the hub", cmd))
		}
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
	fmt.Fprintln(r.Stderr, "baton:", err)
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
	return r.st.Resolve(r.ctx, id, r.terminalID())
}

// terminalID is this terminal's address as the crew's documents name it. Under MAESTRO_HUB they name the
// hub's terminals, so a local HC_TERMINAL_ID means nothing there; MAESTRO_MEMBER says who is calling.
func (r *runner) terminalID() string {
	if r.Getenv("MAESTRO_HUB") != "" {
		return ""
	}
	return r.Getenv("HC_TERMINAL_ID")
}

// me is the member running baton: MAESTRO_MEMBER, else the member at this terminal, else you.
func (r *runner) me(c *crew.Crew) string {
	if m := r.Getenv("MAESTRO_MEMBER"); m != "" {
		return m
	}
	if m := c.MemberAt(r.terminalID()); m != nil {
		return m.Name
	}
	return crew.You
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
	if _, err := parse(fs, args); err != nil {
		return err
	}
	lead := crew.You
	var first *crew.Member
	if *self {
		if r.Getenv("MAESTRO_HUB") != "" {
			return errors.New("--lead-self records this terminal, which the hub cannot reach by that name; run it on the hub")
		}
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
	fmt.Fprintf(r.Stdout, "Crew %s (%s) started; %s leads it.\n", c.ID, c.Title, c.Lead)
	if hub := r.Getenv("MAESTRO_HUB"); hub != "" && !*noCourier {
		// The courier runs on the hub, with the hub's baton; the connection routes Run there.
		baton, err := crew.BatonOn(r.ctx, r.core, hub, "")
		var t hc.Terminal
		if err == nil {
			t, err = r.startCourier(c.ID, baton)
		}
		if err != nil {
			fmt.Fprintf(r.Stderr, "baton: could not start the courier on %s: %v\nRun this there:\n  %s\n", hub, err, r.courierCommand(c.ID, "baton"))
		} else {
			fmt.Fprintf(r.Stdout, "Its courier runs in %s on %s.\n", t.Address, hub)
		}
	} else if !*noCourier {
		if t, err := r.startCourier(c.ID, r.Executable); err != nil {
			fmt.Fprintf(r.Stderr, "baton: could not start the courier: %v\nStart it with: %s\n", err, r.courierCommand(c.ID, r.Executable))
		} else {
			fmt.Fprintf(r.Stdout, "Its courier runs in %s.\n", t.Address)
		}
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
	remote := fs.String("remote-baton", r.Getenv("MAESTRO_REMOTE_BATON"), "with --on: baton's path there (default: ~/.local/bin/baton if present, else baton)")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return errors.New("usage: baton add NAME --agent A [--role R] [--mode M] [--terminal T | --spawn [--cwd DIR] [--on MACHINE [--remote-baton PATH]] [--model M]]")
	}
	remoteSet := false
	fs.Visit(func(f *flag.Flag) { remoteSet = remoteSet || f.Name == "remote-baton" })
	if remoteSet && (!*spawn || *on == "") {
		return errors.New("--remote-baton needs --spawn --on")
	}
	c, err := r.crew(*id)
	if err != nil {
		return err
	}
	if *spawn {
		if *terminal != "" {
			return errors.New("use either --terminal or --spawn")
		}
		r.st.RemoteBaton = *remote
		return r.spawn(c, crew.Member{Name: pos[0], Agent: *agent, Role: *role, Mode: *mode, On: *on, Model: *model}, *cwd)
	}
	if *cwd != "" || *on != "" || *model != "" {
		return errors.New("--cwd, --on and --model need --spawn")
	}
	addr := *terminal
	if hub := r.Getenv("MAESTRO_HUB"); hub != "" && addr != "" {
		// The crew names the hub's terminals; this machine names them hub/tN.
		rest, ok := strings.CutPrefix(addr, hub+"/")
		if !ok || rest == "" || strings.Contains(rest, "/") {
			return fmt.Errorf("name the terminal as %s/tN, as this machine sees it, or run this on the hub", hub)
		}
		addr = rest
	}
	c, err = r.st.Add(r.ctx, c.ID, crew.Member{Name: pos[0], Agent: *agent, Role: *role, Mode: *mode, Terminal: addr})
	if err != nil {
		return err
	}
	if err := crew.Bind(r.ctx, r.core, c.ID, c.Members[pos[0]]); err != nil {
		// Unbound, the courier would deliver to a terminal that does not know it is this member.
		if _, rerr := r.st.Remove(r.ctx, c.ID, pos[0]); rerr != nil {
			return fmt.Errorf("label %s: %w; also could not take %s out again: %v", *terminal, err, pos[0], rerr)
		}
		return fmt.Errorf("label %s: %w", *terminal, err)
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
	p, err := r.st.Post(r.ctx, c, r.me(c), text)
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
		fmt.Fprintf(r.Stdout, "#%d from %s to %s, %s\n\n%s\n", p.Seq, p.From, strings.Join(p.To, ", "), p.At.Local().Format("15:04"), full)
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
		fmt.Fprintf(r.Stdout, "%s  %s\n", p.At.Local().Format("15:04"), p.Line())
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
	fmt.Fprintf(r.Stdout, "%s (crew %s), led by %s\n", c.Title, c.ID, c.Lead)
	if c.Goal != "" {
		fmt.Fprintf(r.Stdout, "Goal: %s\n", c.Goal)
	}
	tw := tabwriter.NewWriter(r.Stdout, 0, 0, 2, ' ', 0)
	for _, n := range c.MemberNames() {
		m := c.Members[n]
		st := "-"
		if m.Terminal != "" {
			if s, err := r.core.Status(r.ctx, m.Terminal); errors.Is(err, hc.ErrUnreachable) {
				st = "-" // two hops from this machine
			} else if err != nil {
				st = "gone"
			} else {
				st = orDash(s)
			}
		}
		fmt.Fprintf(tw, "  %s\t%s\t%s\t%s\t%s\t%s\n", n, orDash(m.Agent), orDash(m.Role), m.Mode, orDash(m.Terminal), st)
	}
	tw.Flush()
	if live := c.Live(r.now()); len(live) > 0 {
		fmt.Fprintln(r.Stdout, "Leases:")
		for _, l := range live {
			fmt.Fprintf(tw, "  %s\t%s\tuntil %s\n", l.Glob, l.Member, l.Expires.Local().Format("15:04"))
		}
		tw.Flush()
	}
	fmt.Fprintln(r.Stdout, r.courierStatus(c.ID))
	return nil
}

func orDash(s string) string {
	if s == "" {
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
	c, err = r.st.Pass(r.ctx, c.ID, r.me(c), pos[0])
	if err != nil {
		return err
	}
	fmt.Fprintf(r.Stdout, "%s now leads crew %s.\n", c.Lead, c.ID)
	if c.Lead != crew.You {
		p, err := r.st.Post(r.ctx, c, r.me(c), "@"+c.Lead+" You lead this crew now. Run baton status and baton read to catch up.")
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
	l, err := r.st.Lease(r.ctx, c.ID, r.me(c), pos[0], *ttl)
	if err != nil {
		return err
	}
	fmt.Fprintf(r.Stdout, "%s holds %s until %s.\n", l.Member, l.Glob, l.Expires.Local().Format("15:04"))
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
	n, err := r.st.Unlease(r.ctx, c.ID, r.me(c), glob)
	if err != nil {
		return err
	}
	fmt.Fprintf(r.Stdout, "Dropped %d lease(s).\n", n)
	return nil
}
