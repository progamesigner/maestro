package hc

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"regexp"
)

// AgentStatus is one OSC 7501 record.
type AgentStatus struct {
	App      string `json:"app,omitempty"`
	State    string `json:"state"`
	Kind     string `json:"kind,omitempty"`
	Msg      string `json:"msg,omitempty"`
	Progress *int   `json:"progress,omitempty"`
}

// Background is Maestro's own word for an agent whose turn is over while a shell, monitor or agent it started
// runs on. The core and the agent still call it working.
const Background = "background"

// stillRunning is the whole message Claude Code reports then, such as "1 shell still running".
var stillRunning = regexp.MustCompile(`^\d+ [^\n]+ still running$`)

// Word returns the state, or Background when only background work keeps the agent working; "" for no record.
func (s *AgentStatus) Word() string {
	if s == nil {
		return ""
	}
	if s.State == "working" && s.App == "claude-code" && stillRunning.MatchString(s.Msg) {
		return Background
	}
	return s.State
}

// Terminal is what herdr-core knows about one terminal.
type Terminal struct {
	Address    string       `json:"address"`
	Parent     string       `json:"parent,omitempty"`
	Name       string       `json:"name,omitempty"`
	State      string       `json:"state"` // live, lost, finished…
	Status     *AgentStatus `json:"status,omitempty"`
	FinishedMS int64        `json:"finished_ms,omitempty"`
	// StatusMS tracks the state word only. Zero means unknown.
	StatusMS int64             `json:"status_ms,omitempty"`
	Labels   map[string]string `json:"labels,omitempty"`
	Cwd      string            `json:"cwd,omitempty"`
	Turn     uint64            `json:"turn"`
}

// StatusWord returns the agent status, or "" when the program reports none.
func (t Terminal) StatusWord() string {
	if t.Status == nil {
		return ""
	}
	return t.Status.State
}

// RunSpec starts a program in a new terminal.
type RunSpec struct {
	Argv          []string          `json:"argv"`
	Cwd           string            `json:"cwd,omitempty"`
	Env           map[string]string `json:"env,omitempty"`
	Labels        map[string]string `json:"labels,omitempty"`
	Name          string            `json:"name,omitempty"`
	On            string            `json:"on,omitempty"`
	Keep          bool              `json:"keep,omitempty"`
	OutliveParent bool              `json:"outlive_parent,omitempty"`
	NoParent      bool              `json:"no_parent,omitempty"`
}

// ExecSpec runs a short command without a terminal.
type ExecSpec struct {
	Argv    []string          `json:"argv"`
	Cwd     string            `json:"cwd,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
	On      string            `json:"on,omitempty"`
	Timeout float64           `json:"timeout,omitempty"` // seconds, at most 600
}

// ExecResult is how a short command ended. Code is -1 when a signal ended it.
type ExecResult struct {
	Code     int
	Stdout   []byte
	Stderr   []byte
	TimedOut bool
}

// Terminals is the terminal side of herdr-core.
type Terminals interface {
	Get(ctx context.Context, terminal string) (Terminal, error)
	List(ctx context.Context, labels map[string]string) ([]Terminal, error)
	Run(ctx context.Context, spec RunSpec) (Terminal, error)
	Kill(ctx context.Context, terminal string) error
	// Label sets labels; an empty value removes that label.
	Label(ctx context.Context, terminal string, labels map[string]string) error
	Read(ctx context.Context, terminal string, lines int) (string, error)
	Exec(ctx context.Context, spec ExecSpec) (ExecResult, error)
}

func (c *Client) Get(_ context.Context, terminal string) (Terminal, error) {
	var t Terminal
	err := c.Call("terminal.get", map[string]any{"terminal": terminal}, &t)
	return t, err
}

func (c *Client) List(_ context.Context, labels map[string]string) ([]Terminal, error) {
	var res struct {
		Terminals []Terminal `json:"terminals"`
	}
	p := map[string]any{}
	if len(labels) > 0 {
		p["labels"] = labels
	}
	err := c.Call("terminal.list", p, &res)
	return res.Terminals, err
}

func (c *Client) Run(_ context.Context, spec RunSpec) (Terminal, error) {
	var t Terminal
	err := c.Call("terminal.run", spec, &t)
	return t, err
}

func (c *Client) Kill(_ context.Context, terminal string) error {
	return c.Call("terminal.kill", map[string]any{"terminal": terminal}, nil)
}

func (c *Client) Label(_ context.Context, terminal string, labels map[string]string) error {
	return c.Call("terminal.label", map[string]any{"terminal": terminal, "labels": labels}, nil)
}

func (c *Client) Read(_ context.Context, terminal string, lines int) (string, error) {
	var res struct {
		Text string `json:"text"`
	}
	err := c.Call("terminal.read", map[string]any{"terminal": terminal, "lines": lines}, &res)
	return res.Text, err
}

func (c *Client) Exec(_ context.Context, spec ExecSpec) (ExecResult, error) {
	var res struct {
		Code     *int   `json:"code"`
		Stdout   string `json:"stdout"`
		Stderr   string `json:"stderr"`
		TimedOut bool   `json:"timed_out"`
	}
	if err := c.Call("machine.exec", spec, &res); err != nil {
		return ExecResult{}, err
	}
	out := ExecResult{Code: -1, TimedOut: res.TimedOut}
	if res.Code != nil {
		out.Code = *res.Code
	}
	out.Stdout, _ = base64.StdEncoding.DecodeString(res.Stdout)
	out.Stderr, _ = base64.StdEncoding.DecodeString(res.Stderr)
	return out, nil
}

// Event is one change herdr-core reports: Type is doc, status, labels, created, finished, lost, missed…
type Event struct {
	Type     string          `json:"type"`
	Seq      uint64          `json:"seq"`
	Terminal string          `json:"terminal,omitempty"`
	Data     json.RawMessage `json:"data,omitempty"`
}

// DocName returns the document name of a doc event.
func (e Event) DocName() string {
	var d struct {
		Name string `json:"name"`
	}
	json.Unmarshal(e.Data, &d)
	return d.Name
}

// Watch selects events: documents by name (a trailing * is a prefix) and terminals carrying all Labels.
type Watch struct {
	Docs   []string          `json:"docs,omitempty"`
	Labels map[string]string `json:"labels,omitempty"`
}

// Events follows herdr-core changes.
type Events interface {
	// Subscribe delivers matching events until ctx ends or the subscription fails; then the channel closes.
	Subscribe(ctx context.Context, w Watch) (<-chan Event, error)
}

// Full is everything baton needs from one core.
type Full interface {
	Core
	Terminals
	Events
}

// Conn is a Client plus a Subscriber for the same core.
type Conn struct {
	*Client
	Subscriber
}
