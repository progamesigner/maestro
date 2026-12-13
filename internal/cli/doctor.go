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

// probeTimeout bounds each program doctor runs and each call to an unresponsive core.
var probeTimeout = 10 * time.Second

func init() { offline["doctor"] = (*runner).doctor }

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
	var checks []check
	add := func(c check) { checks = append(checks, c) }

	add(r.checkHC())
	core, closeCore, reach := r.checkCore()
	if closeCore != nil {
		defer closeCore()
	}
	add(reach)
	if v, ok := r.checkInstalledBaton(); ok {
		add(v)
	}
	add(r.checkMod())
	if reach.State == checkOK {
		r.core = core
		r.st = &crew.Store{Core: core, Now: r.Now}
		for _, c := range r.checkCrew(*id) {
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
			line := c.State + "\t" + c.Name + "\t" + c.Detail
			if c.Fix != "" {
				line += "\tfix: " + c.Fix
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
		c.State, c.Detail, c.Fix = checkFail, fmt.Sprintf("%s --version failed: %v", p, err), "hc update"
		return c
	}
	c.State, c.Detail = checkOK, fmt.Sprintf("%s at %s", v, p)
	return c
}

// checkCore dials the core and reads the crew index, giving up after probeTimeout.
func (r *runner) checkCore() (hc.Full, func(), check) {
	c := check{Name: "core", Fix: "hc server start"}
	hub := r.Getenv("MAESTRO_HUB")
	if hub != "" {
		c.Fix = "hc machine connect " + hub
	}
	core, closeCore, err := r.Dial(r.ctx, hub)
	if err != nil {
		c.State, c.Detail = checkFail, err.Error()
		return nil, nil, c
	}
	done := make(chan error, 1)
	go func() {
		_, err := core.DocGet(r.ctx, "maestro-index")
		done <- err
	}()
	select {
	case err = <-done:
	case <-time.After(probeTimeout):
		err = fmt.Errorf("no answer within %s", probeTimeout)
	}
	if err != nil {
		c.State, c.Detail = checkFail, "herdr-core does not answer: "+err.Error()
		return nil, closeCore, c
	}
	c.State, c.Detail, c.Fix = checkOK, "herdr-core answers", ""
	if hub != "" {
		c.Detail = "the hub " + hub + " answers"
	}
	return core, closeCore, c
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
	want := fmt.Sprintf("baton %s %s/%s", Version, runtime.GOOS, runtime.GOARCH)
	if got != want {
		c.State, c.Detail = checkWarn, fmt.Sprintf("the panel runs %q, this is %q", got, want)
		return c, true
	}
	c.State, c.Detail, c.Fix = checkOK, "the panel runs this version ("+Version+")", ""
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

func (r *runner) checkCrew(id string) []check {
	cr, err := r.crew(id)
	if errors.Is(err, crew.ErrNoCrew) {
		return []check{{Name: "crew", State: checkOK, Detail: "no crew is open"}}
	} else if err != nil {
		return []check{{Name: "crew", State: checkWarn, Detail: err.Error(), Fix: "baton doctor --crew ID"}}
	}
	out := []check{{Name: "crew", State: checkOK, Detail: fmt.Sprintf("%s (%s), %d members, led by %s", cr.Title, cr.ID, len(cr.Members), cr.Lead)}}
	out = append(out, r.checkCourier(cr.ID))
	names := cr.MemberNames()
	for _, n := range names {
		out = append(out, r.checkMember(cr.Members[n]))
	}
	var machines []string
	shared := false
	for _, n := range names {
		m := cr.Members[n]
		if m.On != "" && !slices.Contains(machines, m.On) {
			machines = append(machines, m.On)
		}
		shared = shared || m.Mode == crew.Shared
	}
	for _, m := range machines {
		out = append(out, r.checkRemote(m))
	}
	if shared {
		out = append(out, r.checkHooks()...)
	}
	return out
}

func (r *runner) checkCourier(id string) check {
	c := check{Name: "courier"}
	live, err := crew.Couriers(r.ctx, r.core, id)
	switch {
	case err != nil:
		c.State, c.Detail = checkFail, "cannot list terminals: "+err.Error()
	case len(live) == 0:
		c.State, c.Detail, c.Fix = checkFail, "no courier runs, so posts to busy members are not delivered when they become idle", r.courierCommand(id)
	default:
		c.State, c.Detail = checkOK, "runs in "+live[0].Address
	}
	return c
}

func (r *runner) checkMember(m *crew.Member) check {
	c := check{Name: "member " + m.Name, Fix: "baton revive " + m.Name}
	if m.Cwd == "" {
		c.Fix = fmt.Sprintf("start %s's agent, then baton remove %s and baton add %s --agent %s --terminal T", m.Name, m.Name, m.Name, orDash(m.Agent))
	}
	if m.Terminal == "" {
		c.State, c.Detail = checkWarn, "has no terminal"
		return c
	}
	t, err := r.core.Get(r.ctx, m.Terminal)
	switch {
	case err != nil:
		c.State, c.Detail = checkFail, m.Terminal+" is gone: "+err.Error()
	case t.State != "live":
		c.State, c.Detail = checkFail, m.Terminal+" is "+t.State
	default:
		c.State, c.Detail, c.Fix = checkOK, m.Terminal+" is live, "+orNone(t.StatusWord()), ""
	}
	return c
}

// checkRemote runs baton on machine the way the hub's courier does for an outbox.
func (r *runner) checkRemote(machine string) check {
	c := check{Name: "remote " + machine, Fix: "baton install-remote " + machine}
	baton := r.st.RemoteBaton
	if baton == "" {
		baton = "baton"
	}
	run := func(argv ...string) (hc.ExecResult, error) {
		return r.core.Exec(r.ctx, hc.ExecSpec{Argv: argv, On: machine, Timeout: probeTimeout.Seconds()})
	}
	res, err := run(baton, "version")
	if err != nil {
		c.State, c.Detail, c.Fix = checkFail, "cannot run commands there: "+err.Error(), "hc machine connect "+machine
		return c
	}
	got := strings.TrimSpace(string(res.Stdout))
	if res.Code != 0 || res.TimedOut || !strings.HasPrefix(got, "baton ") {
		c.State, c.Detail = checkFail, fmt.Sprintf("%s version fails there (exit %d): %s", baton, res.Code, strings.TrimSpace(string(res.Stderr)))
		if alt, err := run("sh", "-c", ".local/bin/baton version"); err == nil && alt.Code == 0 {
			c.Detail = "~/.local/bin/baton works there, but it is not on the PATH that herdr-core gives commands"
			c.Fix = "add ~/.local/bin to the PATH of herdr-core on " + machine + ", then hc server restart there"
		}
		return c
	}
	if v := strings.Fields(got); len(v) < 2 || v[1] != Version {
		c.State, c.Detail = checkWarn, fmt.Sprintf("runs %q; this baton is %s", got, Version)
		return c
	}
	c.State, c.Detail, c.Fix = checkOK, "runs "+got, ""
	return c
}

// maestroHooks are the hooks baton hook install writes, and the check each one runs.
var maestroHooks = []struct{ name, check string }{{"pre-commit", "--staged"}, {"pre-push", "--push"}}

// checkHooks looks for the lease hooks in the current repository, which a shared checkout needs.
func (r *runner) checkHooks() []check {
	common, err := r.Git(r.ctx, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return []check{{Name: "hooks", State: checkWarn, Detail: "a member works in shared mode, but this is not a git repository",
			Fix: "run baton doctor in the shared checkout"}}
	}
	dir, custom := filepath.Join(strings.TrimSpace(common), "hooks"), false
	if p, _ := r.Git(r.ctx, "config", "--get", "core.hooksPath"); strings.TrimSpace(p) != "" {
		dir, custom = strings.TrimSpace(p), true
		if !filepath.IsAbs(dir) {
			if top, err := r.Git(r.ctx, "rev-parse", "--show-toplevel"); err == nil {
				dir = filepath.Join(strings.TrimSpace(top), dir)
			}
		}
	}
	var out []check
	for _, h := range maestroHooks {
		c := check{Name: "hook " + h.name, Fix: "baton hook install"}
		b, err := os.ReadFile(filepath.Join(dir, h.name))
		switch {
		case err != nil:
			c.State, c.Detail = checkWarn, "missing, so leases are not enforced on "+strings.TrimPrefix(h.name, "pre-")
		case strings.Contains(string(b), hookMarker) || (custom && strings.Contains(string(b), "lease check "+h.check)):
			c.State, c.Detail, c.Fix = checkOK, "installed in "+dir, ""
		default:
			c.State, c.Detail = checkWarn, filepath.Join(dir, h.name)+" does not check leases"
		}
		if custom && c.State != checkOK {
			c.Detail += " (hooks run from core.hooksPath " + dir + "; baton hook install prints the line to add)"
		}
		out = append(out, c)
	}
	return out
}
