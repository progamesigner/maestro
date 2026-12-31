// Package cli implements the baton command line.
package cli

import (
	"bufio"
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

	"github.com/progamesigner/maestro/internal/ensemble"
	"github.com/progamesigner/maestro/internal/hc"
)

// Env is everything baton takes from the outside world, so tests can replace it.
type Env struct {
	Getenv     func(string) string
	Stdout     io.Writer
	Stderr     io.Writer
	Dial       func(ctx context.Context) (hc.Full, func(), error)
	Git        func(ctx context.Context, args ...string) (string, error)
	Getwd      func() (string, error)
	Executable string
	Now        func() time.Time
	// Confirm asks the person a yes/no question; errNoPrompt when nobody can answer it here.
	Confirm func(question string) (bool, error)
}

// errNoPrompt means baton cannot ask: standard input is not a terminal.
var errNoPrompt = errors.New("no terminal to ask on")

// System returns the Env of a real run.
func System(getenv func(string) string, stdout, stderr io.Writer, executable string) Env {
	return Env{
		Getenv: getenv, Stdout: stdout, Stderr: stderr, Executable: executable, Now: time.Now, Getwd: os.Getwd,
		Confirm: func(question string) (bool, error) {
			for _, f := range []*os.File{os.Stdin, os.Stderr} {
				if fi, err := f.Stat(); err != nil || fi.Mode()&os.ModeCharDevice == 0 {
					return false, errNoPrompt
				}
			}
			fmt.Fprint(stderr, question+" [y/N] ")
			line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
			answer := strings.ToLower(strings.TrimSpace(line))
			return answer == "y" || answer == "yes", nil
		},
		Dial: func(ctx context.Context) (hc.Full, func(), error) {
			bin := getenv("BATON_HC")
			// hc connect outlives Ctrl-C, so a delivery can still commit and release its claim; close ends it.
			c, err := hc.Dial(context.WithoutCancel(ctx), bin)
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

const usage = `baton conducts a Maestro ensemble of coding agents in herdr.

Start here:
  baton init --conductor claude --title "Checkout revamp" --goal "Ship the cart behind a flag"
  baton status                 then watch the ensemble; baton log shows the board

Start an ensemble and its players:
  baton init --conductor A --title T --goal G [--space ID] [--model M] [--name N] [--cwd DIR] [--max-players N] [--no-hooks] [--no-courier] [--json]
                               start agent A to conduct; it adds the other players
  baton init --title T --conduct-terminal ID [--cwd DIR] [--goal G]   use an idle agent without sending a cue
  baton init --title T [--goal G] [--cwd DIR] [--max-players N] [--conduct-here --name N --agent A] [--no-courier] [--json]
                               you conduct, or with --conduct-here the agent at this terminal
  baton add NAME --agent A [--role R] [--mode shared|worktree|readonly] [--terminal T]
  baton add NAME --agent A --spawn [--space ID] [--cwd DIR] [--model M] [--no-hooks]   start a new agent, in the ensemble's folder
  baton pass NAME              hand the baton to NAME (or you)
  baton limit [N]              how many players the ensemble may hold (4 unless you set more)

Talk and read:
  baton cue --option A --option B [--recommend N] -- @you question
  baton snooze KEY --for 15m|1h|1d  hide a need temporarily, except blocked players
  baton snooze --clear KEY     show a snoozed item again
  baton answer N K [-- note]   choose option K on post N
  baton cue "@name text"       post to players; @all or @you work too
  baton tutti "text"           post to everyone
  baton log [--from NAME] [--to NAME] [--since N] [--grep TEXT] [-n 50] [--json]   the board, one line a post
  baton read [N] [--me] [--since N] [--json]   one post in full, or every post
  baton wait [--since N] [--me] [--timeout 10m]   block until new posts arrive; exit 3 on timeout

Watch and steer players:
  baton status                 players, their status, task and undelivered posts; the conductor, leases and what needs you, including stalled tasks
  baton diff NAME [--stat]     what a player changed in its folder
  baton peek NAME [--lines 40] [--json]   a player's recent screen (at most 2000 lines)
  baton kill NAME [--force]    end a player's terminal; it stays in the ensemble
  baton revive NAME [--space ID]  start a killed player again
  baton remove NAME            drop a player; end its terminal if baton started it

Work:
  baton source profiles --json
  baton source test --source-profile NAME --json
  baton source browse --source-profile NAME [--source-path FOLDER] [--cursor CURSOR] --json
  baton source preview --source markdown|muninn --source-path PATH [--source-profile NAME] [--cwd DIR | --ensemble ID] [--json]
  baton source apply --ensemble ID --source KIND --source-path PATH [--source-profile NAME] --source-token TOKEN
  baton source clear --ensemble ID
  baton task add "title" [--to NAME | --key KEY] [--after ID]... [--parent ID] [--accept TEXT]...
  baton task claim N | done N [--note T] | drop N | list [--json]
  baton task route N NAME | route N --clear   set or clear automatic assignment by the courier
  baton review require N REVIEWER | approve N --note TEXT | reject N --note TEXT | retry N --note TEXT
  baton task give N NAME | reopen N [--note T]   hand a task to NAME; send a done task back
  baton lease GLOB [--ttl 1h]  reserve paths in a shared checkout
  baton unlease [GLOB]         drop one lease, or all of yours
  baton lease break GLOB|NAME  release another player's lease and tell it (the conductor or you)
  baton hook install|uninstall [--claude]   git hooks, or with --claude the Claude Code hook
  baton close [--cleanup] [--stop [--yes]]   close the ensemble; --cleanup stops its courier,
                               --stop also ends the agents baton started (it asks first)

Used by the panel and hooks:
  baton snapshot [--json] [--posts 100]   what the panel shows
  baton wait --changed TOKEN [--timeout 25s]      block until the snapshot token moves
  baton lease check --staged|--push|--tool   used by the git and Claude Code hooks
  baton courier                delivers posts as players become idle; baton init starts one
  baton mod install [--dir D] [--link] [--from MOD]  install the herdr-app mod
  baton mod uninstall [--dir D]
  baton version
  baton doctor [--json]        check hc, the core, the mod, the courier, players and hooks

Every command takes --ensemble ID; otherwise MAESTRO_ENSEMBLE, then the ensemble this terminal belongs to,
then the only open ensemble.
`

type runner struct {
	Env
	space string
	ctx   context.Context
	core  hc.Full
	st    *ensemble.Store
}

// player is the MAESTRO_PLAYER the agent was started with.
func (r *runner) playerName() string { return r.Getenv("MAESTRO_PLAYER") }

// commands maps each command that needs a core to its implementation.
var commands = map[string]func(r *runner, args []string) error{
	"add":      (*runner).add,
	"close":    (*runner).close,
	"courier":  (*runner).courier,
	"snooze":   (*runner).snooze,
	"answer":   (*runner).answer,
	"cue":      func(r *runner, a []string) error { return r.cue(a, "") },
	"diff":     (*runner).diff,
	"init":     (*runner).init,
	"kill":     (*runner).kill,
	"lease":    (*runner).lease,
	"limit":    (*runner).limit,
	"log":      (*runner).log,
	"pass":     (*runner).pass,
	"peek":     (*runner).peek,
	"read":     (*runner).read,
	"remove":   (*runner).remove,
	"revive":   (*runner).revive,
	"snapshot": (*runner).snapshot,
	"status":   (*runner).status,
	"review":   (*runner).review,
	"task":     (*runner).task,
	"source":   (*runner).source,
	"tutti":    func(r *runner, a []string) error { return r.cue(a, "@all ") },
	"unlease":  (*runner).unlease,
	"wait":     (*runner).wait,
}

// offline maps each command that runs without a core.
var offline = map[string]func(r *runner, args []string) error{
	"doctor":  (*runner).doctor,
	"mod":     (*runner).mod,
	"version": (*runner).version,
}

// Run executes one baton command and returns its exit code.
func Run(ctx context.Context, e Env, args []string) int {
	r := &runner{Env: e, ctx: ctx}
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprint(e.Stdout, usage)
		if len(args) > 1 && args[1] == "cue" {
			fmt.Fprintln(e.Stdout, ensemble.AskHelp)
		}
		return 0
	}
	cmd, rest := args[0], args[1:]
	if cmd == "source" && len(rest) > 0 {
		switch rest[0] {
		case "profiles", "test", "browse":
			return r.report(r.sourcePicker(rest[0], rest[1:]))
		}
	}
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
	if !ok {
		fmt.Fprintf(e.Stderr, "baton: unknown command %q\n\n%s", cmd, usage)
		return 2
	}
	core, closeCore, err := e.Dial(ctx)
	if err != nil {
		return r.report(err)
	}
	defer closeCore()
	r.core = core
	r.st = &ensemble.Store{Core: core, Now: e.Now, Warn: func(err error) { fmt.Fprintln(r.Stderr, "baton: warning:", err) }}
	return r.report(run(r, rest))
}

func (r *runner) report(err error) int {
	if err == nil {
		return 0
	}
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	fmt.Fprintln(r.Stderr, "baton:", ensemble.Flat(err.Error())) // errors can quote stored fields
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

// A usage suffix starting with [ allows the single argument to be omitted.
func (r *runner) target(fs *flag.FlagSet, id *string, args []string, usage string) (*ensemble.Ensemble, []string, error) {
	pos, err := parse(fs, args)
	if err != nil {
		return nil, nil, err
	}
	if usage != "" && len(pos) != 1 && !(len(pos) == 0 && usage[0] == '[') {
		return nil, nil, fmt.Errorf("usage: %s %s", fs.Name(), usage)
	}
	c, err := r.ensemble(*id)
	return c, pos, err
}

func (r *runner) flags(name string) (*flag.FlagSet, *string) {
	fs := flag.NewFlagSet("baton "+name, flag.ContinueOnError)
	fs.SetOutput(r.Stderr)
	return fs, fs.String("ensemble", r.Getenv("MAESTRO_ENSEMBLE"), "ensemble id")
}

func (r *runner) ensemble(id string) (*ensemble.Ensemble, error) {
	return r.st.Resolve(r.ctx, id, r.terminalID())
}

// terminalID is this terminal's address as the ensemble's documents name it.
func (r *runner) terminalID() string { return r.Getenv("HC_TERMINAL_ID") }

// me is the player running baton: MAESTRO_PLAYER, else the player at this terminal, else you.
func (r *runner) me(c *ensemble.Ensemble) string {
	if m := r.playerName(); m != "" {
		return m
	}
	if m := c.PlayerAt(r.terminalID()); m != nil {
		return m.Name
	}
	return ensemble.You
}

// admin refuses an ensemble change that only the conductor or the person may make, such as adding or ending players.
func (r *runner) admin(c *ensemble.Ensemble, what string) error {
	me, err := r.sender(c)
	if err != nil {
		return err
	}
	if me != c.Conductor && me != ensemble.You {
		return fmt.Errorf("only the conductor (%s) or you can %s", c.Conductor, what)
	}
	return nil
}

// sender is who a write acts as. Senders are self-declared and cannot be proven, so it refuses the two
// cheap forgeries: a MAESTRO_PLAYER that this terminal's player contradicts, and you from an agent's terminal.
func (r *runner) sender(c *ensemble.Ensemble) (string, error) {
	term := r.terminalID()
	if name := r.playerName(); name != "" {
		if m := c.PlayerAt(term); m != nil && m.Name != name {
			return "", fmt.Errorf("MAESTRO_PLAYER says %s, but this terminal (%s) is %s's", name, term, m.Name)
		}
	}
	me := r.me(c)
	if me == ensemble.You && term != "" {
		if t, err := r.core.Get(r.ctx, term); err == nil && t.Labels[ensemble.LabelPlayer] != "" {
			return "", fmt.Errorf("this terminal (%s) is player %s's; only the person can act as you", term, t.Labels[ensemble.LabelPlayer])
		}
	}
	return me, nil
}

func (r *runner) init(args []string) error {
	fs := flag.NewFlagSet("baton init", flag.ContinueOnError)
	fs.SetOutput(r.Stderr)
	r.spaceFlag(fs)
	source := bindSource(fs)
	title := fs.String("title", "", "what the ensemble is for")
	goal := fs.String("goal", "", "the outcome that ends the ensemble")
	conductor := fs.String("conductor", "", "start this agent to conduct the ensemble (claude, codex, agy, pi…)")
	model := fs.String("model", "", "with --conductor: the conductor's model")
	cwd := fs.String("cwd", "", "the folder players work in by default (default: this one)")
	noHooks := fs.Bool("no-hooks", false, "with --conductor: do not install the lease hooks in the repository")
	self := fs.Bool("conduct-here", false, "join as the conductor, at this terminal")
	existing := fs.String("conduct-terminal", "", "use an existing idle agent by terminal ID, without sending a cue")
	name := fs.String("name", "conductor", "the conductor's player name, with --conductor, --conduct-here or --conduct-terminal")
	agent := fs.String("agent", "", "your agent with --conduct-here (claude, codex, agy, pi…)")
	role := fs.String("role", "conductor", "the conductor's role, with --conductor, --conduct-here or --conduct-terminal")
	noCourier := fs.Bool("no-courier", false, "do not start a courier terminal")
	maxPlayers := fs.Int("max-players", 0, "how many players the ensemble may hold, the conductor included (default 4)")
	asJSON := fs.Bool("json", false, "print only one JSON object describing the new ensemble")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	given := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { given[f.Name] = true })
	var plan sourcePlan
	if given["source"] || given["source-path"] || given["source-profile"] || given["source-token"] {
		repo, err := r.abs(*cwd)
		if err != nil {
			return err
		}
		plan, err = r.readSource(&ensemble.Ensemble{Repo: repo}, *source, false)
		if err != nil {
			return err
		}
	}
	out, notes := r.Stdout, r.Stdout
	if *asJSON {
		r.Stdout = io.Discard // the JSON object is the only output
		notes = r.Stderr
	}
	if given["conduct-terminal"] && (*self || given["conductor"] || given["agent"]) {
		return errors.New("--conduct-terminal cannot be combined with --conduct-here, --conductor or --agent")
	}
	if given["conductor"] {
		if *self {
			return errors.New("use either --conductor or --conduct-here")
		}
		if given["agent"] {
			return errors.New("--agent goes with --conduct-here; --conductor names the agent to start")
		}
		done, err := r.initConductor(*title, *goal, conductorOpts{source: plan, agent: *conductor, model: *model, name: *name, role: *role,
			cwd: *cwd, noHooks: *noHooks, noCourier: *noCourier, notes: notes, maxPlayers: *maxPlayers})
		if *asJSON && done.id != "" {
			// An agent runs, so stdout names the ensemble even when a later step failed.
			if perr := printInit(out, done); err == nil {
				err = perr
			}
		}
		return err
	}
	if given["space"] {
		return errors.New("--space needs --conductor")
	}
	if given["model"] || given["no-hooks"] {
		return errors.New("--model and --no-hooks need --conductor")
	}
	if !*self && !given["conduct-terminal"] && (given["name"] || given["role"] || given["agent"]) {
		return errors.New("--name, --role and --agent need --conductor or --conduct-here")
	}
	repo, err := r.abs(*cwd)
	if given["cwd"] {
		if err != nil {
			return err
		}
		if info, err := os.Stat(repo); err != nil || !info.IsDir() {
			return fmt.Errorf("--cwd %s is not a folder here", repo)
		}
	} else if err != nil {
		repo = "" // add --spawn then uses its own folder
	}
	initial := ensemble.You
	var first *ensemble.Player
	if given["conduct-terminal"] {
		app, err := r.existingAgent(*existing)
		if err != nil {
			return err
		}
		first = &ensemble.Player{Name: *name, Agent: app, Role: *role, Terminal: *existing}
		initial = *name
	} else if *self {
		t := r.Getenv("HC_TERMINAL_ID")
		if t == "" {
			return errors.New("--conduct-here needs a herdr terminal (HC_TERMINAL_ID is not set)")
		}
		first = &ensemble.Player{Name: *name, Agent: *agent, Role: *role, Terminal: t}
		initial = *name
	}
	c, err := r.st.InitWith(r.ctx, ensemble.InitOptions{Title: *title, Goal: *goal, Conductor: initial, Repo: repo, First: first,
		MaxPlayers: *maxPlayers, TaskSource: plan.Source, SourceItems: plan.Items})
	if err != nil {
		return err
	}
	if given["conduct-terminal"] {
		if err := r.checkAdoption(c.ID, first); err != nil {
			return r.abandon(c, nil, first.Name, err)
		}
	}
	if first != nil {
		if err := ensemble.Bind(r.ctx, r.core, c.ID, c.Players[first.Name]); err != nil {
			if given["conduct-terminal"] {
				return r.abandon(c, nil, first.Name, err)
			}
			fmt.Fprintln(r.Stderr, "baton: could not label your terminal:", err)
		}
	}
	fmt.Fprintf(r.Stdout, "Ensemble %s (%s) started, conducted by %s.\n", c.ID, ensemble.Flat(c.Title), ensemble.Flat(c.Conductor))
	done := initDone{id: c.ID, title: c.Title, conductor: c.Conductor}
	if first != nil {
		done.players = []ensemble.Player{*c.Players[first.Name]}
	}
	if !*noCourier {
		done.courier = r.launchCourier(c.ID)
	}
	if given["conduct-terminal"] {
		fmt.Fprintf(r.Stdout, "No cue sent. Start with: baton cue --ensemble %s \"@%s Run baton status and plan the work.\"\n", c.ID, first.Name)
	}
	fmt.Fprintf(r.Stdout, "Add players with: baton add NAME --agent claude --spawn\n")
	if *asJSON {
		return printInit(out, done)
	}
	return nil
}

// initDone is what baton init started: the ensemble, its players in start order and its courier terminal.
type initDone struct {
	id, title, conductor, courier string
	players                       []ensemble.Player
}

type initPlayer struct {
	Name     string `json:"name"`
	Agent    string `json:"agent"`
	Role     string `json:"role"`
	Mode     string `json:"mode"`
	Terminal string `json:"terminal"`
}

// printInit writes `baton init --json`: {ensemble, title, conductor, players, courier}.
func printInit(w io.Writer, d initDone) error {
	players := []initPlayer{}
	for _, m := range d.players {
		players = append(players, initPlayer{m.Name, m.Agent, m.Role, m.Mode, m.Terminal})
	}
	return json.NewEncoder(w).Encode(struct {
		Ensemble  string       `json:"ensemble"`
		Title     string       `json:"title"`
		Conductor string       `json:"conductor"`
		Players   []initPlayer `json:"players"`
		Courier   string       `json:"courier"`
	}{d.id, d.title, d.conductor, players, d.courier})
}

func (r *runner) add(args []string) error {
	fs, id := r.flags("add")
	r.spaceFlag(fs)
	agent := fs.String("agent", "", "claude, codex, agy, pi…")
	role := fs.String("role", "", "what this player does")
	mode := fs.String("mode", ensemble.Shared, "shared, worktree or readonly")
	terminal := fs.String("terminal", "", "the herdr terminal the player runs in, on this machine (t7)")
	spawn := fs.Bool("spawn", false, "start the agent in a new terminal")
	cwd := fs.String("cwd", "", "with --spawn: the folder to work in (default: the ensemble's, else this one)")
	model := fs.String("model", "", "with --spawn: the agent's model")
	noHooks := fs.Bool("no-hooks", false, "with --spawn: do not install the lease hooks for a shared player")
	c, pos, err := r.target(fs, id, args, "NAME --agent A [--role R] [--mode M] [--terminal T | --spawn [--space ID] [--cwd DIR] [--model M] [--no-hooks]]")
	if err != nil {
		return err
	}
	if err := r.admin(c, "add players"); err != nil {
		return err
	}
	if *spawn {
		if *terminal != "" {
			return errors.New("use either --terminal or --spawn")
		}
		dir := *cwd
		if dir == "" {
			dir = c.Repo // empty for an ensemble started before baton kept it: this folder
		}
		_, err := r.spawn(c, ensemble.Player{Name: pos[0], Agent: *agent, Role: *role, Mode: *mode, Model: *model}, dir, !*noHooks)
		return err
	}
	if r.space != "" {
		return errors.New("--space needs --spawn")
	}
	if *cwd != "" || *model != "" || *noHooks {
		return errors.New("--cwd, --model and --no-hooks need --spawn")
	}
	addr := *terminal
	if strings.Contains(addr, "/") {
		// A player there could not run baton: the ensemble lives only on this machine's core.
		return fmt.Errorf("terminal %s is on another machine; every player runs on the machine that holds the ensemble", addr)
	}
	if addr != "" {
		// Binding a terminal routes posts into it and lets kill end it, so never take one that is not free.
		if t, err := r.core.Get(r.ctx, addr); err == nil {
			if other := t.Labels[ensemble.LabelEnsemble]; other != "" && other != c.ID {
				return fmt.Errorf("terminal %s belongs to ensemble %s", *terminal, other)
			}
			if kind := t.Labels[ensemble.LabelKind]; kind != "" {
				return fmt.Errorf("terminal %s runs a Maestro %s, not an agent", *terminal, kind)
			}
		}
	}
	c, err = r.st.Add(r.ctx, c.ID, ensemble.Player{Name: pos[0], Agent: *agent, Role: *role, Mode: *mode, Terminal: addr})
	if err != nil {
		return err
	}
	if err := ensemble.Bind(r.ctx, r.core, c.ID, c.Players[pos[0]]); err != nil {
		// Unbound, the courier would deliver to a terminal that does not know it is this player.
		if _, rerr := r.st.Remove(r.ctx, c.ID, pos[0]); rerr != nil {
			return fmt.Errorf("label %s: %w; also could not take %s out again: %v", *terminal, err, pos[0], rerr)
		}
		return fmt.Errorf("label %s: %w", *terminal, err)
	}
	fmt.Fprintf(r.Stdout, "%s joined ensemble %s.\n", pos[0], c.ID)
	return nil
}

func (r *runner) cue(args []string, prefix string) error {
	fs, id := r.flags("cue")
	var opts ensemble.Options
	if prefix == "" {
		fs.Func("option", "one choice", func(v string) error { opts.Choices = append(opts.Choices, v); return nil })
		fs.Func("recommend", "1-based option number", func(v string) error {
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 {
				return errors.New("recommend a positive option number")
			}
			opts.Recommend = n
			return nil
		})
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	text := prefix + strings.Join(fs.Args(), " ")
	c, err := r.ensemble(*id)
	if err != nil {
		return err
	}
	me, err := r.sender(c)
	if err != nil {
		return err
	}
	var p ensemble.Post
	if opts.Choices != nil || opts.Recommend != 0 {
		p, err = r.st.Ask(r.ctx, c, me, r.terminalID(), text, opts)
	} else {
		p, err = r.st.PostVia(r.ctx, c, me, r.terminalID(), text)
	}
	if err != nil {
		return err
	}
	r.reportPost(c, p, r.st.Notify(r.ctx, c, p))
	return nil
}

func (r *runner) answer(args []string) error {
	fs, id := r.flags("answer")
	var note string
	for i, v := range args {
		if v == "--" {
			note = strings.Join(args[i+1:], " ")
			args = args[:i]
			break
		}
	}
	c, pos, err := r.target(fs, id, args, "")
	if err != nil {
		return err
	}
	if len(pos) != 2 {
		return errors.New("usage: baton answer N K [-- note]")
	}
	me, err := r.sender(c)
	if err != nil {
		return err
	}
	if me != ensemble.You {
		return errors.New("only the person can answer an option")
	}
	seq, err := strconv.Atoi(pos[0])
	if err != nil {
		return err
	}
	k, err := strconv.Atoi(pos[1])
	if err != nil {
		return err
	}
	p, err := r.st.Answer(r.ctx, c, r.terminalID(), seq, k, note)
	if err != nil {
		return err
	}
	r.reportPost(c, p, r.st.Notify(r.ctx, c, p))
	return nil
}

// reportPost says what became of a new post for each recipient and, when some wait until idle, who will
// deliver it then.
func (r *runner) reportPost(c *ensemble.Ensemble, p ensemble.Post, ds []ensemble.Delivery) {
	fmt.Fprintf(r.Stdout, "Posted #%d.%s\n", p.Seq, deliveryNote(p, ds, func() string {
		if live, err := ensemble.Couriers(r.ctx, r.core, c.ID); err == nil && len(live) > 0 {
			return " The courier delivers it once they are idle."
		}
		return " No courier runs, so send it again once they are idle, or start one: baton courier."
	}))
}

// deliveryNote says what became of a new post for each recipient, in the order Delivered, Already delivered,
// Queued behind another delivery, Queued until idle (followed by idleHint), Waiting.
func deliveryNote(p ensemble.Post, ds []ensemble.Delivery, idleHint func() string) string {
	var sent, already, behind, busy, waiting []string
	for _, d := range ds {
		var e *hc.Error
		switch {
		case d.Posts > 0: // its text went in, even when another deliverer took the claim before the cursor moved
			sent = append(sent, ensemble.Flat(d.Player))
		case errors.As(d.Err, &e) && (e.Kind == "finished" || e.Kind == "not_found"):
			waiting = append(waiting, fmt.Sprintf("%s (its terminal has ended; baton revive %[1]s)", ensemble.Flat(d.Player)))
		case d.Err != nil:
			waiting = append(waiting, fmt.Sprintf("%s (%s)", ensemble.Flat(d.Player), ensemble.Flat(d.Err.Error())))
		case d.Cursor >= p.Seq:
			already = append(already, ensemble.Flat(d.Player))
		case d.Busy:
			behind = append(behind, ensemble.Flat(d.Player))
		case d.Status != "":
			busy = append(busy, fmt.Sprintf("%s (%s)", ensemble.Flat(d.Player), ensemble.Flat(d.Status)))
		default:
			waiting = append(waiting, fmt.Sprintf("%s (%s)", ensemble.Flat(d.Player), ensemble.Flat(orNone(d.Status))))
		}
	}
	var b strings.Builder
	for _, part := range []struct {
		head string
		who  []string
		tail string
		then func() string
	}{
		{" Delivered to ", sent, ".", nil},
		{" Already delivered to ", already, " by the courier or another baton.", nil},
		{" Queued behind another delivery: ", behind, ".", nil},
		{" Queued until idle: ", busy, ".", idleHint},
		{" Waiting: ", waiting, ".", nil},
	} {
		if len(part.who) > 0 {
			b.WriteString(part.head + strings.Join(part.who, ", ") + part.tail)
			if part.then != nil {
				b.WriteString(part.then())
			}
		}
	}
	return b.String()
}

func orNone(s string) string {
	if s == "" {
		return "no terminal or status"
	}
	return s
}

func (r *runner) printOptions(p ensemble.Post) {
	for i, text := range p.Choices {
		suffix := ""
		if i+1 == p.Recommend {
			suffix = " (recommended)"
		}
		fmt.Fprintf(r.Stdout, "%s%d. %s%s\n", ensemble.Continuation, i+1, ensemble.Flat(text), suffix)
	}
}

func (r *runner) read(args []string) error {
	fs, id := r.flags("read")
	mine := fs.Bool("me", false, "only posts addressed to me")
	since := fs.Int("since", 0, "only posts after this number")
	asJSON := fs.Bool("json", false, "print JSON")
	c, pos, err := r.target(fs, id, args, "")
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
		from := ensemble.Flat(p.From)
		if p.Via != "" {
			from += " via " + ensemble.Flat(p.Via)
		}
		// Every body line is prefixed, so none passes for a post of its own.
		body := ensemble.Continuation + strings.ReplaceAll(ensemble.Clean(full), "\n", "\n"+ensemble.Continuation)
		fmt.Fprintf(r.Stdout, "#%d from %s to %s, %s\n\n%s\n", p.Seq, from, ensemble.Flat(strings.Join(p.To, ", ")), clock(p.At, r.now()), body)
		r.printOptions(p)
		return nil
	}
	posts, err := r.st.Posts(r.ctx, c, *since)
	if err != nil {
		return err
	}
	me := r.me(c)
	var out []ensemble.Post
	for _, p := range posts {
		if !*mine || p.Addressed(me) || p.From == me {
			out = append(out, p)
		}
	}
	if *asJSON {
		if out == nil {
			out = []ensemble.Post{}
		}
		return json.NewEncoder(r.Stdout).Encode(out)
	}
	for _, p := range out {
		fmt.Fprintf(r.Stdout, "%s  %s\n", clock(p.At, r.now()), p.Listing())
		r.printOptions(p)
	}
	return nil
}

func (r *runner) status(args []string) error {
	fs, id := r.flags("status")
	c, _, err := r.target(fs, id, args, "")
	if err != nil {
		return err
	}
	fmt.Fprintf(r.Stdout, "%s (ensemble %s), conducted by %s\n", ensemble.Flat(c.Title), ensemble.Flat(c.ID), ensemble.Flat(c.Conductor))
	if c.Goal != "" {
		fmt.Fprintf(r.Stdout, "Goal: %s\n", ensemble.Flat(c.Goal))
	}
	waiting, err := r.st.Undelivered(r.ctx, c)
	if err != nil {
		fmt.Fprintf(r.Stderr, "baton: could not count undelivered posts: %v\n", err)
	}
	tw := tabwriter.NewWriter(r.Stdout, 0, 0, 2, ' ', 0)
	if len(c.Players) > 0 {
		fmt.Fprintln(tw, "  NAME\tAGENT\tROLE\tMODE\tTERMINAL\tSTATUS\tTASK\tPOSTS")
	}
	for _, n := range c.PlayerNames() {
		m := c.Players[n]
		conductor := ""
		if n == c.Conductor {
			conductor = "\t<- conductor"
		}
		st := "-"
		if m.Interrupted(r.now()) {
			st = "gone"
		} else if m.Starting != nil {
			st = "starting"
		} else if m.Terminal != "" {
			if s, err := r.core.Status(r.ctx, m.Terminal); err != nil {
				st = "gone"
			} else {
				st = orDash(s)
			}
		}
		task, posts := "-", "-"
		if t := c.TaskOf(n); t != nil {
			task = fmt.Sprintf("task #%d", t.ID)
		}
		if k := waiting[n]; k > 0 {
			posts = fmt.Sprintf("%d undelivered", k)
		}
		fmt.Fprintf(tw, "  %s\t%s\t%s\t%s\t%s\t%s\t%s\t%s%s\n", ensemble.Flat(n), orDash(m.Agent), orDash(m.Role), ensemble.Flat(m.Mode), orDash(m.Terminal), orDash(st), task, posts, conductor)
	}
	tw.Flush()
	if live := c.Live(r.now()); len(live) > 0 {
		fmt.Fprintln(r.Stdout, "Leases:")
		for _, l := range live {
			fmt.Fprintf(tw, "  %s\t%s\tuntil %s\n", ensemble.Flat(l.Glob), ensemble.Flat(l.Player), l.Expires.Local().Format("15:04"))
		}
		tw.Flush()
	}
	snap, err := r.st.Snapshot(r.ctx, r.core, ensemble.SnapshotOptions{Ensemble: c.ID, Posts: 1})
	if err != nil {
		fmt.Fprintln(r.Stderr, "baton: could not tell what needs you:", err)
	} else {
		r.printNeeds(snap.NeedsYou)
	}
	fmt.Fprintln(r.Stdout, r.courierStatus(c.ID))
	if len(c.Players) == 0 {
		fmt.Fprintln(r.Stdout, `Next: add a player with baton add NAME --agent claude --spawn`)
	} else {
		fmt.Fprintln(r.Stdout, `Next: baton log to read the board, baton cue "@name text" to post.`)
	}
	return nil
}

// orDash flattens a stored field for a table cell, or gives "-" for an empty one.
func orDash(s string) string {
	if s = ensemble.Flat(s); s == "" {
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
	c, pos, err := r.target(fs, id, args, "NAME")
	if err != nil {
		return err
	}
	me, err := r.sender(c)
	if err != nil {
		return err
	}
	was := c.Conductor
	c, err = r.st.Pass(r.ctx, c.ID, me, pos[0])
	if err != nil {
		return err
	}
	tell := func(who, text string) {
		if p, err := r.st.Notice(r.ctx, c, me, r.terminalID(), text); err == nil {
			r.st.Notify(r.ctx, c, p)
			fmt.Fprintf(r.Stdout, " Told %s in #%d.", ensemble.Flat(who), p.Seq)
		}
	}
	if c.Conductor == ensemble.You {
		fmt.Fprintf(r.Stdout, "You conduct ensemble %s now.", c.ID)
	} else {
		fmt.Fprintf(r.Stdout, "%s now conducts ensemble %s.", ensemble.Flat(c.Conductor), c.ID)
		tell(c.Conductor, ensemble.PassNotice(c.Conductor))
	}
	if was != me && was != c.Conductor && was != ensemble.You && c.Players[was] != nil {
		tell(was, ensemble.ConductorGoneNotice(was, c.Conductor))
	}
	fmt.Fprintln(r.Stdout)
	if m := c.Players[c.Conductor]; m != nil && m.Mode == ensemble.Readonly {
		fmt.Fprintf(r.Stdout, "%s is read-only: it was told not to edit files, so as conductor it steers and reviews; give the edits to others.\n", ensemble.Flat(m.Name))
	}
	return nil
}

func (r *runner) lease(args []string) error {
	if len(args) > 0 && args[0] == "break" {
		return r.leaseBreak(args[1:])
	}
	fs, id := r.flags("lease")
	ttl := fs.Duration("ttl", time.Hour, "how long to hold it")
	c, pos, err := r.target(fs, id, args, "GLOB [--ttl 1h]")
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
	fmt.Fprintf(r.Stdout, "%s holds %s until %s.\n", ensemble.Flat(l.Player), ensemble.Flat(l.Glob), l.Expires.Local().Format("15:04"))
	return nil
}

func (r *runner) unlease(args []string) error {
	fs, id := r.flags("unlease")
	c, pos, err := r.target(fs, id, args, "[GLOB]")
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
