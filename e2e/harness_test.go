//go:build e2e

// Package e2e runs baton against a real herdr-core in its own HC_SESSION, with stand-in agents.
// Run it with: go test -tags e2e ./e2e
package e2e

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Waits poll this often until this deadline; a healthy core answers in milliseconds.
const (
	pollEvery = 50 * time.Millisecond
	deadline  = 10 * time.Second
)

var sessions atomic.Int32

// Core is one isolated herdr-core with a freshly built baton and stand-in agent.
type Core struct {
	t       *testing.T
	Session string
	Dir     string   // scratch root: HOME, XDG dirs, binaries and agent control files
	Env     []string // the environment every hc, baton and git call runs with
	Baton   string   // path of the baton binary
	agent   string   // path of the fakeagent binary
}

// Agent is a stand-in agent in a terminal of the core. Its status follows its control file.
type Agent struct {
	c     *Core
	Name  string
	Addr  string // terminal address, such as t1
	state string // control file
}

// Start builds baton and the stand-in agent, and prepares a core in its own session, with HOME and
// XDG dirs under t.TempDir() except XDG_RUNTIME_DIR, which must be short. The core starts with the
// first hc call and is stopped, and checked for leftovers, in t.Cleanup.
func Start(t *testing.T) *Core {
	t.Helper()
	if _, err := exec.LookPath("hc"); err != nil {
		t.Skip("hc is not on PATH")
	}
	dir := t.TempDir()
	c := &Core{
		t:       t,
		Session: fmt.Sprintf("maestro-e2e-%d-%d", os.Getpid(), sessions.Add(1)),
		Dir:     dir,
		Baton:   filepath.Join(dir, "bin", "baton"),
		agent:   filepath.Join(dir, "bin", "fakeagent"),
	}
	build(t, c.Baton, "github.com/progamesigner/maestro/cmd/baton")
	build(t, c.agent, "github.com/progamesigner/maestro/e2e/fakeagent")

	home := filepath.Join(dir, "home")
	// The core's socket lives here, and a unix socket path must stay under about 104 bytes.
	run, err := os.MkdirTemp("", "hc-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(run) })
	if err := os.Chmod(run, 0o700); err != nil {
		t.Fatal(err)
	}
	c.Env = append(scrubbed(os.Environ()),
		"HOME="+home,
		"XDG_CONFIG_HOME="+filepath.Join(home, ".config"),
		"XDG_DATA_HOME="+filepath.Join(home, ".local", "share"),
		"XDG_STATE_HOME="+filepath.Join(home, ".local", "state"),
		"XDG_CACHE_HOME="+filepath.Join(home, ".cache"),
		"XDG_RUNTIME_DIR="+run,
		"HC_SESSION="+c.Session,
		"GIT_CONFIG_NOSYSTEM=1",
	)
	t.Cleanup(c.stop)
	return c
}

// scrubbed drops everything that could point hc, baton or git at the user's own session or config.
func scrubbed(env []string) []string {
	var out []string
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		if k == "HOME" || strings.HasPrefix(k, "XDG_") || strings.HasPrefix(k, "HC_") ||
			strings.HasPrefix(k, "MAESTRO_") || strings.HasPrefix(k, "BATON_") || strings.HasPrefix(k, "GIT_") {
			continue
		}
		out = append(out, kv)
	}
	return out
}

func build(t *testing.T, out, pkg string) {
	t.Helper()
	cmd := exec.Command("go", "build", "-o", out, pkg)
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build %s: %v\n%s", pkg, err, b)
	}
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
			if p, err := os.FindProcess(pid); err == nil {
				p.Kill()
			}
		}
	}
}

// processes lists the pids whose environment carries this session's HC_SESSION.
func (c *Core) processes() []int {
	mark := []byte("\x00HC_SESSION=" + c.Session + "\x00")
	paths, _ := filepath.Glob("/proc/[0-9]*/environ")
	var pids []int
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil || !bytes.Contains(append([]byte{0}, b...), mark) {
			continue
		}
		var pid int
		fmt.Sscanf(filepath.Base(filepath.Dir(p)), "%d", &pid)
		if pid != os.Getpid() {
			pids = append(pids, pid)
		}
	}
	return pids
}

// Run runs a program in dir with the core's environment, as terminal as (HC_TERMINAL_ID) when it is set.
// It returns standard output; on failure the error carries standard error.
func (c *Core) Run(dir, as, name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Env = c.Env
	if as != "" {
		cmd.Env = append(append([]string{}, c.Env...), "HC_TERMINAL_ID="+as)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return stdout.String(), fmt.Errorf("%s %s: %w: %s", filepath.Base(name), strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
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

// Agent starts a stand-in agent in a new terminal named name and waits until it reports status.
func (c *Core) Agent(name, status string) *Agent {
	c.t.Helper()
	a := &Agent{c: c, Name: name, state: filepath.Join(c.Dir, "agents", name)}
	if err := os.MkdirAll(filepath.Dir(a.state), 0o755); err != nil {
		c.t.Fatal(err)
	}
	a.write(status)
	var t struct {
		Address string `json:"address"`
	}
	out := c.Hc("run", "--bg", "--json", "--name", name, c.agent, "-state", a.state)
	if err := json.Unmarshal([]byte(out), &t); err != nil || t.Address == "" {
		c.t.Fatalf("hc run %s: unexpected answer %q", name, out)
	}
	a.Addr = t.Address
	c.WaitStatus(a.Addr, status)
	return a
}

// Set makes the agent report status and waits until the core sees it.
func (a *Agent) Set(status string) {
	a.c.t.Helper()
	a.write(status)
	a.c.WaitStatus(a.Addr, status)
}

func (a *Agent) write(status string) {
	if err := os.WriteFile(a.state, []byte(status+"\n"), 0o644); err != nil {
		a.c.t.Fatal(err)
	}
}

// Status returns the agent status the core holds for a terminal, or "" when it has none.
func (c *Core) Status(addr string) (string, error) {
	out, err := c.Run("", "", "hc", "get", "--json", addr)
	if err != nil {
		return "", err
	}
	var t struct {
		Status *struct {
			State string `json:"state"`
		} `json:"status"`
	}
	if err := json.Unmarshal([]byte(out), &t); err != nil {
		return "", err
	}
	if t.Status == nil {
		return "", nil
	}
	return t.Status.State, nil
}

// WaitStatus waits until the core reports status for a terminal.
func (c *Core) WaitStatus(addr, status string) {
	c.t.Helper()
	var got string
	var err error
	if !poll(func() bool { got, err = c.Status(addr); return err == nil && got == status }) {
		c.t.Fatalf("%s: status is %q (%v), want %q", addr, got, err, status)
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

var _ = errors.New
