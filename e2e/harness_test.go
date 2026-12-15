//go:build e2e

// Package e2e runs baton against a real herdr-core in its own HC_SESSION, with stand-in agents.
// Run it with: go test -tags e2e ./e2e
package e2e

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/progamesigner/maestro/internal/hc"
)

const (
	pollEvery   = 50 * time.Millisecond // waits poll this often…
	deadline    = 10 * time.Second      // …until this deadline; a healthy core answers in milliseconds
	callTimeout = 30 * time.Second      // no single hc, baton or git call may take longer
	prefix      = "maestro-e2e-"        // sessions and temp dirs are prefix + pid + "-…", see sweep
)

// agentNames are the agents baton add --spawn can start; each runs the stand-in.
var agentNames = []string{"claude", "codex", "agy", "pi"}

// bins holds baton, fakeagent, and agents/ with a symlink per agent name. TestMain builds it once.
var bins string

var sessions atomic.Int32

func TestMain(m *testing.M) {
	sweep()
	code := func() int {
		if _, err := exec.LookPath("hc"); err != nil {
			return m.Run() // every test skips
		}
		dir, err := os.MkdirTemp("", fmt.Sprintf("%s%d-bin-", prefix, os.Getpid()))
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		defer os.RemoveAll(dir)
		if err := buildAll(dir); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		bins = dir
		return m.Run()
	}()
	os.Exit(code)
}

func buildAll(dir string) error {
	for name, pkg := range map[string]string{"baton": "./cmd/baton", "fakeagent": "./e2e/fakeagent"} {
		cmd := exec.Command("go", "build", "-o", filepath.Join(dir, name), pkg)
		cmd.Dir = ".."
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
		if b, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("go build %s: %v\n%s", pkg, err, b)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "agents"), 0o755); err != nil {
		return err
	}
	for _, a := range agentNames {
		if err := os.Symlink(filepath.Join(dir, "fakeagent"), filepath.Join(dir, "agents", a)); err != nil {
			return err
		}
	}
	return nil
}

// sweep ends the processes and removes the temp dirs of earlier runs whose test binary is gone, such as
// a run kilconducted by Ctrl-C or by go test -timeout, where t.Cleanup never ran.
func sweep() {
	stale := regexp.MustCompile(`^` + prefix + `(\d+)-`)
	dead := func(name string) bool {
		m := stale.FindStringSubmatch(name)
		if m == nil {
			return false
		}
		pid, _ := strconv.Atoi(m[1])
		return pid != os.Getpid() && !alive(pid)
	}
	envs, _ := filepath.Glob("/proc/[0-9]*/environ")
	for _, p := range envs {
		b, _ := os.ReadFile(p)
		for _, kv := range bytes.Split(b, []byte{0}) {
			if s, ok := bytes.CutPrefix(kv, []byte("HC_SESSION=")); ok && dead(string(s)) {
				if pid, err := strconv.Atoi(filepath.Base(filepath.Dir(p))); err == nil {
					syscall.Kill(pid, syscall.SIGKILL)
				}
			}
		}
	}
	dirs, _ := filepath.Glob(filepath.Join(os.TempDir(), prefix+"*"))
	for _, d := range dirs {
		if dead(filepath.Base(d)) {
			os.RemoveAll(d)
		}
	}
}

func alive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || err == syscall.EPERM
}

// Core is one isolated herdr-core, using the baton and stand-in agent TestMain built.
type Core struct {
	t       *testing.T
	Session string
	Dir     string   // scratch root, with HOME in Dir/home
	Env     []string // the environment every hc, baton and git call runs with
	Baton   string   // path of the baton binary
	own     []string // the variables that set this core apart, within Env
	home    string
	run     string // XDG_RUNTIME_DIR

	pathOnce sync.Once
	pathErr  string // why agent names may not resolve to stand-ins, if they may not
}

// With returns the core for use in subtest t, so its helpers fail t rather than the parent test.
func (c *Core) With(t *testing.T) *Core {
	cc := &Core{t: t, Session: c.Session, Dir: c.Dir, Env: c.Env, Baton: c.Baton, own: c.own, home: c.home, run: c.run}
	return cc
}

// Stays checks for d that a terminal's screen shows want exactly n times, failing as soon as it shows more.
func (c *Core) Stays(addr, want string, n int, d time.Duration) {
	c.t.Helper()
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(pollEvery) {
		if got := strings.Count(c.Screen(addr), want); got != n {
			c.t.Fatalf("%s shows %q %d times, want %d", addr, want, got, n)
		}
	}
}

// Agent is a stand-in agent in a terminal of the core. Its status follows its control file.
type Agent struct {
	c     *Core
	Name  string // the terminal name, or the member name for a spawned agent
	Addr  string // terminal address, such as t1
	state string // control file
}

// Start prepares a core in its own session, with HOME and XDG dirs under t.TempDir() except
// XDG_RUNTIME_DIR, which must be short. The core starts with the first hc call and is stopped,
// and checked for leftovers, in t.Cleanup.
func Start(t *testing.T) *Core {
	t.Helper()
	if bins == "" {
		t.Skip("hc is not on PATH")
	}
	// Not t.TempDir: sweep removes this one after a killed run.
	dir, err := os.MkdirTemp("", fmt.Sprintf("%s%d-home-", prefix, os.Getpid()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	c := &Core{
		t:       t,
		Session: fmt.Sprintf("%s%d-%d", prefix, os.Getpid(), sessions.Add(1)),
		Dir:     dir,
		Baton:   filepath.Join(bins, "baton"),
		home:    filepath.Join(dir, "home"),
	}
	// The core's socket lives here, and a unix socket path must stay under about 104 bytes.
	run, err := os.MkdirTemp("", fmt.Sprintf("%s%d-run-", prefix, os.Getpid()))
	if err != nil {
		t.Fatal(err)
	}
	c.run = run
	t.Cleanup(func() { os.RemoveAll(run) })
	if err := os.Chmod(run, 0o700); err != nil {
		t.Fatal(err)
	}
	// Terminals get the PATH of a login shell in HOME, and the caller's PATH only after it, where a
	// real agent in /usr/local/bin would win. So the login profiles put the stand-ins first.
	profile := fmt.Sprintf("PATH=%s:$PATH; export PATH\n", filepath.Join(bins, "agents"))
	for _, f := range []string{".profile", ".bash_profile", ".zprofile"} {
		WriteFile(t, c.home, f, profile)
	}
	c.own = []string{
		"HOME=" + c.home,
		"XDG_CONFIG_HOME=" + filepath.Join(c.home, ".config"),
		"XDG_DATA_HOME=" + filepath.Join(c.home, ".local", "share"),
		"XDG_STATE_HOME=" + filepath.Join(c.home, ".local", "state"),
		"XDG_CACHE_HOME=" + filepath.Join(c.home, ".cache"),
		"XDG_RUNTIME_DIR=" + run,
		"HC_SESSION=" + c.Session,
		"GIT_CONFIG_NOSYSTEM=1",
	}
	c.Env = append(scrubbed(os.Environ()), c.own...)
	t.Cleanup(c.stop)
	return c
}

// scrubbed drops everything that could point hc, baton or git at the user's own session or config.
func scrubbed(env []string) []string {
	var out []string
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		// ZDOTDIR, BASH_ENV and ENV would make the core's login shell read the user's own startup files.
		if k == "HOME" || k == "ZDOTDIR" || k == "BASH_ENV" || k == "ENV" || strings.HasPrefix(k, "XDG_") || strings.HasPrefix(k, "HC_") ||
			strings.HasPrefix(k, "MAESTRO_") || strings.HasPrefix(k, "BATON_") || strings.HasPrefix(k, "GIT_") {
			continue
		}
		out = append(out, kv)
	}
	return out
}

// stop ends the core and fails the test if any process of this session is still alive.
func (c *Core) stop() {
	if out, err := c.Run("", "", "hc", "server", "stop"); err != nil {
		c.t.Logf("hc server stop: %v %s", err, out)
	}
	if runtime.GOOS != "linux" {
		return
	}
	var left []int
	if !poll(func() bool { left = c.processes(); return len(left) == 0 }) {
		c.t.Errorf("processes of session %s outlived hc server stop: %v", c.Session, left)
		for _, pid := range left {
			syscall.Kill(pid, syscall.SIGKILL)
		}
	}
}

// processes lists the pids whose environment carries this core's HC_SESSION, HOME or XDG_RUNTIME_DIR.
func (c *Core) processes() []int {
	marks := [][]byte{
		[]byte("\x00HC_SESSION=" + c.Session + "\x00"),
		[]byte("\x00HOME=" + c.home + "\x00"),
		[]byte("\x00XDG_RUNTIME_DIR=" + c.run + "\x00"),
	}
	paths, _ := filepath.Glob("/proc/[0-9]*/environ")
	var pids []int
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		b = append(append([]byte{0}, b...), 0)
		if !slices.ContainsFunc(marks, func(m []byte) bool { return bytes.Contains(b, m) }) {
			continue
		}
		if pid, err := strconv.Atoi(filepath.Base(filepath.Dir(p))); err == nil && pid != os.Getpid() {
			pids = append(pids, pid)
		}
	}
	return pids
}

func (c *Core) command(ctx context.Context, dir, as, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Env = c.Env
	if as != "" {
		cmd.Env = append(append([]string{}, c.Env...), "HC_TERMINAL_ID="+as)
	}
	cmd.WaitDelay = 2 * time.Second // a grandchild such as baton's hc connect must not hold Wait open
	return cmd
}

// Run runs a program in dir with the core's environment, as terminal as (HC_TERMINAL_ID) when it is set,
// for at most callTimeout. It returns standard output; on failure the error carries standard error.
func (c *Core) Run(dir, as, name string, args ...string) (string, error) {
	return c.runIn(dir, as, "", name, args...)
}

func (c *Core) runIn(dir, as, stdin, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	cmd := c.command(ctx, dir, as, name, args...)
	cmd.Stdin = strings.NewReader(stdin)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return stdout.String(), fmt.Errorf("%s %s: %w: %s", filepath.Base(name), strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}

// Proc is a baton command running in the background.
type Proc struct {
	done chan struct{}
	out  string
	err  error
}

// Go starts baton as the member at terminal as, in the background, for at most callTimeout.
func (c *Core) Go(as string, args ...string) *Proc {
	p := &Proc{done: make(chan struct{})}
	go func() {
		defer close(p.done)
		p.out, p.err = c.Run("", as, c.Baton, args...)
	}()
	return p
}

// Wait waits for the command to end and returns what it printed.
func (p *Proc) Wait() (string, error) {
	<-p.done
	return p.out, p.err
}

// Hc runs an hc command against this core and fails the test if it fails.
func (c *Core) Hc(args ...string) string {
	c.t.Helper()
	out, err := c.Run("", "", "hc", args...)
	if err != nil {
		c.t.Fatal(err)
	}
	return out
}

// API makes one herdr-core API call through hc connect. A core error comes back as *hc.Error.
func (c *Core) API(method string, params any) (json.RawMessage, error) {
	req, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	if err != nil {
		return nil, err
	}
	// Stdin stays open until the answer comes: hc connect ends at EOF, before a slow answer such as an exec
	// on another machine.
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	cmd := c.command(ctx, "", "", "hc", "connect")
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	defer cmd.Wait()
	defer in.Close()
	if _, err := in.Write(append(req, '\n')); err != nil {
		return nil, err
	}
	var resp struct {
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
			Data    struct {
				Kind string `json:"kind"`
				Hint string `json:"hint"`
			} `json:"data"`
		} `json:"error"`
	}
	var out strings.Builder
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 64*1024), 16<<20)
	for sc.Scan() {
		out.Write(sc.Bytes())
		if json.Unmarshal(sc.Bytes(), &resp) == nil && (resp.Result != nil || resp.Error != nil) {
			break
		}
	}
	if e := resp.Error; e != nil {
		return nil, &hc.Error{Code: e.Code, Message: e.Message, Kind: e.Data.Kind, Hint: e.Data.Hint}
	}
	if resp.Result == nil {
		return nil, fmt.Errorf("%s: no answer in %q: %s", method, out.String(), strings.TrimSpace(stderr.String()))
	}
	return resp.Result, nil
}

// Try runs baton as the member at terminal as ("" for outside herdr) and returns what it printed.
func (c *Core) Try(as string, args ...string) (string, error) {
	return c.Run("", as, c.Baton, args...)
}

// Do runs baton as the member at terminal as and fails the test if it fails.
func (c *Core) Do(as string, args ...string) string {
	c.t.Helper()
	out, err := c.Try(as, args...)
	if err != nil {
		c.t.Fatal(err)
	}
	return out
}

// control returns an agent's control file; a spawned stand-in finds it from its HOME and member name.
func (c *Core) control(name string) *Agent {
	return &Agent{c: c, Name: name, state: filepath.Join(c.home, "fakeagent", name)}
}

// Agent starts a stand-in agent in a new terminal named name and waits until it reports status.
func (c *Core) Agent(name, status string) *Agent {
	c.t.Helper()
	a := c.control(name)
	a.write(status)
	var t struct {
		Address string `json:"address"`
	}
	out := c.Hc("run", "--bg", "--json", "--name", name, filepath.Join(bins, "fakeagent"), "-state", a.state)
	if err := json.Unmarshal([]byte(out), &t); err != nil || t.Address == "" {
		c.t.Fatalf("hc run %s: unexpected answer %q", name, out)
	}
	a.Addr = t.Address
	c.WaitStatus(a.Addr, status)
	if runtime.GOOS == "linux" && !slices.Contains(c.processes(), c.Get(a.Addr).Pid) {
		c.t.Fatalf("the leak check cannot see agent %s (pid %d)", name, c.Get(a.Addr).Pid)
	}
	return a
}

// spawned matches the terminal in baton add --spawn and baton revive output.
var spawned = regexp.MustCompile(`runs (?:again )?in (\S+?)[,.]`)

// Spawn runs `baton add NAME --agent AGENT --spawn ARGS…` as terminal as, with the member's stand-in
// reporting status, and waits until the stand-in runs and reports it.
func (c *Core) Spawn(as, name, agent, status string, args ...string) *Agent {
	c.t.Helper()
	c.agentsOnPath()
	a := c.control(name)
	a.write(status)
	out := c.Do(as, append([]string{"add", name, "--agent", agent, "--spawn"}, args...)...)
	m := spawned.FindStringSubmatch(out)
	if m == nil {
		c.t.Fatalf("baton add --spawn: no terminal in %q", out)
	}
	a.Addr = m[1]
	a.Started(agent, status)
	return a
}

// agentsOnPath skips the test unless every agent name resolves to a stand-in on the core's PATH, so a
// spawn can never start a real agent (a login shell that skips our profiles, such as fish, would).
func (c *Core) agentsOnPath() {
	c.t.Helper()
	c.pathOnce.Do(func() {
		script := `for a in "$@"; do command -v "$a" || echo "$a: not found"; done`
		out, err := c.Run("", "", "hc", append([]string{"exec", "sh", "-c", script, "sh"}, agentNames...)...)
		if err != nil {
			c.pathErr = err.Error()
			return
		}
		for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
			if filepath.Dir(line) != filepath.Join(bins, "agents") {
				c.pathErr = fmt.Sprintf("the core's PATH finds %s, not the stand-in", line)
			}
		}
	})
	if c.pathErr != "" {
		c.t.Skipf("baton add --spawn could start a real agent: %s", c.pathErr)
	}
}

// Started checks that the agent's terminal runs the stand-in, not a real agent, and reports status.
func (a *Agent) Started(agent, status string) {
	a.c.t.Helper()
	var s string
	if !poll(func() bool { s = a.c.Screen(a.Addr); return strings.Contains(s, "fakeagent ") }) {
		a.c.API("terminal.kill", map[string]any{"terminal": a.Addr})
		a.c.t.Fatalf("%s did not start the stand-in for %s; screen:\n%s", a.Addr, agent, s)
	}
	if want := "as " + agent + ","; !strings.Contains(s, want) {
		a.c.t.Fatalf("%s runs the stand-in, but not as %s:\n%s", a.Addr, agent, s)
	}
	a.c.WaitStatus(a.Addr, status)
}

// Set makes the agent report status, such as "idle" or "blocked kind=permission msg=run npm test",
// and waits until the core sees its first word.
func (a *Agent) Set(status string) {
	a.c.t.Helper()
	a.write(status)
	a.c.WaitStatus(a.Addr, status)
}

func (a *Agent) write(status string) {
	a.c.t.Helper()
	WriteFile(a.c.t, filepath.Dir(a.state), filepath.Base(a.state), status+"\n")
}

// Terminal is what hc get reports about a terminal.
type Terminal struct {
	hc.Terminal
	Pid int `json:"pid"`
}

// Get returns what the core knows about a terminal and fails the test if it cannot.
func (c *Core) Get(addr string) Terminal {
	c.t.Helper()
	var t Terminal
	if err := json.Unmarshal([]byte(c.Hc("get", "--json", addr)), &t); err != nil {
		c.t.Fatal(err)
	}
	return t
}

// Status returns the agent status the core holds for a terminal, or "" when it has none.
func (c *Core) Status(addr string) (string, error) {
	out, err := c.Run("", "", "hc", "get", "--json", addr)
	if err != nil {
		return "", err
	}
	var t Terminal
	if err := json.Unmarshal([]byte(out), &t); err != nil {
		return "", err
	}
	return t.StatusWord(), nil
}

// WaitStatus waits until the core reports the first word of status for a terminal.
func (c *Core) WaitStatus(addr, status string) {
	c.t.Helper()
	want, _, _ := strings.Cut(status, " ")
	var got string
	var err error
	if !poll(func() bool { got, err = c.Status(addr); return err == nil && got == want }) {
		c.t.Fatalf("%s: status is %q (%v), want %q", addr, got, err, want)
	}
}

// WaitState waits until a terminal is live or finished.
func (c *Core) WaitState(addr, state string) {
	c.t.Helper()
	var got string
	if !poll(func() bool { got = c.Get(addr).State; return got == state }) {
		c.t.Fatalf("%s is %s, want %s", addr, got, state)
	}
}

// Screen returns a terminal's screen and history.
func (c *Core) Screen(addr string) string {
	c.t.Helper()
	return c.Hc("read", addr, "--lines", "2000")
}

// WaitScreen waits until a terminal's screen shows want, and returns the screen.
func (c *Core) WaitScreen(addr, want string) string {
	c.t.Helper()
	var s string
	if !poll(func() bool { s = c.Screen(addr); return strings.Contains(s, want) }) {
		c.t.Fatalf("%s never showed %q; screen:\n%s", addr, want, s)
	}
	return s
}

// Repo makes a git repository with an identity and unsigned commits, and returns its path.
func (c *Core) Repo() string {
	c.t.Helper()
	dir := filepath.Join(c.t.TempDir(), "repo")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		c.t.Fatal(err)
	}
	for _, args := range [][]string{
		{"-c", "init.defaultBranch=main", "init", "-q"},
		{"config", "user.email", "e2e@example.invalid"},
		{"config", "user.name", "e2e"},
		{"config", "commit.gpgsign", "false"},
	} {
		c.Git(dir, "", args...)
	}
	return dir
}

// Git runs git in dir as terminal as and fails the test if it fails.
func (c *Core) Git(dir, as string, args ...string) string {
	c.t.Helper()
	out, err := c.Run(dir, as, "git", args...)
	if err != nil {
		c.t.Fatal(err)
	}
	return out
}

// WriteFile writes a file under dir, making its folders.
func WriteFile(t *testing.T, dir, name, text string) {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func poll(ok func() bool) bool {
	end := time.Now().Add(deadline)
	for {
		if ok() {
			return true
		}
		if time.Now().After(end) {
			return false
		}
		time.Sleep(pollEvery)
	}
}

// isolated is all a program needs to reach this core and nothing else: PATH and the core's own variables.
func (c *Core) isolated() []string { return append([]string{"PATH=" + os.Getenv("PATH")}, c.own...) }

func quoted(env []string) []string {
	out := make([]string, len(env))
	for i, kv := range env {
		out[i] = shellQuote(kv)
	}
	return out
}

// WithEnv returns a copy of the core whose calls also carry env, such as MAESTRO_MEMBER=x.
func (c *Core) WithEnv(env ...string) *Core {
	d := c.With(c.t)
	d.Env = append(append([]string{}, c.Env...), env...)
	return d
}
