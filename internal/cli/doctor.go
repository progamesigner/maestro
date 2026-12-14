package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/progamesigner/maestro/internal/crew"
	"github.com/progamesigner/maestro/internal/hc"
)

// Check states.
const (
	checkOK   = "ok"
	checkWarn = "warn"
	checkFail = "fail"
)

// check is one line of baton doctor. Fix is the command that repairs it, or "" when there is nothing to do.
type check struct {
	Name   string `json:"name"`
	State  string `json:"state"`
	Detail string `json:"detail"`
	Fix    string `json:"fix"`
}

// probeTimeout bounds each program doctor runs and each call it makes to the core.
var probeTimeout = 10 * time.Second

func init() { offline["doctor"] = (*runner).doctor }

// doctorRun is one baton doctor run. Every core call goes through bounded, because hc.Client ignores contexts.
type doctorRun struct {
	*runner
	cancel context.CancelFunc // ends hc connect
	dead   bool               // a core call timed out, so later ones are not tried
}

var errCoreStopped = errors.New("the core stopped answering earlier in this run")

// bounded runs one core call for at most probeTimeout. After a timeout it kills hc connect, so no later call
// waits on the stuck one, and every later call fails at once. The result travels through the channel, so a call
// that answers too late writes nothing the caller reads.
func bounded[T any](d *doctorRun, call func() (T, error)) (T, error) {
	var zero T
	if d.dead {
		return zero, errCoreStopped
	}
	type result struct {
		v   T
		err error
	}
	done := make(chan result, 1)
	go func() { v, err := call(); done <- result{v, err} }()
	select {
	case r := <-done:
		return r.v, r.err
	case <-time.After(probeTimeout):
		d.dead = true
		if d.cancel != nil {
			d.cancel()
		}
		return zero, fmt.Errorf("no answer within %s", probeTimeout)
	}
}

// git runs git with probeTimeout; a non-empty dir is passed as -C.
func (d *doctorRun) git(dir string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(d.ctx, probeTimeout)
	defer cancel()
	if dir != "" {
		args = append([]string{"-C", dir}, args...)
	}
	out, err := d.Git(ctx, args...)
	return strings.TrimSpace(out), err
}

func (r *runner) doctor(args []string) error {
	fs, id := r.flags("doctor")
	asJSON := fs.Bool("json", false, "print {checks:[{name,state,detail,fix}]}")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) > 0 {
		return fmt.Errorf("unexpected argument %q", pos[0])
	}
	d := &doctorRun{runner: r}
	var checks []check
	add := func(c check) { checks = append(checks, c) }

	add(r.checkHC())
	core, closeCore, reach := d.checkCore()
	if closeCore != nil {
		defer closeCore()
	}
	add(reach)
	mod := r.checkMod()
	if mod.State == checkOK {
		if v, ok := r.checkInstalledBaton(); ok {
			add(v)
		}
	}
	add(mod)
	if reach.State == checkOK {
		r.core = core
		r.st = &crew.Store{Core: core, Now: r.Now}
		for _, c := range d.checkCrew(*id) {
			add(c)
		}
	}

	if *asJSON {
		if err := json.NewEncoder(r.Stdout).Encode(map[string][]check{"checks": checks}); err != nil {
			return err
		}
	} else {
		tw := tabwriter.NewWriter(r.Stdout, 0, 0, 2, ' ', 0)
		for _, c := range checks {
			line := c.State + "\t" + crew.Flat(c.Name) + "\t" + crew.Flat(c.Detail)
			if c.Fix != "" {
				line += "\tfix: " + crew.Flat(c.Fix)
			}
			fmt.Fprintln(tw, line)
		}
		tw.Flush()
	}
	failed := 0
	for _, c := range checks {
		if c.State == checkFail {
			failed++
		}
	}
	if failed > 0 {
		return exitError{1, fmt.Errorf("%d of %d checks failed", failed, len(checks))}
	}
	return nil
}

// hcPath finds hc the way Dial does: BATON_HC, else hc on PATH.
func (r *runner) hcPath() (string, error) {
	name := r.Getenv("BATON_HC")
	if name == "" {
		name = "hc"
	}
	if strings.ContainsRune(name, filepath.Separator) {
		if isExecutable(name) {
			return name, nil
		}
		return "", fmt.Errorf("%s is not an executable file", name)
	}
	for _, d := range filepath.SplitList(r.Getenv("PATH")) {
		if p := filepath.Join(d, name); d != "" && isExecutable(p) {
			return p, nil
		}
	}
	return "", fmt.Errorf("%s is not on PATH", name)
}

func isExecutable(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.Mode().IsRegular() && fi.Mode().Perm()&0o111 != 0
}

// output runs a local program with a time limit and returns its first line of output.
func (r *runner) output(argv ...string) (string, error) {
	ctx, cancel := context.WithTimeout(r.ctx, probeTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, argv[0], argv[1:]...).Output()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return "", fmt.Errorf("no answer within %s", probeTimeout)
	}
	if ee, ok := errors.AsType[*exec.ExitError](err); ok {
		return "", fmt.Errorf("exit %d: %s", ee.ExitCode(), strings.TrimSpace(string(ee.Stderr)))
	} else if err != nil {
		return "", err
	}
	line, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	return line, nil
}

func (r *runner) checkHC() check {
	c := check{Name: "hc"}
	p, err := r.hcPath()
	if err != nil {
		c.State, c.Detail, c.Fix = checkFail, err.Error(), "install herdr-core and put hc on PATH, or set BATON_HC"
		return c
	}
	v, err := r.output(p, "--version")
	if err != nil {
		// hc update needs a working hc, so the fix is a new install.
		c.State, c.Detail, c.Fix = checkFail, fmt.Sprintf("%s --version failed: %v", p, err), "reinstall herdr-core"
		return c
	}
	c.State, c.Detail = checkOK, fmt.Sprintf("%s at %s", v, p)
	return c
}

// machineFix picks the hc machine command that repairs an error from reaching machine.
func machineFix(machine string, err error) string {
	he, _ := errors.AsType[*hc.Error](err)
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "needs_login") || (he != nil && he.Kind == "needs_login"):
		return "hc machine login " + machine
	case (he != nil && he.Kind == "not_found") || strings.Contains(msg, "unknown machine") ||
		strings.Contains(msg, "machine "+strings.ToLower(machine)+" is unknown") || strings.Contains(msg, "no machine"):
		return "hc machine add " + machine
	}
	return "hc machine ls"
}

// restartFix is the fix for a core that runs but stopped answering; its programs stay alive across a restart.
func (d *doctorRun) restartFix() string {
	if hub := d.Getenv("MAESTRO_HUB"); hub != "" {
		return "on " + hub + ": hc server restart"
	}
	return "hc server restart"
}

// checkCore dials the core and reads the crew index, giving up after probeTimeout. The returned close func also
// ends hc connect when it hangs.
func (d *doctorRun) checkCore() (hc.Full, func(), check) {
	c := check{Name: "core"}
	hub := d.Getenv("MAESTRO_HUB")
	ctx, cancel := context.WithCancel(d.ctx)
	core, closeCore, err := d.Dial(ctx, hub)
	if err != nil {
		cancel()
		c.State, c.Detail, c.Fix = checkFail, err.Error(), "hc server start"
		return nil, nil, c
	}
	d.cancel = cancel
	stop := func() { closeCore(); cancel() }
	if _, err := bounded(d, func() (hc.Doc, error) { return core.DocGet(d.ctx, "maestro-index") }); err != nil {
		c.State, c.Detail = checkFail, "herdr-core does not answer: "+err.Error()
		switch {
		case d.dead:
			c.Fix = d.restartFix()
		case hub != "":
			c.Fix = machineFix(hub, err)
		default:
			c.Fix = "hc server start"
		}
		return nil, stop, c
	}
	c.State, c.Detail = checkOK, "herdr-core answers"
	if hub != "" {
		c.Detail = "the hub " + hub + " answers"
	}
	return core, stop, c
}

// checkInstalledBaton compares this baton with the installed mod's bin/baton; ok is false when no mod is installed.
func (r *runner) checkInstalledBaton() (check, bool) {
	dir, err := r.modDir()
	if err != nil {
		return check{}, false
	}
	if _, err := os.Stat(dir); err != nil {
		return check{}, false
	}
	c := check{Name: "mod baton", Fix: "baton mod install"}
	bin := filepath.Join(dir, "bin", "baton")
	got, err := r.output(bin, "version")
	if err != nil {
		c.State, c.Detail = checkFail, fmt.Sprintf("%s does not run: %v", bin, err)
		return c, true
	}
	v := buildVersion()
	want := fmt.Sprintf("baton %s %s/%s", v, runtime.GOOS, runtime.GOARCH)
	if got != want {
		c.State, c.Detail = checkWarn, fmt.Sprintf("the panel runs %q, this is %q", got, want)
		return c, true
	}
	c.State, c.Detail, c.Fix = checkOK, "the panel runs this version ("+v+")", ""
	return c, true
}

func (r *runner) checkMod() check {
	c := check{Name: "mod", Fix: "baton mod install"}
	dir, err := r.modDir()
	if err != nil {
		c.State, c.Detail = checkWarn, err.Error()
		return c
	}
	fi, err := os.Lstat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		c.State, c.Detail = checkWarn, "the panel is not installed at "+dir
		return c
	} else if err != nil {
		c.State, c.Detail = checkFail, err.Error()
		return c
	}
	how := "copied to " + dir
	if fi.Mode()&fs.ModeSymlink != 0 {
		target, err := filepath.EvalSymlinks(dir)
		if err != nil {
			c.State, c.Detail, c.Fix = checkFail, dir+" links to a folder that is gone", "baton mod uninstall && baton mod install"
			return c
		}
		how = dir + " links to " + target
	}
	b, err := os.ReadFile(filepath.Join(dir, "mod.json"))
	var m struct {
		Name string `json:"name"`
	}
	switch {
	case err != nil:
		c.State, c.Detail = checkFail, "no mod.json: "+err.Error()
	case json.Unmarshal(b, &m) != nil:
		c.State, c.Detail = checkFail, "mod.json is not valid JSON"
	case m.Name != "maestro":
		c.State, c.Detail, c.Fix = checkFail, fmt.Sprintf("%s holds another mod (%q)", dir, m.Name), "move "+dir+" away, then baton mod install"
	case !fileExists(filepath.Join(dir, "main.js")):
		c.State, c.Detail = checkFail, "main.js is missing"
	default:
		c.State, c.Detail, c.Fix = checkOK, how, ""
	}
	return c
}

func (d *doctorRun) checkCrew(id string) []check {
	cr, err := bounded(d, func() (*crew.Crew, error) { return d.crew(id) })
	switch {
	case errors.Is(err, crew.ErrNoCrew):
		return []check{{Name: "crew", State: checkOK, Detail: "no crew is open"}}
	case d.dead:
		return []check{{Name: "crew", State: checkFail, Detail: "herdr-core stopped answering: " + err.Error(), Fix: d.restartFix()}}
	case err != nil:
		return []check{{Name: "crew", State: checkWarn, Detail: err.Error(), Fix: "baton doctor --crew ID"}}
	}
	out := []check{{Name: "crew", State: checkOK, Detail: fmt.Sprintf("%s (%s), %d members, led by %s", cr.Title, cr.ID, len(cr.Members), cr.Lead)}}
	out = append(out, d.checkCourier(cr.ID))
	names := cr.MemberNames()
	for _, n := range names {
		out = append(out, d.checkMember(cr.Members[n]))
	}
	var machines []string
	for _, n := range names {
		if m := cr.Members[n]; m.On != "" && !slices.Contains(machines, m.On) {
			machines = append(machines, m.On)
		}
	}
	if hub := d.Getenv("MAESTRO_HUB"); hub != "" {
		// machine.exec runs from this core, but members' machines and folders are the hub's.
		for _, m := range machines {
			out = append(out, check{Name: "remote " + m, State: checkWarn, Detail: "not checked from here: the hub reaches " + m, Fix: "on " + hub + ": baton doctor"})
		}
		return append(out, check{Name: "hooks", State: checkWarn, Detail: "not checked from here: shared members work on " + hub, Fix: "on " + hub + ": baton doctor"})
	}
	for _, m := range machines {
		out = append(out, d.checkRemote(m))
	}
	return append(out, d.checkHooks(cr)...)
}

func (d *doctorRun) checkCourier(id string) check {
	c := check{Name: "courier"}
	if hub := d.Getenv("MAESTRO_HUB"); hub != "" {
		// terminal.list sends no machine, so the hub's courier cannot be seen from here.
		c.State, c.Detail, c.Fix = checkWarn, "not checked: the courier runs on "+hub+", whose terminals this machine cannot list", "on "+hub+": baton doctor"
		return c
	}
	live, err := bounded(d, func() ([]hc.Terminal, error) { return crew.Couriers(d.ctx, d.core, id) })
	switch {
	case d.dead:
		c.State, c.Detail, c.Fix = checkFail, "herdr-core stopped answering: "+err.Error(), d.restartFix()
	case err != nil:
		c.State, c.Detail = checkFail, "cannot list terminals: "+err.Error()
	case len(live) == 0:
		c.State, c.Detail, c.Fix = checkFail, "no courier runs, so posts to busy members are not delivered when they become idle", d.courierCommand(id, d.Executable)
	default:
		c.State, c.Detail = checkOK, "runs in "+live[0].Address
	}
	return c
}

func (d *doctorRun) checkMember(m *crew.Member) check {
	c := check{Name: "member " + m.Name, Fix: "baton revive " + m.Name}
	if m.Cwd == "" {
		agent := ""
		if m.Agent != "" {
			agent = " --agent " + m.Agent
		}
		c.Fix = fmt.Sprintf("start %s's agent, then baton remove %s and baton add %s%s --terminal T", m.Name, m.Name, m.Name, agent)
	}
	if m.Terminal == "" {
		c.State, c.Detail = checkWarn, "has no terminal"
		return c
	}
	addr := m.Terminal
	hub := d.Getenv("MAESTRO_HUB")
	if hub != "" && crew.MachineOf(addr) == "" {
		addr = hub + "/" + addr // shown as this machine names it; the hub connection routes the call
	}
	t, err := bounded(d, func() (hc.Terminal, error) { return d.core.Get(d.ctx, m.Terminal) })
	he, _ := errors.AsType[*hc.Error](err)
	switch {
	case he != nil && he.Kind == "not_found":
		c.State, c.Detail = checkFail, addr+" is gone: "+err.Error()
	case d.dead:
		c.State, c.Detail, c.Fix = checkFail, "cannot check "+addr+": herdr-core stopped answering: "+err.Error(), d.restartFix()
	case err != nil:
		// An unreachable machine is not a gone terminal: reviving now could start a second copy later.
		c.State, c.Detail, c.Fix = checkWarn, "cannot check "+addr+": "+err.Error(), ""
		if errors.Is(err, hc.ErrUnreachable) {
			c.Fix = "on " + hub + ": baton doctor"
		} else if mach := crew.MachineOf(addr); mach != "" {
			c.Fix = "hc machine ls"
		}
	case t.State != "live":
		c.State, c.Detail = checkFail, addr+" is "+t.State
	default:
		c.State, c.Detail, c.Fix = checkOK, addr+" is live, "+orNone(t.StatusWord()), ""
	}
	return c
}

// checkRemote runs baton on machine the way the hub's courier does for an outbox.
func (d *doctorRun) checkRemote(machine string) check {
	c := check{Name: "remote " + machine, Fix: "baton install-remote " + machine}
	baton := d.st.RemoteBaton
	if baton == "" {
		baton = "baton"
	}
	run := func(argv ...string) (hc.ExecResult, error) {
		return bounded(d, func() (hc.ExecResult, error) {
			return d.core.Exec(d.ctx, hc.ExecSpec{Argv: argv, On: machine, Timeout: probeTimeout.Seconds()})
		})
	}
	res, err := run(baton, "version")
	if err != nil {
		c.State, c.Detail, c.Fix = checkFail, "cannot run commands there: "+err.Error(), machineFix(machine, err)
		if d.dead {
			c.Fix = "hc machine ls"
		}
		return c
	}
	got := strings.TrimSpace(string(res.Stdout))
	if res.Code != 0 || res.TimedOut || !strings.HasPrefix(got, "baton ") {
		c.State, c.Detail = checkFail, fmt.Sprintf("%s version fails there (exit %d): %s", baton, res.Code, strings.TrimSpace(string(res.Stderr)))
		if alt, err := run("sh", "-c", ".local/bin/baton version"); err == nil && alt.Code == 0 {
			// hc server restart keeps the core's old environment; only --fresh from a login shell takes a new PATH.
			c.Detail = "~/.local/bin/baton works there, but it is not on the PATH that herdr-core gives commands"
			c.Fix = "on " + machine + ": add ~/.local/bin to PATH in the login profile, then run hc server restart --fresh in a login shell outside Herdr"
		}
		return c
	}
	if v := strings.Fields(got); len(v) < 2 || v[1] != buildVersion() {
		c.State, c.Detail = checkWarn, fmt.Sprintf("runs %q; this baton is %s", got, buildVersion())
		return c
	}
	c.State, c.Detail, c.Fix = checkOK, "runs "+got, ""
	return c
}

// checkHooks looks for the lease hooks in the checkouts that shared members commit in: each local shared member's
// folder, deduplicated by repository, or the current folder when no shared member has one on record. Shared
// members on other machines commit there, so their hooks are not checked from here.
func (d *doctorRun) checkHooks(cr *crew.Crew) []check {
	var dirs, remote []string
	local := false
	for _, n := range cr.MemberNames() {
		m := cr.Members[n]
		if m.Mode != crew.Shared {
			continue
		}
		mach := m.On
		if mach == "" {
			mach = crew.MachineOf(m.Terminal)
		}
		switch {
		case mach != "":
			if !slices.Contains(remote, mach) {
				remote = append(remote, mach)
			}
		case m.Cwd != "":
			if !slices.Contains(dirs, m.Cwd) {
				dirs = append(dirs, m.Cwd)
			}
		default:
			local = true
		}
	}
	if len(dirs) == 0 && local {
		dirs = []string{""} // the current folder
	}
	type repo struct{ dir, common string }
	var repos []repo
	var out []check
	for _, dir := range dirs {
		common, err := d.git(dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
		if err != nil {
			c := check{Name: "hooks", State: checkWarn, Detail: "a member works in shared mode, but this is not a git repository", Fix: "run baton doctor in the shared checkout"}
			if dir != "" {
				c.Name, c.Detail, c.Fix = "hooks "+dir, "a shared member works in "+dir+", which is not a git repository", ""
			}
			out = append(out, c)
			continue
		}
		if !slices.ContainsFunc(repos, func(r repo) bool { return r.common == common }) {
			repos = append(repos, repo{dir, common})
		}
	}
	for _, rp := range repos {
		suffix := ""
		if len(repos) > 1 {
			suffix = " (" + filepath.Dir(rp.common) + ")"
		}
		out = append(out, d.repoHooks(rp.dir, rp.common, suffix)...)
	}
	for _, mach := range remote {
		out = append(out, check{Name: "hooks " + mach, State: checkWarn,
			Detail: "shared mode works only on the hub; give members on " + mach + " worktree or readonly mode"})
	}
	return out
}

// repoHooks checks the lease hooks of the repository whose git common dir is common.
func (d *doctorRun) repoHooks(dir, common, suffix string) []check {
	hooks, custom := filepath.Join(common, "hooks"), false
	if p, _ := d.git(dir, "config", "--get", "core.hooksPath"); p != "" {
		hooks, custom = p, true
		if !filepath.IsAbs(hooks) {
			if top, err := d.git(dir, "rev-parse", "--show-toplevel"); err == nil {
				hooks = filepath.Join(top, hooks)
			}
		}
	}
	var out []check
	for _, h := range gitHooks {
		c := check{Name: "hook " + h.name + suffix, Fix: "baton hook install"}
		if dir != "" {
			c.Fix = "cd " + shellQuote(dir) + " && baton hook install"
		}
		b, err := os.ReadFile(filepath.Join(hooks, h.name))
		switch {
		case err != nil:
			c.State, c.Detail = checkWarn, "missing in "+hooks+", so leases are not enforced on "+strings.TrimPrefix(h.name, "pre-")
		case strings.Contains(string(b), hookMarker) || (custom && strings.Contains(string(b), "lease check "+h.check)):
			c.State, c.Detail, c.Fix = checkOK, "installed in "+hooks, ""
		default:
			c.State, c.Detail = checkWarn, filepath.Join(hooks, h.name)+" does not check leases"
		}
		if custom && c.State != checkOK {
			c.Detail += " (hooks run from core.hooksPath " + hooks + "; baton hook install prints the line to add)"
		}
		out = append(out, c)
	}
	return out
}
